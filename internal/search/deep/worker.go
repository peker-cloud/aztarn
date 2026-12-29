// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package deep

import (
	"context"
	"encoding/base64"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/ladder"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// Work of a worker (research R-12).
const (
	batchCalls = 200                    // a read cannot be cut: more would not fit in a small share
	batchBytes = 8 << 20                // compressed detail that a job holds
	slice      = 200 * time.Millisecond // after which a worker rests

	minWindow   = time.Minute
	maxWindow   = 24 * time.Hour
	firstWindow = time.Hour
	windowCut   = 8
	windowTake  = 200 * time.Millisecond // what the search of a batch should take
	windowLimit = time.Second            // and what it may, unless it is the shortest

	idle      = time.Second
	saveEvery = 10 * time.Second
	daysEvery = 30 * time.Second
	maxPaused = 24 * time.Hour
	maxFailed = 5 // reads in a row
)

// Pauses.
const (
	dropsFor = 30 * time.Second // after the last drop
	calmFor  = 10 * time.Second // before a job goes on
)

// Load decides whether what can wait gives way to the calls that arrive.
type Load struct {
	at      time.Time // of the last look
	dropped uint64
	dropAt  time.Time
	calm    time.Time // since when it could go on
	reason  string
}

// Look returns why it has to wait now, or "".
func (l *Load) Look(now time.Time, p Pressure, percent int) string {
	if l.at.IsZero() || now.Sub(l.at) > dropsFor {
		l.dropped, l.dropAt = p.Dropped, time.Time{} // nobody looked: it is not known when
	}
	l.at = now
	if p.Dropped != l.dropped {
		l.dropped, l.dropAt = p.Dropped, now
	}
	drops := !l.dropAt.IsZero() && now.Sub(l.dropAt) < dropsFor
	limit := float64(percent) / 100
	switch {
	case p.Fill > limit:
		l.reason, l.calm = ReasonWriteQueue, time.Time{}
	case drops:
		l.reason, l.calm = ReasonDrops, time.Time{}
	case l.reason == "":
	case p.Fill > limit/2:
		l.calm = time.Time{}
	case l.calm.IsZero():
		l.calm = now
	case now.Sub(l.calm) >= calmFor:
		l.reason = ""
	}
	return l.reason
}

// pace keeps the time that a worker is busy under its share, over every
// window.
type pace struct {
	slots [windowSlots + 1]time.Duration // busy time by slot of time
	last  int64                          // the newest slot
	most  time.Duration                  // of the latest turns
}

const (
	paceWindow  = 10 * time.Second
	paceSlot    = 100 * time.Millisecond
	windowSlots = int64(paceWindow / paceSlot)
)

// rest returns how long to rest after a turn that ended at end.
func (p *pace) rest(end time.Time, busy time.Duration, share float64) time.Duration {
	n := int64(len(p.slots))
	now := end.UnixNano() / int64(paceSlot)
	for s := max(p.last+1, now-n+1); s <= now; s++ {
		p.slots[s%n] = 0
	}
	p.last = max(p.last, now)
	p.most = max(busy, p.most*7/8)
	// The time goes to the slots in which it was spent.
	at := end
	for left := min(busy, paceWindow); left > 0; {
		s := (at.UnixNano() - 1) / int64(paceSlot)
		d := min(left, at.Sub(time.Unix(0, s*int64(paceSlot))))
		if s > p.last-n {
			p.slots[s%n] += d
		}
		at, left = at.Add(-d), left-d
	}
	if share >= 1 {
		return 0
	}
	wait := time.Duration(float64(busy) * (1/share - 1))
	// The next turn must fit too: wait until enough of the window is over.
	allowed := time.Duration(share*float64(paceWindow)) - p.most
	sum := time.Duration(0)
	for _, d := range p.slots {
		sum += d
	}
	for s := p.last - n + 1; s <= p.last && sum > max(allowed, 0); s++ {
		if d := p.slots[((s%n)+n)%n]; d > 0 {
			sum -= d
			over := time.Unix(0, (s+1)*int64(paceSlot)).Add(paceWindow - p.most)
			wait = max(wait, over.Sub(end))
		}
	}
	return wait
}

// walk is how far the search of a job is, from the newest call to the
// oldest.
type walk struct {
	rng    query.Range
	upper  time.Time // calls that start before it were not listed
	after  *storage.Cursor
	window time.Duration
	most   time.Duration // for window: less after a search that took too long

	rows   []storage.CallRow // listed and not looked at
	loaded int               // rows of which the blocks were read
	blocks map[writeq.UUID][]storage.DetailBlock
	lost   map[writeq.UUID]string // rows without their detail, and why

	days     map[storage.Date]storage.Day // days of calls when they were looked at last
	details  map[storage.Date]bool        // days of details that were stored at some time
	daysAt   time.Time
	daysFrom time.Time // upper at that time
	buffer   []byte
}

func newWalk(r query.Range) walk {
	return walk{rng: r, upper: r.To, window: firstWindow, most: maxWindow}
}

// release forgets what a job holds, unless a worker still uses it.
func (w *walk) release(busy bool) {
	if !busy {
		w.rows, w.blocks, w.lost, w.buffer = nil, nil, nil, nil
	}
}

// done tells whether every call of the range was looked at.
func (w *walk) done() bool { return len(w.rows) == 0 && !w.upper.After(w.rng.From) }

// Run works on the jobs until ctx ends, and then interrupts them.
func (m *Manager) Run(ctx context.Context) {
	var all sync.WaitGroup
	for i := range storage.MaxBackground {
		all.Go(func() { m.work(ctx, i) })
	}
	all.Go(func() {
		t := m.o.Clock.NewTicker(cleanEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C():
				m.mu.Lock()
				m.clean()
				m.count()
				m.mu.Unlock()
			}
		}
	})
	<-ctx.Done()
	m.mu.Lock()
	m.stop = true
	for _, j := range m.jobs {
		if !j.State.Final() {
			m.end(j, Interrupted, "")
		}
	}
	m.mu.Unlock()
	all.Wait()
	m.o.Storage.Release()
}

func (m *Manager) work(ctx context.Context, worker int) {
	p := &pace{}
	idled := false
	for ctx.Err() == nil {
		m.mu.Lock()
		wake := m.wake
		m.mu.Unlock()
		wait, worked := m.step(ctx, worker, p)
		if worked {
			idled, wake = false, nil // the rest is not shortened
		} else if wait == 0 { // no job
			if worker == 0 && !idled {
				m.o.Storage.Release()
			}
			idled = true
			select {
			case <-ctx.Done():
			case <-wake:
			}
			continue
		} else {
			idled = false
		}
		if wait <= 0 {
			continue
		}
		t := m.o.Clock.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-wake:
		case <-t.C():
		}
		t.Stop()
	}
}

// step does one turn of a worker: at most a slice of time on one job. It
// returns how long to rest, or to wait when there was nothing to do; 0 then
// means that there is no job at all.
func (m *Manager) step(ctx context.Context, worker int, p *pace) (wait time.Duration, worked bool) {
	cfg := m.o.Config()
	j, workers, active := m.take(worker, &cfg)
	if j == nil {
		if active {
			return idle, false
		}
		return 0, false
	}
	start := m.o.Clock.Now()
	t := &turn{m: m, j: j, cfg: &cfg, start: start}
	err := t.run()
	end := m.o.Clock.Now()
	busy := end.Sub(start)
	m.put(t, err)
	m.o.Metrics.Counter("collector_deep_search_busy_seconds_total").Add(uint64(math.Round(float64(busy.Microseconds()) / 1000)))
	wait = p.rest(end, busy, cfg.CPUCores/float64(workers))
	if rate := float64(cfg.ReadRate) / float64(workers); t.bytes > 0 {
		wait = max(wait, time.Duration(float64(t.bytes)/rate*float64(time.Second))-busy)
	}
	return max(wait, 0), true
}

// take gives a worker the job that waits for the longest time. active tells
// whether any job has not ended.
func (m *Manager) take(worker int, cfg *config.DeepSearch) (next *job, workers int, active bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.o.Clock.Now()
	if m.stop {
		return nil, 0, false
	}
	ended := func() bool {
		return !slices.ContainsFunc(m.jobs, func(j *job) bool { return !j.State.Final() })
	}
	if ended() {
		return nil, 0, false
	}
	if !cfg.Enabled {
		m.stop = true // no other one begins
		for _, j := range m.jobs {
			if !j.State.Final() {
				m.end(j, Stopped, ReasonDisabled)
			}
		}
		m.stop = false
		return nil, 0, false
	}
	reason := m.load.Look(now, m.o.Pressure(), cfg.PauseQueuePct)
	m.promote(now)
	running := 0
	changed := false
	for _, j := range slices.Clone(m.jobs) {
		if j.State != Running && j.State != Paused {
			continue
		}
		passed := max(now.Sub(j.looked), 0)
		if j.looked = now; j.State == Running {
			j.ran += passed
		} else {
			j.paused += passed
		}
		switch {
		case j.ran > cfg.MaxDuration.D():
			m.end(j, Stopped, ReasonDuration)
			continue
		case j.paused > maxPaused:
			m.end(j, Stopped, ReasonPause)
			continue
		}
		if s := map[bool]State{true: Running, false: Paused}[reason == ""]; j.State != s || j.Reason != reason {
			j.State, j.Reason, changed = s, reason, true
			m.persist(j)
		}
		if j.State != Running {
			continue
		}
		running++
		if !j.busy && !now.Before(j.retryAt) && (next == nil || j.turn < next.turn) {
			next = j
		}
	}
	if changed {
		m.count()
	}
	workers = min(max(int(math.Ceil(cfg.CPUCores)), 1), max(running, 1), storage.MaxBackground)
	if next != nil && worker >= workers {
		next = nil
	}
	if next != nil {
		m.turn++
		next.busy, next.turn = true, m.turn
	}
	return next, workers, !ended()
}

// turn is what a worker does with a job at once.
type turn struct {
	m     *Manager
	j     *job
	cfg   *config.DeepSearch
	start time.Time

	calls   int64
	bytes   int64
	skipped map[string]int64
	found   []Match
	from    time.Time // everything from here on was looked at; zero without a change
	full    bool      // the limit of results
	dropped []storage.Date
}

func (t *turn) skip(why string) {
	if t.skipped == nil {
		t.skipped = map[string]int64{}
	}
	t.skipped[why]++
}

// put takes the job back with what was found.
func (m *Manager) put(t *turn, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := t.j
	j.busy = false
	skipped := int64(0)
	for _, n := range t.skipped {
		skipped += n
	}
	m.o.Metrics.Counter("collector_deep_search_calls_total", "read").Add(uint64(max(t.calls-skipped, 0)))
	m.o.Metrics.Counter("collector_deep_search_calls_total", "skipped").Add(uint64(skipped))
	m.o.Metrics.Counter("collector_deep_search_read_bytes_total").Add(uint64(t.bytes))
	if j.State.Final() { // it was ended meanwhile: with what it had
		j.walk.release(false)
		return
	}
	if werr := m.add(j, t.found); werr != nil {
		m.o.Log.Warn("the matches of a deep search cannot be written", "file", filepath.Join(m.dir, j.ID, fileMatches), "error", werr)
		m.end(j, Failed, ReasonDisk)
		return
	}
	j.Progress.Calls += t.calls
	j.Progress.Bytes += t.bytes
	for why, n := range t.skipped {
		j.Skipped[why] += n
	}
	for _, d := range t.dropped {
		if !slices.Contains(j.DroppedDays, d) {
			j.DroppedDays = append(j.DroppedDays, d)
		}
	}
	if !t.from.IsZero() {
		j.Progress.CompleteFrom = t.from.UTC()
	}
	now := m.o.Clock.Now()
	switch {
	case t.full:
		m.end(j, Stopped, ReasonResults)
	case len(t.found) > 0 && !m.clean():
		m.end(j, Stopped, ReasonSpace)
	case err != nil:
		if j.failed++; j.failed >= maxFailed {
			m.o.Log.Warn("a deep search ends because the storage cannot be read", "job", j.ID, "error", err)
			m.end(j, Failed, ReasonStorage)
			return
		}
		j.retryAt = now.Add(time.Second << j.failed)
	case j.walk.done():
		m.end(j, Finished, "")
	default:
		j.failed, j.retryAt = 0, time.Time{}
		if now.Sub(j.saved) >= saveEvery {
			m.persist(j)
		}
	}
}

func (t *turn) over() bool {
	return t.j.ctx.Err() != nil || t.m.o.Clock.Now().Sub(t.start) >= slice
}

// run lists calls, reads their blocks and looks into them, until its time is
// over or a batch is complete.
func (t *turn) run() error {
	w := &t.j.walk
	if err := t.lookAtDays(false); err != nil {
		return t.ended(err)
	}
	if len(w.rows) == 0 {
		if err := t.list(); err != nil {
			return t.ended(err)
		}
	}
	for len(w.rows) > 0 && !t.full {
		if w.loaded == 0 {
			if t.over() {
				return nil
			}
			if err := t.load(); err != nil {
				return t.ended(err)
			}
		}
		for w.loaded > 0 && !t.full {
			if t.over() {
				return nil
			}
			t.call()
		}
	}
	if w.done() { // what was dropped since the last look
		return t.ended(t.lookAtDays(true))
	}
	return nil
}

// ended drops the error of a job that ended meanwhile.
func (t *turn) ended(err error) error {
	if t.j.ctx.Err() != nil {
		return nil
	}
	return err
}

// lookAtDays notes which days are stored, and which were dropped before all
// their calls were listed.
func (t *turn) lookAtDays(now bool) error {
	w := &t.j.walk
	at := t.m.o.Clock.Now()
	if !now && w.days != nil && at.Sub(w.daysAt) < daysEvery {
		return nil
	}
	list, err := t.m.o.Storage.Days(t.j.ctx)
	if err != nil {
		return err
	}
	days := map[storage.Date]storage.Day{}
	if w.details == nil {
		w.details = map[storage.Date]bool{}
	}
	for _, d := range list {
		if d.State == storage.DayDropped {
			continue
		}
		switch d.Type {
		case storage.TypeCall:
			days[d.Day] = d
		case storage.TypeDetail:
			w.details[d.Day] = true
		}
	}
	for day, d := range w.days {
		if _, stored := days[day]; !stored && d.MinStart != nil && d.MinStart.Before(w.daysFrom) && !d.MaxStart.Before(w.rng.From) {
			t.dropped = append(t.dropped, day)
		}
	}
	w.days, w.daysAt, w.daysFrom = days, at, w.upper
	return nil
}

// list asks for the next calls. What it covers is adapted to the time it
// takes.
func (t *turn) list() error {
	w := &t.j.walk
	if !t.j.legs && t.m.o.Legs != nil {
		q, err := t.j.query.WithLegs(func(call string) ([]string, error) { return t.m.o.Legs(t.j.ctx, call, t.j.scope) })
		if err != nil {
			return err
		}
		t.j.query, t.j.legs = q, true
	}
	for !t.over() && w.upper.After(w.rng.From) {
		from := w.upper.Add(-w.window)
		if from.Before(w.rng.From) {
			from = w.rng.From
		}
		length := w.upper.Sub(from)
		q := storage.SearchStep{Query: t.j.query, Scope: t.j.scope, From: from, To: w.upper, Before: w.after, Limit: batchCalls}
		if length > minWindow {
			q.Timeout = windowLimit
		}
		began := t.m.o.Clock.Now()
		r, err := t.m.o.Storage.Search(t.j.ctx, q)
		took := t.m.o.Clock.Now().Sub(began)
		switch {
		case errors.Is(err, storage.ErrTimeout) && length > minWindow:
			w.window, w.most = max(length/windowCut, minWindow), max(length/2, minWindow)
			return nil
		case errors.Is(err, storage.ErrDayDropped):
			return t.lookAtDays(true) // and again without it
		case err != nil:
			return err
		}
		if r.More {
			last := &r.Rows[len(r.Rows)-1]
			w.upper, w.after = last.FirstAt.Add(time.Microsecond), &storage.Cursor{Start: last.FirstAt, UUID: last.UUID}
		} else {
			w.upper, w.after = from, nil
			factor := float64(windowCut)
			if took > 0 {
				factor = min(factor, max(float64(windowTake)/float64(took), 1.0/windowCut))
			}
			w.window = min(max(time.Duration(float64(w.window)*factor), minWindow), w.most).Truncate(time.Microsecond)
			w.most = min(w.most+w.most/4, maxWindow)
		}
		if w.rows = r.Rows; len(w.rows) > 0 {
			return nil
		}
		t.from = w.upper
	}
	return nil
}

var errEnough = errors.New("deep: enough blocks")

// load reads the blocks of the next calls: of one day, and not more than
// batchBytes.
func (t *turn) load() error {
	w := &t.j.walk
	day, n := w.rows[0].Day, 0
	var ids []writeq.UUID
	for n < len(w.rows) && w.rows[n].Day == day {
		ids = append(ids, w.rows[n].UUID)
		n++
	}
	for {
		w.blocks, w.lost = map[writeq.UUID][]storage.DetailBlock{}, map[writeq.UUID]string{}
		size := 0
		err := t.m.o.Storage.Details(t.j.ctx, day, ids, func(b *storage.DetailBlock) error {
			if size += len(b.Block.Data); size > batchBytes && len(ids) > 1 {
				return errEnough
			}
			x := *b
			x.Block.Data = slices.Clone(b.Block.Data)
			w.blocks[b.Call] = append(w.blocks[b.Call], x)
			return nil
		})
		t.bytes += int64(size)
		switch {
		case errors.Is(err, errEnough): // some calls are large
			ids = ids[:max(len(ids)/8, 1)]
			continue
		case errors.Is(err, storage.ErrDayDropped):
			for _, id := range ids {
				w.lost[id] = SkipDropped
			}
			clear(w.blocks)
		case err != nil:
			return err
		}
		w.loaded = len(ids)
		return nil
	}
}

// call looks into the first call.
func (t *turn) call() {
	w := &t.j.walk
	row := &w.rows[0]
	why := w.lost[row.UUID]
	blocks := w.blocks[row.UUID]
	if why == "" && !slices.ContainsFunc(blocks, func(b storage.DetailBlock) bool { return !b.Late }) {
		if why = SkipExpired; w.details[row.Day] {
			why = SkipDropped
		}
	}
	d, late, problem := t.open(blocks)
	if why == "" {
		why = problem
	}
	if why != "" {
		t.skip(why)
	}
	if d != nil || len(late) > 0 {
		t.messages(row, d, late)
	}
	if t.j.ctx.Err() != nil {
		return // not whole
	}
	t.calls++
	delete(w.blocks, row.UUID)
	at := row.FirstAt
	w.rows, w.loaded = w.rows[1:], w.loaded-1
	switch {
	case t.full:
		t.from = at.Add(time.Microsecond) // others can start with it
	case len(w.rows) == 0:
		t.from = w.upper
	default:
		t.from = w.rows[0].FirstAt.Add(time.Microsecond)
	}
}

// open decodes a call when its blocks pass the quick test; why tells what
// could not be read.
func (t *turn) open(blocks []storage.DetailBlock) (d *callv1.CallDetail, late []*callv1.LateAddition, why string) {
	w := &t.j.walk
	buf, ends := w.buffer[:0], make([]int, len(blocks))
	possible := false
	for i := range blocks {
		ends[i] = -1
		if blocks[i].Block.Data == nil {
			why = SkipTooLarge
			continue
		}
		more, err := calldetail.AppendRaw(buf, blocks[i].Block)
		if err != nil {
			why = SkipUnreadable
			continue
		}
		raw := more[len(buf):]
		// Another schema is not looked into: it is decoded, which refuses it.
		possible = possible || !calldetail.Current(raw) || t.j.match.possible(raw)
		buf = more
		ends[i] = len(buf)
	}
	if cap(buf) <= batchBytes {
		w.buffer = buf
	}
	if !possible {
		return nil, nil, why
	}
	from := 0
	for i := range blocks {
		if ends[i] < 0 {
			continue
		}
		raw := buf[from:ends[i]]
		from = ends[i]
		var err error
		if blocks[i].Late {
			var a *callv1.LateAddition
			if a, err = calldetail.ParseLate(blocks[i].Block, raw); err == nil {
				late = append(late, a)
			}
		} else if d, err = calldetail.ParseDetail(blocks[i].Block, raw); err != nil {
			d = nil
		}
		if err != nil {
			why = SkipUnreadable
		}
	}
	rows.SortAdditions(late)
	return d, late, why
}

// messages looks at every message of a call. A message is one match, of the
// first node with text that matches.
func (t *turn) messages(row *storage.CallRow, d *callv1.CallDetail, late []*callv1.LateAddition) {
	left := t.cfg.MaxResults - t.j.Matches
	for i, h := range ladder.Merge(d, late) {
		if t.j.ctx.Err() != nil {
			return
		}
		k := h.GetKey()
		method, code := k.GetMethod(), int(k.GetStatus())
		message := method
		if k.Method == nil {
			method, message = k.GetCseqMethod(), strconv.Itoa(code)
		}
		for _, o := range h.GetObservations() {
			raw := o.GetRaw()
			at, n, ok := t.j.match.message(method, code, raw)
			if !ok {
				continue
			}
			// Media keys are not found nor shown, to nobody (008 R-15).
			raw, hidden := calldetail.HideKeys(raw)
			if hidden {
				if at, n, ok = t.j.match.message(method, code, raw); !ok {
					continue
				}
			}
			x := Match{
				CallUUID: row.UUID, FirstAt: row.FirstAt.UTC(), Hop: i + 1, Late: h.Late, Node: o.GetNodeId(), Message: message,
				CapturedAt: time.Unix(0, o.GetCorrectedNs()).UTC(), Offset: at, Encoding: "utf8", KeysHidden: hidden,
			}
			x.setPlaces(row.Places())
			around := excerpt(raw, at, n)
			if x.Context = string(around); !utf8.Valid(around) {
				x.Context, x.Encoding = base64.StdEncoding.EncodeToString(around), "base64"
			}
			t.found = append(t.found, x)
			break
		}
		if len(t.found) >= left {
			t.full = true
			return
		}
	}
}
