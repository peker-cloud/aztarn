// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// Files of the history: one for each day in which alerts ended, with a line
// for each alert.
const (
	historyPrefix = "history-"
	historySuffix = ".jsonl"
	historyDay    = "2006-01-02"
	longestLine   = 1 << 20 // that is read; an alert is much shorter

	cleanEvery = time.Hour
	// MaxHistoryPage bounds HistoryRequest.Limit.
	MaxHistoryPage = 1000
)

// HistoryOptions configure a History.
type HistoryOptions struct {
	Dir       string // Directory in the state directory
	Clock     clock.Clock
	Retention func() time.Duration
	MaxBytes  func() int64
	Event     func(observe.Event)
}

// History keeps the alerts that ended (data-model.md History line).
type History struct {
	o       HistoryOptions
	mu      sync.Mutex // of whoever writes
	cleaned time.Time
}

// IsHistory tells whether a file of the state directory, with its path from
// there, has a part of the history.
func IsHistory(name string) bool {
	rest, ok := strings.CutPrefix(name, Directory+"/"+historyPrefix)
	return ok && strings.HasSuffix(rest, historySuffix) && !strings.Contains(rest, "/")
}

// NewHistory returns the history of a directory.
func NewHistory(o HistoryOptions) *History {
	if o.Event == nil {
		o.Event = func(observe.Event) {}
	}
	return &History{o: o}
}

// Keep writes alerts that ended.
func (h *History) Keep(list []Alert) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	days := map[string][]byte{}
	var order []string
	for i := range list {
		a := list[i]
		a.Sent, a.Measures = nil, "" // of an alert that goes on
		b, err := json.Marshal(&a)
		if err != nil {
			return err
		}
		day := a.EndedAt.UTC().Format(historyDay)
		if days[day] == nil {
			order = append(order, day)
		}
		days[day] = append(append(days[day], b...), '\n')
	}
	for _, day := range order {
		if err := appendTo(filepath.Join(h.o.Dir, historyPrefix+day+historySuffix), days[day]); err != nil {
			return err
		}
	}
	h.clean(false)
	return nil
}

// appendTo writes lines at the end of a file. The last line of one that was
// cut by a power failure is ended first.
func appendTo(path string, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if size > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, size-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

type historyFile struct {
	path string
	day  time.Time
	size int64
}

// files lists the days, from the oldest one.
func (h *History) files() ([]historyFile, error) {
	list, err := os.ReadDir(h.o.Dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []historyFile
	for _, e := range list {
		s, ok := strings.CutPrefix(e.Name(), historyPrefix)
		s, end := strings.CutSuffix(s, historySuffix)
		day, err := time.Parse(historyDay, s)
		if !ok || !end || err != nil {
			continue
		}
		f := historyFile{path: filepath.Join(h.o.Dir, e.Name()), day: day}
		if i, err := e.Info(); err == nil {
			f.size = i.Size()
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b historyFile) int { return a.day.Compare(b.day) })
	return out, nil
}

// Clean deletes the days that are too old, and the oldest ones when all are
// too large.
func (h *History) Clean() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clean(true)
}

func (h *History) clean(now bool) {
	at := h.o.Clock.Now()
	list, err := h.files()
	if err != nil {
		return // the next time
	}
	var total int64
	for _, f := range list {
		total += f.size
	}
	if most := h.o.MaxBytes(); total > most {
		var gone int64
		var days []string
		for len(list) > 0 && total-gone > most && os.Remove(list[0].path) == nil {
			gone += list[0].size
			days = append(days, list[0].day.Format(historyDay))
			list = list[1:]
		}
		if len(days) > 0 {
			subject := days[0]
			if len(days) > 1 {
				subject += "/" + days[len(days)-1]
			}
			h.o.Event(observe.Event{Type: observe.EventAlertHistoryDeleted, Subject: subject, Value: float64(gone), Threshold: float64(most), Unit: "bytes"})
		}
	}
	if !now && at.Sub(h.cleaned) < cleanEvery {
		return
	}
	h.cleaned = at
	oldest := at.Add(-h.o.Retention())
	for _, f := range list {
		if !f.day.Add(24 * time.Hour).After(oldest) {
			_ = os.Remove(f.path) // the next time
		}
	}
}

// HistoryRequest is a page of the alerts that ended in a time.
type HistoryRequest struct {
	From, To time.Time
	Match    func(*Alert) bool
	Limit    int
	Before   *HistoryPlace // the last alert of the previous page
	// Waiting ended too, and are not in the files yet: a destination does not
	// know it (Engine.Ended).
	Waiting []Alert
}

func (r *HistoryRequest) match(a *Alert) bool {
	return !a.EndedAt.Before(r.From) && a.EndedAt.Before(r.To) && (r.Before == nil || later(a.place(), *r.Before) > 0) && (r.Match == nil || r.Match(a))
}

// HistoryPlace is where an alert is in the history.
type HistoryPlace struct {
	EndedAt time.Time
	ID      string
}

// later orders the history: the latest end first.
func later(a, b HistoryPlace) int {
	return cmp.Or(b.EndedAt.Compare(a.EndedAt), cmp.Compare(b.ID, a.ID))
}

func (a *Alert) place() HistoryPlace { return HistoryPlace{*a.EndedAt, a.ID} }

// Search returns the alerts that ended in the range, the latest first. more
// tells whether there is another page.
func (h *History) Search(ctx context.Context, r HistoryRequest) (out []Alert, more bool, err error) {
	var waiting []Alert
	for i := range r.Waiting {
		if a := &r.Waiting[i]; r.match(a) {
			waiting = append(waiting, *a)
		}
	}
	if out, more, err = h.search(ctx, &r); err != nil || len(waiting) == 0 {
		return out, more, err
	}
	out = append(out, waiting...)
	slices.SortStableFunc(out, func(a, b Alert) int { return later(a.place(), b.place()) })
	if len(out) > r.Limit {
		return out[:r.Limit], true, nil
	}
	return out, more, nil
}

// search looks in the files.
func (h *History) search(ctx context.Context, r *HistoryRequest) (out []Alert, more bool, err error) {
	files, err := h.files()
	if err != nil {
		return nil, false, err
	}
	want := r.Limit + 1
	for _, f := range slices.Backward(files) {
		if !f.day.Before(r.To) || !f.day.Add(24*time.Hour).After(r.From) || r.Before != nil && f.day.After(r.Before.EndedAt) {
			continue
		}
		var found []Alert
		tidy := func() {
			slices.SortStableFunc(found, func(a, b Alert) int { return later(a.place(), b.place()) })
			// One can be there twice, when the server lost its power.
			found = slices.CompactFunc(found, func(a, b Alert) bool { return a.ID == b.ID })
			found = found[:min(len(found), want-len(out))]
		}
		err := lines(ctx, f.path, func(line []byte) bool {
			a, ok := historyLine(line)
			if !ok || !r.match(&a) || slices.ContainsFunc(r.Waiting, func(w Alert) bool { return w.ID == a.ID }) {
				return true
			}
			if found = append(found, a); len(found) >= 4*want {
				tidy()
			}
			return true
		})
		if err != nil {
			return nil, false, err
		}
		tidy()
		if out = append(out, found...); len(out) >= want {
			return out[:r.Limit], true, nil
		}
	}
	return out, false, nil
}

// Find returns one by its ID.
func (h *History) Find(ctx context.Context, id string) (found Alert, ok bool, err error) {
	files, err := h.files()
	if err != nil || len(id) != len(newID()) {
		return Alert{}, false, err
	}
	for _, f := range slices.Backward(files) {
		err := lines(ctx, f.path, func(line []byte) bool {
			if bytes.Contains(line, []byte(id)) {
				if a, is := historyLine(line); is && a.ID == id {
					found, ok = a, true
				}
			}
			return !ok
		})
		if ok || err != nil {
			return found, ok, err
		}
	}
	return Alert{}, false, nil
}

// historyLine reads a line; false for one that was cut.
func historyLine(b []byte) (a Alert, ok bool) {
	if err := json.Unmarshal(b, &a); err != nil || a.ID == "" || a.EndedAt == nil || a.Rank() == 0 {
		return Alert{}, false
	}
	a.State = StateEnded
	return a, true
}

// lines gives each line of a file until fn returns false.
func lines(ctx context.Context, path string, fn func([]byte) bool) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // it was deleted meanwhile
	}
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	var long []byte
	skip := false
	for n := 0; ; n++ {
		if n%256 == 0 && ctx.Err() != nil {
			return context.Cause(ctx)
		}
		b, err := r.ReadSlice('\n')
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			if skip = skip || len(long)+len(b) > longestLine; !skip {
				long = append(long, b...)
			}
			continue
		case err != nil && !errors.Is(err, io.EOF):
			return fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		if long != nil {
			b = append(long, b...)
		}
		if b = bytes.TrimRight(b, "\r\n"); len(b) > 0 && !skip && !fn(b) {
			return nil
		}
		if err != nil {
			return nil
		}
		long, skip = nil, false
	}
}
