// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
)

var t0 = time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

func sec(s float64) int64 { return t0.Add(time.Duration(s * float64(time.Second))).UnixNano() }

func invite(callID string, headers ...string) []byte {
	return []byte("INVITE sip:200@example.com SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.1;branch=z9hG4bK" + callID + "\r\nFrom: <sip:100@example.com>;tag=a\r\nTo: <sip:200@example.com>\r\nCall-ID: " + callID +
		"\r\nCSeq: 1 INVITE\r\n" + strings.Join(append(headers, ""), "\r\n") + "Content-Length: 0\r\n\r\n")
}

// rig is an engine with what it said.
type rig struct {
	*Engine
	t      *testing.T
	clk    *clock.Fake
	counts map[string]int
	said   []Change
	last   *Wait
}

func newRig(t *testing.T, change ...func(*Options)) *rig {
	r := &rig{t: t, clk: clock.NewFake(t0), counts: map[string]int{}}
	var mu sync.Mutex
	o := Options{Settings: Defaults(), Window: 5 * time.Minute, MaxBytes: 64 << 20, Count: func(m string, labels ...string) {
		mu.Lock()
		r.counts[strings.Join(append([]string{m}, labels...), " ")]++
		mu.Unlock()
	}}
	for _, f := range change {
		f(&o)
	}
	r.Engine = NewEngine(o)
	return r
}

// call is leg n, which started at a second, with these headers.
func call(n int, start float64, headers ...string) *Leg {
	id := fmt.Sprintf("call-%d", n)
	return &Leg{ID: leg(n), CallID: id, Day: 100, Start: sec(start), Invites: []Message{{Seq: 1, Raw: invite(id, headers...)}}}
}

// tell sends a leg at the moment of its last news.
func (r *rig) tell(l *Leg) {
	r.t.Helper()
	at := time.Unix(0, max(l.Start, l.End))
	if at.After(r.clk.Now()) {
		r.clk.Advance(at.Sub(r.clk.Now()))
	}
	c := *l
	r.Handle(&c, r.clk.Now())
	r.said = append(r.said, r.Take()...)
}

func (r *rig) finish(l *Leg, end float64) {
	r.t.Helper()
	l.End, l.Closed = sec(end), true
	r.tell(l)
}

// joined lists the links that join legs now, as "1-2 header".
func (r *rig) joined(n ...int) (out []string) {
	var refs []Ref
	for _, i := range n {
		refs = append(refs, Ref{ID: leg(i)})
	}
	links, _ := r.Links(refs)
	for i := range links {
		if l := &links[i]; l.State.Joins() {
			out = append(out, l.name())
		}
	}
	slices.Sort(out)
	return out
}

func (l *Link) name() string {
	out := fmt.Sprintf("%d-%d", int(l.A.ID[14])<<8|int(l.A.ID[15]), int(l.B.ID[14])<<8|int(l.B.ID[15]))
	for _, e := range l.Evidence {
		out += " " + string(e.Method)
	}
	if l.Confidence > 0 {
		out += fmt.Sprintf(" %d%%", l.Confidence)
	}
	if l.Transfer {
		out += " transfer"
	}
	return out
}

func (r *rig) want(name string, got []string, want ...string) {
	r.t.Helper()
	if !slices.Equal(got, want) {
		r.t.Errorf("%s: %q, want %q", name, got, want)
	}
}

// news returns what was said of one kind since the last time.
func (r *rig) news(kinds ...ChangeKind) (out []string) {
	for i := range r.said {
		c := &r.said[i]
		if !slices.Contains(kinds, c.Kind) {
			continue
		}
		switch c.Kind {
		case Row:
			out = append(out, fmt.Sprintf("%s of %s, days %d %d", c.Link.State, []string{"A", "B"}[c.Side], c.Link.A.Day, c.Link.B.Day))
		case SetAside:
			out = append(out, c.Value.Name+" "+c.Value.Text+" "+c.Value.Reason)
		default:
			out = append(out, c.Link.name())
		}
	}
	r.said = nil
	return out
}

func (r *rig) outcome(n int, m Method) string {
	for _, o := range r.Outcomes(leg(n)) {
		if o.Method == m {
			return strings.TrimSpace(o.Result + " " + string(o.Reason))
		}
	}
	return "?"
}

// A link exists while the calls go on, and each side is stored when its leg
// closed.
//
// Requirements: 007/FR-001, 007/FR-009, 007/FR-016
func TestLegsInProgress(t *testing.T) {
	r := newRig(t)
	a, b := call(1, 0, "X-CID: one"), call(2, 1, "X-CID: one")
	r.tell(a)
	r.want("alone", r.news(Found, Row))
	if s := r.outcome(1, ByHeader); s != None {
		t.Errorf("alone: %s", s)
	}
	r.tell(b)
	r.want("found", r.news(Found, Gone, Row), "1-2 header")
	r.want("in memory", r.joined(1), "1-2 header")
	r.want("in memory, both", r.joined(1, 2), "1-2 header")
	if s := r.outcome(1, ByHeader) + " " + r.outcome(2, ByHeader) + " " + r.outcome(2, BySimilarity) + " " + r.outcome(2, ByReplaces); s != "linked linked not_evaluated disabled none" {
		t.Error(s)
	}
	r.tell(b) // it changed, and says the same
	r.want("again", r.news(Found, Gone, Row))

	b.Day = 101
	r.finish(a, 10)
	r.want("the first one closed", r.news(Found, Gone, Row), "automatic of A, days 100 100")
	r.finish(b, 11)
	r.want("the other one has another day", r.news(Found, Gone, Row), "automatic of B, days 100 101", "automatic of A, days 100 101")
	r.finish(b, 12)
	r.want("closed twice", r.news(Found, Gone, Row))

	r.clk.Advance(5*time.Minute - 2*time.Second) // 310 s: ten more than the first one
	r.Tick(r.clk.Now())
	if s := r.Stats(); s.Legs != 1 {
		t.Errorf("%d legs before the window ends", s.Legs)
	}
	r.clk.Advance(time.Second)
	r.Tick(r.clk.Now())
	if s := r.Stats(); s.Legs != 0 || s.Bytes <= 0 {
		t.Errorf("after the window: %+v", s)
	}
	if r.counts["collector_links_total header"] != 1 {
		t.Errorf("counted %v", r.counts)
	}
}

// Requirements: 007/FR-004
func TestOneCallIDIsOneCall(t *testing.T) {
	r := newRig(t)
	a, b := call(1, 0, "X-CID: one"), call(2, 1, "X-CID: one")
	b.CallID = a.CallID
	r.tell(a)
	r.tell(b)
	r.want("the same Call-ID", r.joined(1, 2))
}

// More evidence does not change what a person said, and the most certain is
// shown first.
//
// Requirements: 007/FR-004, 007/FR-006
func TestEvidenceOrder(t *testing.T) {
	r := newRig(t)
	a, b := call(1, 0), call(2, 1)
	r.tell(a)
	r.tell(b)
	x, y := r.legs[a.ID], r.legs[b.ID]
	r.join(y, x.ref(), Evidence{Method: BySimilarity, Score: 82}, 82, false, t0)
	r.want("similar", r.joined(1), "1-2 similarity 82%")
	r.join(x, y.ref(), Evidence{Method: ByFingerprint}, 91, false, t0)
	r.want("media", r.joined(1), "1-2 media_fingerprint similarity 91%")
	r.finish(a, 5)
	r.finish(b, 5)
	said := &Review{ByID: "id-ana", ByName: "ana", At: t0}
	r.Review(a.ID, b.ID, Rejected, said)
	r.said = nil
	r.join(x, y.ref(), Evidence{Method: ByExternal, Source: "pbx"}, 0, false, t0)
	r.said = r.Take()
	r.want("rejected", r.joined(1))
	for _, c := range r.said {
		if c.Link.Review != said {
			t.Errorf("without who rejected it: %+v", c)
		}
	}
	if l, ok := r.Reviewed(b.ID, a.ID); !ok || l.State != Rejected || l.Review != said {
		t.Errorf("%+v", l)
	}
	r.want("its rows", r.news(Found, Gone, Row), "rejected of A, days 100 100", "rejected of B, days 100 100")
	r.join(x, y.ref(), Evidence{Method: ByExternal, Source: "pbx"}, 0, false, t0)
	if c := r.Take(); len(c) != 0 {
		t.Errorf("the same evidence again: %+v", c)
	}
	r.Review(b.ID, a.ID, Automatic, nil)
	r.want("undone", r.joined(2), "1-2 external media_fingerprint similarity")

	l := r.legs[a.ID].links[0]
	if s := string(l.EvidenceJSON()); s != `[{"method":"external","source":"pbx"},{"method":"media_fingerprint"},{"method":"similarity","score":82}]` {
		t.Error(s)
	}
	for i := range 20 {
		l.Add(&Evidence{Method: ByHeader, Name: "X", Value: strings.Repeat("\x01", 200) + fmt.Sprint(i)}, 0)
	}
	if n := len(l.EvidenceJSON()); n > MaxEvidence || n < 1000 {
		t.Errorf("%d bytes", n)
	}
}

// A call that was evicted is not stored: no link may name it.
//
// Requirements: 007/FR-009
func TestDiscardedLeg(t *testing.T) {
	r := newRig(t)
	a, b, c := call(1, 0, "X-CID: one"), call(2, 1, "X-CID: one"), call(3, 2, "X-CID: one")
	r.tell(a)
	r.tell(b)
	r.finish(b, 2)
	r.news(Found)
	a.Discarded = true
	r.tell(a)
	r.want("gone", r.news(Gone, Row), "1-2 header", "withdrawn of B, days 100 100")
	r.want("nothing left", r.joined(1, 2))
	r.tell(c) // the next one is the first
	r.want("alone", r.joined(3))
	d := call(4, 3, "X-CID: one")
	r.tell(d)
	r.want("the two that are left", r.joined(3), "3-4 header")
	r.tell(a)
	if n := r.Stats().Legs; n != 3 {
		t.Errorf("%d legs", n)
	}
}

// Requirements: 007/FR-021
func TestMemoryLimit(t *testing.T) {
	r := newRig(t, func(o *Options) { o.MaxBytes = 20 * legSize })
	for i := range 50 {
		l := call(i+1, float64(i))
		if i%2 == 0 {
			r.tell(l)
		} else {
			r.finish(l, float64(i)+0.5)
		}
	}
	s := r.Stats()
	for i := range 25 {
		if _, ok := r.legs[leg(2*i+1)]; !ok {
			t.Errorf("leg %d goes on and left", 2*i+1)
		}
	}
	if s.Legs != 25 || r.counts["collector_correlation_dropped_total memory"] != 25 || len(r.news(Memory)) == 0 {
		t.Errorf("%+v %v", s, r.counts)
	}
}

// Requirements: 007/FR-019, 007/FR-021
func TestGroupIsBounded(t *testing.T) {
	r := newRig(t)
	for i := range 80 {
		r.tell(call(i+1, float64(i)/10))
	}
	for i := 1; i < 80; i++ {
		x, y := r.legs[leg(i+1)], r.legs[leg(i)]
		r.join(x, y.ref(), Evidence{Method: ByExternal}, 0, false, t0)
	}
	if n := len(r.joined(slices.Collect(func(yield func(int) bool) {
		for i := 1; i <= 80; i++ {
			if !yield(i) {
				return
			}
		}
	})...)); n != 78 {
		t.Errorf("%d links", n)
	}
	if n := r.reach(r.legs[leg(1)]); n != MaxGroup {
		t.Errorf("%d legs in a group", n)
	}
	if s := r.outcome(1, ByExternal); s != Linked {
		t.Error(s)
	}
	if r.counts["collector_correlation_dropped_total group"] != 1 {
		t.Errorf("%v", r.counts)
	}
}

// A full queue makes nobody wait, and the leg does not claim that it was
// compared.
//
// Requirements: 007/FR-001, 007/FR-016, 007/FR-021
func TestFullQueue(t *testing.T) {
	r := newRig(t)
	q := NewQueue(r.Engine, r.clk, 2)
	a, b, c := call(1, 0, "X-CID: one"), call(2, 1, "X-CID: one"), call(3, 1, "X-CID: two")
	q.Send(a)
	q.Send(b)
	q.Send(c) // does not fit
	gone := *a
	gone.End, gone.Closed = sec(3), true
	q.Send(&gone) // kept: it is the last word
	if n := r.counts["collector_correlation_dropped_total queue"]; n != 2 || q.Len() != 2 {
		t.Errorf("%d dropped, %d wait", n, q.Len())
	}
	var said []Change
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.Run(func(c []Change) { said = append(said, c...) })
	}()
	q.Close()
	<-done
	r.said = said
	r.want("links", r.news(Found, Row), "1-2 header", "automatic of A, days 100 100")
	if s := r.outcome(3, ByHeader) + ", " + r.outcome(3, BySimilarity) + ", " + r.outcome(2, ByHeader) + ", " + r.outcome(2, ByReplaces); s != "not_evaluated pressure, not_evaluated disabled, linked, none" {
		t.Error(s)
	}
	r.tell(c)
	if s := r.outcome(3, ByHeader); s != "not_evaluated pressure" {
		t.Error(s)
	}
	r.clk.Advance(25 * time.Hour)
	r.Tick(r.clk.Now())
	if len(r.lost) != 0 {
		t.Error("lost legs are kept")
	}
}

// Requirements: 007/FR-001, 007/FR-030
func TestQueueTicks(t *testing.T) {
	r := newRig(t)
	q := NewQueue(r.Engine, r.clk, 8)
	changed := make(chan []Change)
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.Run(func(c []Change) { changed <- c })
	}()
	q.Send(call(1, 0, "X-CID: one"))
	q.Send(call(2, 0, "X-CID: one"))
	if c := <-changed; len(c) != 1 || c[0].Kind != Found {
		t.Errorf("%+v", c)
	}
	q.Close()
	<-done
}

// Requirements: 007/FR-023
func TestSettingsChange(t *testing.T) {
	r := newRig(t)
	s := Defaults()
	s.Off = map[Method]bool{ByHeader: true}
	r.Set(s, time.Minute, 64<<20)
	r.tell(call(1, 0, "X-CID: one"))
	r.tell(call(2, 0, "X-CID: one"))
	r.want("off", r.joined(1))
	if o := r.outcome(1, ByHeader); o != "not_evaluated disabled" {
		t.Error(o)
	}
	s = Defaults()
	s.Headers = []Header{{Name: "X-Ours", Compare: CompareText}}
	r.Set(s, time.Minute, 64<<20)
	r.tell(call(3, 0, "X-CID: one", "X-Ours: 7"))
	r.tell(call(4, 0, "X-CID: one", "x-ours:  7 "))
	r.want("another header", r.joined(3, 4), "3-4 header")
}
