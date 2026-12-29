// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package audit

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// The two records.
const (
	Administrative = "administrative"
	Access         = "access"
)

// Bounds of a search (data-model.md Bounds).
const (
	MaxPage     = 1000
	SearchFor   = 10 * time.Second
	MaxExport   = 100_000
	exportFor   = 90 * time.Second // an answer has two minutes
	maxReaders  = 4
	maxSearched = 1024 // bytes of a value that is searched

	// late is how much older than those before it a record can be: failures
	// are summarized a minute after the first one.
	late = 2 * time.Minute
)

// Filter says which records are read. From and To are needed; what else is
// empty lets everything pass.
type Filter struct {
	From, To time.Time
	User     string // ID or name of a person, or name of who ran a command
	Token    string // ID or name of a token, also of the one that a person used
	Action   string
	Object   string // text inside of what it was about
	Address  string
	Result   string
	Record   string // Administrative or Access
}

// Who did it.
type Who struct {
	Kind  string // process, token or user
	ID    string
	Name  string
	Token string // ID of the token through which a person acted
}

// Entry is a record of either kind.
type Entry struct {
	At           time.Time
	Record       string
	Who          *Who // nil: nobody that was known
	From, Client string
	Action       string
	Object       map[string]any
	Changes      []string
	Result, Code string
	Calls        *int
	Count        int // of failures that were summarized, until Until
	Until        *time.Time
}

// Page is a part of the answer, the newest first.
type Page struct {
	Entries []Entry
	Next    string // cursor; empty at the end
	Partial bool   // the time ended before the page was full
}

// Reader reads both records of a state directory.
type Reader struct {
	dir string
	clk clock.Clock

	mu   sync.Mutex
	busy map[string]bool
}

// NewReader returns a Reader of a state directory.
func NewReader(stateDir string, clk clock.Clock) *Reader {
	return &Reader{dir: stateDir, clk: clk, busy: map[string]bool{}}
}

// begin takes the turn of somebody: one search at a time each.
func (r *Reader) begin(who string) (end func(), err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busy[who] || len(r.busy) >= maxReaders {
		return nil, errcode.New(errcode.SearchBusy)
	}
	r.busy[who] = true
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.busy, who)
	}, nil
}

// Read returns up to limit records that pass the filter, after those of the
// page that gave the cursor.
func (r *Reader) Read(ctx context.Context, who string, f *Filter, cursor string, limit int) (*Page, error) {
	if !f.valid() || limit < 1 || limit > MaxPage {
		return nil, errcode.New(errcode.APIRequestInvalid, "the range, the filters or the limit")
	}
	at, err := parseCursor(cursor)
	if err != nil {
		return nil, err
	}
	end, err := r.begin(who)
	if err != nil {
		return nil, err
	}
	defer end()
	m, err := r.merge(f, at)
	if err != nil {
		return nil, err
	}
	defer m.close()
	p := &Page{}
	for deadline := r.clk.Now().Add(SearchFor); ; {
		e, err := m.next(ctx, func() bool { return r.clk.Now().After(deadline) })
		switch {
		case errors.Is(err, errSlow):
			p.Partial, p.Next = true, m.cursor()
			return p, nil
		case err != nil:
			return nil, err
		case e == nil:
			return p, nil
		case len(p.Entries) == limit: // there is one more
			m.back(e)
			p.Next = m.cursor()
			return p, nil
		}
		p.Entries = append(p.Entries, *e)
	}
}

func (f *Filter) valid() bool {
	for _, s := range []string{f.User, f.Token, f.Action, f.Object, f.Address, f.Result} {
		if len(s) > maxSearched {
			return false
		}
	}
	return f.To.After(f.From) && (f.Record == "" || f.Record == Administrative || f.Record == Access)
}

// needles are texts that a line needs to have, as JSON writes them: a line
// is only decoded when it does.
func (f *Filter) needles() (out [][]byte) {
	for _, s := range []string{f.User, f.Token, strings.TrimSuffix(f.Action, "*"), f.Object, f.Address, f.Result} {
		if s != "" {
			b, _ := json.Marshal(s) // no text fails
			out = append(out, b[1:len(b)-1])
		}
	}
	return out
}

// does says whether an action is the one of the filter or of its family.
func (f *Filter) does(action string) bool {
	if family, ok := strings.CutSuffix(f.Action, "*"); ok && strings.HasSuffix(family, ".") {
		return strings.HasPrefix(action, family)
	}
	return f.Action == "" || action == f.Action
}

// has tells whether an entry passes, except for its time.
func (f *Filter) has(e *Entry) bool {
	w := e.Who
	if w == nil {
		w = &Who{}
	}
	is := func(asked, id, name string) bool { return asked == id || asked == name }
	switch {
	case f.User != "" && (w.Kind == "token" || !is(f.User, w.ID, w.Name)),
		f.Token != "" && w.Token != f.Token && (w.Kind != "token" || !is(f.Token, w.ID, w.Name)),
		!f.does(e.Action), f.Address != "" && e.From != f.Address, f.Result != "" && e.Result != f.Result:
		return false
	}
	return f.Object == "" || within(e.Object, f.Object) || slices.ContainsFunc(e.Changes, func(s string) bool { return strings.Contains(s, f.Object) })
}

// within looks for a text in the values of an object.
func within(v any, text string) bool {
	switch x := v.(type) {
	case string:
		return strings.Contains(x, text)
	case []any:
		return slices.ContainsFunc(x, func(v any) bool { return within(v, text) })
	case map[string]any:
		for _, v := range x {
			if within(v, text) {
				return true
			}
		}
	}
	return false
}

// place is where a source goes on: what is before Offset in File was not
// read yet.
type place struct {
	File   string `json:"f"`
	Offset int64  `json:"o"`
}

// position is what a cursor says. A nil place is the end of that record.
type position struct {
	Administrative *place `json:"a"`
	Access         *place `json:"c"`
}

func (p position) text() string {
	b, _ := json.Marshal(p) // no such value fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// parseCursor reads a cursor; nil without one. The names of files in it are
// only compared with those that there are.
//
//aztarn:parser
func parseCursor(s string) (*position, error) {
	if s == "" {
		return nil, nil
	}
	var p position
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || len(b) > 1024 || json.Unmarshal(b, &p) != nil || p.Administrative == nil && p.Access == nil {
		return nil, errcode.New(errcode.SearchCursorInvalid)
	}
	for _, x := range []*place{p.Administrative, p.Access} {
		if x != nil && (x.Offset < 0 || x.File == "") {
			return nil, errcode.New(errcode.SearchCursorInvalid)
		}
	}
	return &p, nil
}

// errSlow: the time of a search ended.
var errSlow = errors.New("time ended")

// merged gives the records of both sources, the newest first.
type merged struct{ sources []*source }

func (r *Reader) merge(f *Filter, at *position) (*merged, error) {
	m := &merged{}
	for _, x := range []struct {
		record, dir, prefix string
		at                  func(*position) *place
		decode              func([]byte) (*Entry, bool)
	}{
		{Administrative, admin.AuditDir, "audit-", func(p *position) *place { return p.Administrative }, administrative},
		{Access, accesslog.Dir, "access-", func(p *position) *place { return p.Access }, accessed},
	} {
		s := &source{record: x.record, dir: filepath.Join(r.dir, x.dir), f: f, needles: f.needles(), decode: x.decode}
		m.sources = append(m.sources, s)
		if f.Record != "" && f.Record != x.record || at != nil && x.at(at) == nil {
			s.done = true
			continue
		}
		var from *place
		if at != nil {
			from = x.at(at)
		}
		if err := s.list(x.prefix, from); err != nil {
			m.close()
			return nil, err
		}
	}
	return m, nil
}

func (m *merged) close() {
	for _, s := range m.sources {
		s.close()
	}
}

// next returns the next record; nil at the end.
func (m *merged) next(ctx context.Context, late func() bool) (*Entry, error) {
	var best *source
	for _, s := range m.sources {
		if err := s.fill(ctx, late); err != nil {
			return nil, err
		}
		if s.head != nil && (best == nil || s.head.At.After(best.head.At)) {
			best = s
		}
	}
	if best == nil {
		return nil, nil
	}
	e := best.head
	best.head = nil
	return e, nil
}

// back returns the last record that next gave.
func (m *merged) back(e *Entry) {
	for _, s := range m.sources {
		if s.record == e.Record {
			s.head = e
		}
	}
}

// cursor says where the following page begins.
func (m *merged) cursor() string {
	var p position
	for _, s := range m.sources {
		switch at := s.where(); s.record {
		case Administrative:
			p.Administrative = at
		case Access:
			p.Access = at
		}
	}
	return p.text()
}

// source reads the files of one record backwards.
type source struct {
	record, dir string
	f           *Filter
	needles     [][]byte
	decode      func([]byte) (*Entry, bool)

	files []string // not read yet, the newest last
	until *place   // where the first one is read from
	lines *backwards
	name  string // of lines
	head  *Entry // read, and not given yet
	end   int64  // of its line
	seen  int    // lines, of all files
	done  bool
}

// list finds the files that can have records of the range.
func (s *source) list(prefix string, from *place) error {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		s.done = true
		return nil
	}
	if err != nil {
		return err
	}
	order := func(a, b string) int { return cmp.Or(len(a)-len(b), strings.Compare(a, b)) }
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".jsonl") && (from == nil || order(name, from.File) <= 0) {
			s.files = append(s.files, name)
		}
	}
	slices.SortFunc(s.files, order)
	if n := len(s.files); n > 0 && from != nil && s.files[n-1] == from.File {
		s.until = from
	}
	return nil
}

func (s *source) close() {
	if s.lines != nil {
		_ = s.lines.f.Close()
		s.lines = nil
	}
}

// open goes to the next file that has records of the range; false when
// there is none.
func (s *source) open() (bool, error) {
	for len(s.files) > 0 {
		s.name = s.files[len(s.files)-1]
		s.files = s.files[:len(s.files)-1]
		until := s.until
		s.until = nil
		f, err := os.Open(filepath.Join(s.dir, s.name))
		if errors.Is(err, os.ErrNotExist) { // deleted meanwhile
			continue
		}
		if err != nil {
			return false, err
		}
		st, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return false, err
		}
		s.lines = &backwards{f: f, start: st.Size()}
		if until != nil {
			s.lines.start = min(until.Offset, st.Size())
		}
		// All of it can be after the range.
		head := make([]byte, 64)
		n, _ := f.ReadAt(head, 0)
		if at, ok := timeOf(head[:n]); ok && at.After(s.f.To.Add(late)) {
			s.close()
			continue
		}
		return true, nil
	}
	return false, nil
}

// timeOf reads the time at the beginning of a line without the rest.
func timeOf(line []byte) (at time.Time, ok bool) {
	rest, ok := bytes.CutPrefix(line, []byte(`{"at":"`))
	if !ok {
		return at, false
	}
	i := bytes.IndexByte(rest, '"')
	if i < 0 {
		return at, false
	}
	at, err := time.Parse(time.RFC3339Nano, string(rest[:i]))
	return at, err == nil
}

// everyLines is how often the time of a search is looked at.
const everyLines = 256

// fill reads the next record that passes.
func (s *source) fill(ctx context.Context, slow func() bool) error {
	for !s.done && s.head == nil {
		if s.seen++; s.seen%everyLines == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			if slow() {
				return errSlow
			}
		}
		if s.lines == nil {
			ok, err := s.open()
			if err != nil {
				return err
			}
			s.done = !ok
			continue
		}
		end := s.lines.end()
		line, err := s.lines.last()
		if errors.Is(err, io.EOF) {
			s.close()
			continue
		}
		if err != nil {
			return err
		}
		at, ok := timeOf(line)
		switch {
		case ok && at.Before(s.f.From.Add(-late)): // and so is what is before it
			s.close()
			s.done = true
			continue
		case !ok || at.Before(s.f.From) || !at.Before(s.f.To),
			slices.ContainsFunc(s.needles, func(x []byte) bool { return !bytes.Contains(line, x) }):
			continue
		}
		if e, ok := s.decode(line); ok && s.f.has(e) {
			s.head, s.end = e, end
		}
	}
	return nil
}

// where says what was not given yet; nil at the end.
func (s *source) where() *place {
	switch {
	case s.head != nil:
		return &place{s.name, s.end}
	case s.lines != nil:
		return &place{s.name, s.lines.end()}
	case s.done || len(s.files) == 0:
		return nil
	}
	return &place{s.files[len(s.files)-1], 1 << 62}
}

// backwards reads the lines of a file from the last one.
type backwards struct {
	f     *os.File
	start int64  // of buf in the file
	buf   []byte // read, and not given yet
}

const block = 256 << 10

func (b *backwards) end() int64 { return b.start + int64(len(b.buf)) }

// last returns the last line that was not given, without its end; io.EOF
// when there is none. The line is valid until the next call. What a power
// failure cut at the end of a file is a line that does not decode.
func (b *backwards) last() ([]byte, error) {
	seen := 0 // of buf, without a line end before
	for {
		text := bytes.TrimSuffix(b.buf, []byte("\n"))
		if i := bytes.LastIndexByte(text[:len(text)-min(seen, len(text))], '\n'); i >= 0 {
			line := text[i+1:]
			b.buf = b.buf[:i+1]
			return line, nil
		}
		if b.start == 0 {
			b.buf = nil
			if len(text) == 0 {
				return nil, io.EOF
			}
			return text, nil
		}
		n := min(b.start, block)
		more := make([]byte, n, int(n)+len(b.buf))
		if _, err := b.f.ReadAt(more, b.start-n); err != nil {
			return nil, err
		}
		seen = len(text)
		b.buf, b.start = append(more, b.buf...), b.start-n
	}
}

func administrative(line []byte) (*Entry, bool) {
	var r admin.Record
	if json.Unmarshal(line, &r) != nil || r.Action == "" {
		return nil, false
	}
	a := r.Actor
	e := &Entry{
		At: r.At.UTC(), Record: Administrative, Who: &Who{Kind: cmp.Or(a.Kind, "process"), ID: a.ID, Name: a.User, Token: a.Token}, From: a.From, Client: a.Client,
		Action: r.Action, Object: map[string]any{}, Changes: r.Changes, Result: r.Result, Code: r.Code,
	}
	if r.Target != "" {
		e.Object["target"] = r.Target
	}
	if r.APIToken != nil {
		e.Object["api_token"] = values(r.APIToken)
	}
	if r.Expired != nil {
		e.Object["expired"] = values(r.Expired)
	}
	return e, true
}

func accessed(line []byte) (*Entry, bool) {
	var r accesslog.Record
	if json.Unmarshal(line, &r) != nil || r.Action == "" {
		return nil, false
	}
	e := &Entry{
		At: r.At.UTC(), Record: Access, From: r.From, Client: r.Client, Action: string(r.Action), Object: map[string]any{}, Result: string(r.Result), Code: r.Code,
		Calls: r.Calls, Count: r.Count, Until: r.Until,
	}
	if w := r.Who; w != nil {
		e.Who = &Who{Kind: string(w.Kind), ID: w.ID, Name: w.Name, Token: w.Token}
	}
	if r.Object != nil {
		e.Object = values(r.Object)
	}
	return e, true
}

// values are those of a struct, by their names in JSON.
func values(v any) map[string]any {
	out := map[string]any{}
	if b, err := json.Marshal(v); err == nil {
		_ = json.Unmarshal(b, &out) // it was just written
	}
	return out
}
