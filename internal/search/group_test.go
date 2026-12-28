// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

func only(t *testing.T, nodes ...string) access.Scope {
	t.Helper()
	s, err := access.Nodes(nodes...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type memoryLinks []correlation.Link

func (m memoryLinks) Links(legs []correlation.Ref) (out []correlation.Link, _ error) {
	for _, l := range m {
		if slices.ContainsFunc(legs, func(r correlation.Ref) bool { return r.ID == l.A.ID || r.ID == l.B.ID }) {
			out = append(out, l)
		}
	}
	return out, nil
}

// groupEnv has calls named by a letter: capitals are in progress, the others
// stored. Each starts a second after the one before, on a node of its name.
type groupEnv struct {
	*testing.T
	*Groups
	store *sqlite.Store
	base  time.Time
	ids   storage.Sequence
}

func (e *groupEnv) ref(name string) correlation.Ref {
	i := int(strings.ToLower(name)[0] - 'a')
	at := e.base.Add(time.Duration(i) * time.Second)
	return correlation.Ref{ID: correlation.ID{15: byte(i + 1)}, Day: int32(storage.DateOf(e.base)), Start: at.UnixNano(), CallID: name}
}

func (e *groupEnv) record(name string) *writeq.CallRecord {
	r := e.ref(name)
	at := time.Unix(0, r.Start).UTC()
	return &writeq.CallRecord{UUID: writeq.UUID(r.ID), Day: storage.Date(r.Day), CallID: name, CloseReason: "bye", FirstAt: at, LastAt: at.Add(time.Minute), Nodes: []string{"node-" + strings.ToLower(name)}}
}

func (e *groupEnv) link(a, b string, state correlation.State, confidence int) correlation.Link {
	ev := correlation.Evidence{Method: correlation.ByHeader, Name: "X-CID", Value: "7"}
	if confidence != 0 {
		ev = correlation.Evidence{Method: correlation.BySimilarity, Score: confidence}
	}
	return correlation.Link{A: e.ref(a), B: e.ref(b), State: state, Confidence: confidence, Evidence: []correlation.Evidence{ev}, FoundAt: e.base}
}

func (e *groupEnv) save(l correlation.Link, by string) {
	e.Helper()
	row := func(a, b correlation.Ref, first bool) storage.Link {
		x := storage.Link{
			ID: e.ids.Next(e.base), Call: callRef(a), Other: callRef(b), First: first, Method: string(l.Method()), Kind: l.Method().Kind(), Confidence: l.Confidence,
			State: string(l.State), Evidence: l.EvidenceJSON(), FoundAt: l.FoundAt, At: e.base,
		}
		if by != "" {
			x.ByID, x.ByName, x.Note = "id-"+by, by, "seen"
		}
		return x
	}
	if _, err := e.store.AddLinks(e.Context(), []storage.Link{row(l.A, l.B, true), row(l.B, l.A, false)}); err != nil {
		e.Fatal(err)
	}
}

func newGroups(t *testing.T, stored, inProgress string) *groupEnv {
	t.Helper()
	e := &groupEnv{T: t, base: time.Now().UTC().Truncate(time.Second)}
	reg := metrics.New()
	s, err := sqlite.Open(t.Context(), sqlite.Options{Dir: filepath.Join(t.TempDir(), "data"), Metrics: reg}, sqlite.StartOptions{Days: []storage.Date{storage.DateOf(e.base)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	e.store = s
	ix := live.NewIndex(1)
	e.Groups = &Groups{Index: ix, Queue: writeq.New(s, writeq.Options{MaxBytes: 1 << 20, Batch: 10, Clock: clock.Real(), Metrics: reg}), Storage: s}
	var recs []writeq.Record
	for _, c := range stored {
		recs = append(recs, e.record(string(c)))
	}
	if err := s.Write(t.Context(), recs); err != nil {
		t.Fatal(err)
	}
	for _, c := range inProgress {
		r := e.record(string(c))
		ix.Part(0).Put(&live.IndexRow{CallUUID: r.UUID.String(), CallID: r.CallID, FirstAt: r.FirstAt, NodeIDs: r.Nodes, Caller: "5550001"})
	}
	return e
}

func (e *groupEnv) of(name string, s access.Scope) *CallGroup {
	e.Helper()
	g, err := e.Of(e.Context(), e.ref(name), s)
	if err != nil {
		e.Fatal(err)
	}
	return g
}

func names(g *CallGroup) (out string) {
	for _, l := range g.Legs {
		out += l.Row.CallID
	}
	return out
}

func between(l []LegLink) (out []string) {
	for _, x := range l {
		out = append(out, string(rune('a'+x.A.ID[15]-1))+string(rune('a'+x.B.ID[15]-1)))
	}
	return out
}

// A whole call is the same from each of its legs, in progress, waiting or
// stored.
//
// Requirements: 007/FR-004, 007/FR-009, 007/FR-024
func TestGroupOf(t *testing.T) {
	e := newGroups(t, "acez", "D")
	e.Queue.Push(e.record("b"))
	all := access.Everything()
	if g := e.of("a", all); g != nil {
		t.Errorf("without links: %+v", g)
	}
	e.save(e.link("a", "b", correlation.Automatic, 0), "")
	e.save(e.link("b", "c", correlation.Automatic, 80), "")
	e.save(e.link("a", "e", correlation.Rejected, 76), "ana")
	e.Memory = memoryLinks{e.link("c", "d", correlation.Automatic, 90), e.link("b", "c", correlation.Automatic, 85)}
	for _, open := range []string{"a", "b", "c", "d"} {
		g := e.of(open, all)
		if g == nil || names(g) != "abcD" || g.ID != e.ref("a").ID || g.Hidden+g.Expired != 0 || g.More || !reflect.DeepEqual(between(g.Links), []string{"ab", "bc", "cd"}) || !reflect.DeepEqual(between(g.Others), []string{"ae"}) {
			t.Fatalf("from %s: %+v", open, g)
		}
		if g.Legs[0].Where != CallStored || g.Legs[1].Where != CallClosing || g.Legs[3].Where != CallLive || *g.Legs[3].Row.Caller != "5550001" {
			t.Errorf("from %s: %+v", open, g.Legs)
		}
		if g.Links[1].Confidence != 85 || g.Links[0].Evidence[0].Value != "7" || g.Others[0].Review == nil || g.Others[0].Review.ByName != "ana" || g.Others[0].Review.Note != "seen" {
			t.Errorf("from %s: %+v %+v", open, g.Links, g.Others)
		}
	}
	if g := e.of("a", all); g.Leg(e.ref("d").ID).Confidence != 85 || g.Leg(e.ref("d").ID).Kind != correlation.Probable || g.Leg(e.ref("b").ID).Kind != correlation.Deterministic {
		t.Errorf("confidence: %+v", g.Legs)
	}
	// Only a rejected link: no legs, and the link for who asks.
	if g := e.of("e", all); g == nil || len(g.Legs) != 0 || len(g.Others) != 1 {
		t.Errorf("rejected: %+v", g)
	}
	// What a person said counts over the memory.
	e.save(e.link("b", "c", correlation.Rejected, 80), "ana")
	if g := e.of("a", all); names(g) != "ab" || !reflect.DeepEqual(between(g.Others), []string{"ae", "bc"}) {
		t.Errorf("rejected in the middle: %+v", g)
	}
}

// A leg out of reach is only a number, also when it is the first one.
//
// Requirements: 007/FR-004, 007/FR-027
func TestGroupHidesLegs(t *testing.T) {
	e := newGroups(t, "abc", "")
	e.save(e.link("a", "b", correlation.Automatic, 0), "")
	e.save(e.link("b", "c", correlation.Automatic, 0), "")
	e.save(e.link("c", "f", correlation.Automatic, 0), "") // f is not stored any more
	e.save(e.link("b", "g", correlation.Rejected, 76), "ana")
	g := e.of("b", only(t, "node-b", "node-c"))
	if names(g) != "bc" || g.ID != e.ref("b").ID || g.Hidden != 1 || g.Expired != 1 || !reflect.DeepEqual(between(g.Links), []string{"bc"}) || len(g.Others) != 0 {
		t.Errorf("%+v", g)
	}
	if g := e.of("b", only(t, "node-b")); names(g) != "b" || g.Hidden != 2 || len(g.Links) != 0 {
		t.Errorf("only its own: %+v", g)
	}
}

// Requirements: 007/FR-025, 007/FR-027
func TestSizes(t *testing.T) {
	e := newGroups(t, "abcdefghijz", "")
	e.save(e.link("a", "b", correlation.Automatic, 0), "")
	e.save(e.link("c", "d", correlation.Rejected, 80), "")
	for i := 'e'; i < 'j'; i++ { // a chain of six
		e.save(e.link(string(i), string(i+1), correlation.Automatic, 0), "")
	}
	page := func(s access.Scope, calls ...string) map[string]Size {
		t.Helper()
		var refs []correlation.Ref
		for _, c := range calls {
			refs = append(refs, e.ref(c))
		}
		got, err := e.Sizes(t.Context(), refs, s)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Size{}
		for _, c := range calls {
			if x, ok := got[e.ref(c).ID]; ok {
				out[c] = x
			}
		}
		return out
	}
	all := access.Everything()
	for _, c := range []struct {
		scope access.Scope
		calls []string
		want  map[string]Size
	}{
		{all, []string{"a", "c", "d", "z"}, map[string]Size{"a": {Legs: 2, More: false}}},
		{all, []string{"a", "b"}, map[string]Size{"a": {Legs: 2, More: false}, "b": {Legs: 2, More: false}}},
		{all, []string{"a", "e"}, map[string]Size{"a": {Legs: 2, More: false}, "e": {Legs: 5, More: true}}},
		{all, []string{"g"}, map[string]Size{"g": {Legs: 6, More: false}}},
		{all, []string{"e", "i"}, map[string]Size{"e": {Legs: 6, More: false}, "i": {Legs: 6, More: false}}},
		{only(t, "node-a", "node-g", "node-h"), []string{"a", "g"}, map[string]Size{"a": {Legs: 1, More: false}, "g": {Legs: 2, More: false}}},
		{all, nil, map[string]Size{}},
	} {
		if got := page(c.scope, c.calls...); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: %v, want %v", c.calls, got, c.want)
		}
	}
}
