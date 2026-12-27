// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/golden"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// collectorEnv is the way of a call through the collector: one shard, the
// closer, the write queue and SQLite.
type collectorEnv struct {
	*Opener
	reg   *metrics.Registry
	store *sqlite.Store
	inbox chan ingest.Item
	start func() // the queue begins to store
	stop  func() // closes every call and stores the rest
}

func newCollector(t *testing.T) *collectorEnv {
	t.Helper()
	e := &collectorEnv{reg: metrics.New(), inbox: make(chan ingest.Item)}
	clk := clock.Real()
	s, err := sqlite.Open(t.Context(), sqlite.Options{Dir: filepath.Join(t.TempDir(), "data"), Metrics: e.reg}, sqlite.StartOptions{Days: []storage.Date{storage.DateOf(clk.Now())}})
	if err != nil {
		t.Fatal(err)
	}
	e.store = s
	q := writeq.New(s, writeq.Options{MaxBytes: 64 << 20, Batch: 10, Clock: clk, Metrics: e.reg})
	cl, err := closer.New(q.Push, nil, e.reg)
	if err != nil {
		t.Fatal(err)
	}
	ix := live.NewIndex(1)
	sh := assembly.NewShard(0, goldenstage.ShardConfig, assembly.Deps{
		Clock: clk, Corrector: clockcorr.New(goldenstage.ClockConfig, nil, e.reg), Flows: ingest.NewFlowIndex(1000), Index: ix, Metrics: e.reg,
		Late: cl.NewLate(closer.NewLateLimits(time.Hour, 100, 1), e.reg), Closed: func(c *assembly.Call) { cl.Closed(c) },
	})
	e.Opener = &Opener{Index: ix, Shards: []*assembly.Shard{sh}, Closer: cl, Queue: q, Storage: s, Clock: clk}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { sh.Run(ctx, e.inbox) })
	writing := false
	e.start = func() { writing = true; wg.Go(func() { q.Run(ctx) }) }
	e.stop = sync.OnceFunc(func() {
		close(e.inbox)
		cancel()
		wg.Wait()
		if writing {
			q.Drain(context.Background())
		}
	})
	t.Cleanup(func() { e.stop(); _ = s.Close() })
	return e
}

func messages(t *testing.T, name string) []*ingest.Item {
	t.Helper()
	r, err := goldenstage.Load(&golden.Case{Dir: filepath.Join("..", "..", "testdata", "golden", name)})
	if err != nil {
		t.Fatal(err)
	}
	var out []*ingest.Item
	for _, in := range r.Inputs {
		if in.Item != nil {
			out = append(out, in.Item)
		}
	}
	return out
}

func (e *collectorEnv) open(t *testing.T, id writeq.UUID) *OpenedCall {
	t.Helper()
	c, err := e.Open(t.Context(), id, access.Everything())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// only is the UUID of the one active call.
func (e *collectorEnv) only(t *testing.T) (id writeq.UUID) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) { //aztarn:allow-sleep the shard is another goroutine
		if rows, _ := e.Index.Query(nil, access.Everything(), 0); len(rows) == 1 {
			id, err := writeq.ParseUUID(rows[0].CallUUID)
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
	}
	t.Fatal("no active call")
	return id
}

// A call is found by the same UUID at every moment: live, closing and
// stored, in this order, never unknown and never with fewer messages.
//
// Requirements: 004/FR-020
func TestOpenAtEveryMoment(t *testing.T) {
	order := map[string]int{CallLive: 1, CallClosing: 2, CallStored: 3}
	e := newCollector(t)
	items := messages(t, "two-node-skew-40ms")
	e.inbox <- *items[0]
	id := e.only(t)
	e.start()
	var stop atomic.Bool
	var wg, live sync.WaitGroup
	for range 3 {
		live.Add(1)
		wg.Go(func() {
			first := sync.OnceFunc(live.Done)
			defer first()
			last, hops := 0, 0
			for end := false; !end; {
				end = stop.Load() // and once more after it
				c, err := e.Open(context.Background(), id, access.Everything())
				if errors.Is(err, assembly.ErrCopies) {
					end = false
					continue
				}
				if err != nil || c.Detail == nil || order[c.Where] < last || len(c.Detail.Hops) < hops || c.Row.UUID != id {
					t.Errorf("after %d with %d hops: %+v %v", last, hops, c, err)
					return
				}
				last, hops = order[c.Where], len(c.Detail.Hops)
				first()
			}
			if last != order[CallStored] {
				t.Errorf("the last place was %d", last)
			}
		})
	}
	live.Wait() // every reader has seen it in progress
	for i, it := range items[1:] {
		c := *it
		c.Arrival = uint64(i + 2)
		e.inbox <- c
	}
	e.stop()
	for end := time.Now().Add(20 * time.Second); e.open(t, id).Where != CallStored; {
		if time.Now().After(end) {
			t.Fatal("the call was not stored")
		}
	}
	stop.Store(true)
	wg.Wait()
}

// Its content is the same in the three places.
//
// Requirements: 004/FR-020
func TestOpenGivesTheSameCall(t *testing.T) {
	for _, name := range []string{"basic-call", "two-node-skew-40ms", "retransmissions-vs-duplicates", "busy"} {
		t.Run(name, func(t *testing.T) {
			e := newCollector(t)
			items := messages(t, name)
			e.inbox <- *items[0]
			id := e.only(t)
			for i, it := range items[1:] {
				c := *it
				c.Arrival = uint64(i + 2)
				e.inbox <- c
			}
			inProgress := e.open(t, id)
			e.stop()
			closing := e.open(t, id)
			if n := e.Queue.Drain(t.Context()); n != 0 {
				t.Fatal(n)
			}
			stored := e.open(t, id)
			if inProgress.Where != CallLive || closing.Where != CallClosing || stored.Where != CallStored {
				t.Fatalf("%s, %s, %s", inProgress.Where, closing.Where, stored.Where)
			}
			if inProgress.Row.CloseReason != "" || inProgress.Row.DurationMS != nil || len(inProgress.Detail.Corrections) == 0 {
				t.Errorf("in progress: %+v", inProgress.Row)
			}
			if !proto.Equal(inProgress.Detail, closing.Detail) {
				t.Error("the detail changed when the call closed")
			}
			if !proto.Equal(closing.Detail, stored.Detail) {
				t.Error("the detail changed when the call was stored")
			}
			utc := func(r *storage.CallRow) {
				r.FirstAt, r.LastAt = r.FirstAt.UTC(), r.LastAt.UTC()
				if r.AnswerAt != nil {
					r.AnswerAt = new(r.AnswerAt.UTC())
				}
			}
			utc(&closing.Row)
			utc(&stored.Row)
			if !reflect.DeepEqual(closing.Row, stored.Row) {
				t.Errorf("the row changed when the call was stored:\n%+v\n%+v", closing.Row, stored.Row)
			}
			// It is also found by its Call-ID now, whatever its age.
			s := New(Options{Storage: e.store, Key: Key{1}, Config: func() config.Search { return config.Defaults().Search }, Clock: clock.Real(), Metrics: e.reg})
			r := ask("callid:"+`"`+stored.Row.CallID+`"`, "", 0)
			r.Range = query.RangeText{From: "1990-01-01"}
			if p := pageOf(t, s, r); len(p.Calls) != 1 || p.Calls[0].UUID != id || p.Partial {
				t.Errorf("%+v", p)
			}
		})
	}
}

func pageOf(t *testing.T, s *Searcher, r Request) *Page {
	t.Helper()
	p, err := s.Calls(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A message that comes after the close is seen while it waits in the queue
// and once when it was stored.
//
// Requirements: 004/FR-020
func TestOpenWithLateAdditions(t *testing.T) {
	e := newCollector(t)
	items := messages(t, "basic-call")
	e.inbox <- *items[0]
	id := e.only(t)
	rec, _ := e.Queue.Find(id)
	if rec != nil {
		t.Fatal("queued while it is active")
	}
	c, err := e.Shards[0].CopyCall(t.Context(), string(items[0].CallID), assembly.UUID(id))
	if err != nil {
		t.Fatal(err)
	}
	e.stop()
	enc, err := calldetail.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	late := func(n byte) *writeq.LateAddition {
		u := writeq.UUID{n}
		b, err := enc.Late(&callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Uuid: u[:], CallUuid: id[:]})
		if err != nil {
			t.Fatal(err)
		}
		day, _ := storage.DayRule{}.DayOf(time.Unix(0, c.FirstNS), time.Now())
		return &writeq.LateAddition{UUID: u, CallUUID: id, Day: day, Detail: b.Data, DetailDictID: b.DictID}
	}
	additions := func(when, where string, want ...byte) {
		t.Helper()
		o := e.open(t, id)
		var got []byte
		for _, a := range o.Additions {
			got = append(got, a.Uuid[0])
		}
		if o.Where != where || o.State != storage.StateFound || string(got) != string(want) {
			t.Errorf("%s: %s, %s, additions %v, want %s with %v", when, o.Where, o.State, got, where, want)
		}
	}
	e.Queue.Push(late(1))
	additions("call and addition wait", CallClosing, 1)
	e.Queue.Drain(t.Context())
	additions("both stored", CallStored, 1)
	e.Queue.Push(late(2))
	additions("one waits", CallStored, 1, 2)
	e.Queue.Push(late(1)) // stored since the queue was looked at
	additions("one is in both places", CallStored, 1, 2)
}

// What cannot be read says so, as it does from the storage.
//
// Requirements: 004/FR-020
func TestOpenWaitingStates(t *testing.T) {
	q := writeq.New(nil, writeq.Options{MaxBytes: 1 << 30})
	o := &Opener{Index: live.NewIndex(1), Queue: q, Clock: clock.Real()}
	push := func(id byte, detail []byte) {
		q.Push(&writeq.CallRecord{UUID: writeq.UUID{id}, Nodes: []string{"edge-a"}, Detail: detail})
	}
	push(1, make([]byte, calldetail.MaxBlock+1))
	push(2, []byte("damaged"))
	for id, want := range map[byte]storage.State{1: storage.StateDetailTooLarge, 2: storage.StateDetailUnreadable, 3: storage.StateNotFound} {
		c, err := o.Open(t.Context(), writeq.UUID{id}, access.Everything())
		if err != nil || c.State != want || c.Detail != nil || (want == storage.StateDetailUnreadable) != strings.Contains(c.Version, "schema") {
			t.Errorf("%d: %+v %v, want %s", id, c, err, want)
		}
	}
}

type countReader struct {
	CallReader
	n int
}

func (r *countReader) ReadCall(ctx context.Context, ref storage.CallRef, s access.Scope) (*storage.StoredCall, error) {
	r.n++
	return r.CallReader.ReadCall(ctx, ref, s)
}

// Outside the scope a call is answered as an unknown one, after the same
// reads.
//
// Requirements: 004/FR-020, 004/FR-035
func TestOpenOutsideTheScope(t *testing.T) {
	e := newCollector(t)
	r := &countReader{CallReader: e.store}
	e.Storage = r
	e.inbox <- *messages(t, "basic-call")[0]
	id := e.only(t)
	mine, _ := access.Nodes(e.open(t, id).Row.Nodes...)
	others, _ := access.Nodes("another-node")
	check := func(when string, reads int) {
		t.Helper()
		r.n = 0
		if c, err := e.Open(t.Context(), id, mine); err != nil || c.Where != when || r.n != reads {
			t.Errorf("%s: %+v %v, %d reads", when, c, err, r.n)
		}
		unknown, err := e.Open(t.Context(), writeq.UUID{1}, others)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []access.Scope{others, {}} {
			r.n = 0
			c, err := e.Open(t.Context(), id, s)
			if err != nil || !reflect.DeepEqual(c, unknown) || r.n != 1 {
				t.Errorf("%s: %+v %v after %d reads, want %+v", when, c, err, r.n, unknown)
			}
		}
	}
	check(CallLive, 0)
	e.stop()
	check(CallClosing, 0)
	e.Queue.Drain(t.Context())
	check(CallStored, 1)
}
