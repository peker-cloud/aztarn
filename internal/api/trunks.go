// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/definitions/numbers"
	"github.com/peker-cloud/aztarn/internal/definitions/trunk"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Bounds of a preview and of the candidates (research R-09).
const (
	previewCalls   = 1000 // stored
	previewDetails = 200
	previewSamples = 5 // of a trunk
	previewMost    = 24 * time.Hour
	maxCandidates  = 20
)

// Trunks is the answer of GET /trunks.
type Trunks struct {
	Version int64        `json:"version"` // of the definitions
	Trunks  []TrunkInUse `json:"trunks"`  // in the order of the definitions
	Without int          `json:"without"` // calls in progress without a trunk
}

// TrunkInUse is a trunk with its calls in progress.
type TrunkInUse struct {
	Name     string `json:"name"`
	Label    string `json:"label"` // the name when it has none
	Enabled  bool   `json:"enabled"`
	Priority int    `json:"priority"`
	Incoming int    `json:"incoming"` // calls in progress that come from it
	Outgoing int    `json:"outgoing"` // calls in progress that go to it
	Calls    int    `json:"calls"`    // in progress; one with it on both sides counts once
}

// TrunkCandidates is the answer of GET /trunks/candidates.
type TrunkCandidates struct {
	Candidates []TrunkCandidate `json:"candidates"` // with most calls first
}

// TrunkCandidate is an address with calls that is in no network of a trunk.
type TrunkCandidate struct {
	Address string `json:"address"`
	From    uint64 `json:"from"` // calls that came from it in the last 24 hours
	To      int    `json:"to"`   // of the newest 1,000 calls of the last hour, those that went to it
}

// PreviewRequest is the body of POST /definitions/preview.
type PreviewRequest struct {
	Definitions definitions.Document `json:"definitions"` // that would be saved
	Last        string               `json:"last"`        // length of the range that ends now, at most 24h, which is the default
}

// Preview is what definitions would do with recent calls. Nothing changed.
type Preview struct {
	Range    Range `json:"range"`
	Calls    int   `json:"calls"`    // that were looked at
	Stored   int   `json:"stored"`   // of them, stored: the newest 1,000 of the range at most
	Live     int   `json:"live"`     // of them, in progress
	More     bool  `json:"more"`     // the range has more stored calls
	Details  int   `json:"details"`  // whose messages were read to compare a header, at most 200
	NotRead  int   `json:"not_read"` // whose header could not be compared: beyond that limit, or without messages
	Withheld bool  `json:"withheld"` // the samples are absent, because they need the permission calls.view

	Trunks       []PreviewTrunk       `json:"trunks"`       // every one that is enabled, in the order of the definitions
	Without      PreviewTrunk         `json:"without"`      // calls without a trunk
	Overlaps     []PreviewOverlap     `json:"overlaps"`     // with most calls first
	Destinations []PreviewDestination `json:"destinations"` // every group

	Tenants       []PreviewTenant `json:"tenants"`        // every one, in the order of the definitions; a call of two counts in both
	WithoutTenant PreviewTenant   `json:"without_tenant"` // calls of no tenant
	Shared        int             `json:"shared"`         // calls of two tenants, which the people of both see
}

// PreviewTrunk is what a trunk would have. A call with two trunks counts in
// both.
type PreviewTrunk struct {
	Name    string          `json:"name"` // empty for the calls without a trunk
	Calls   int             `json:"calls"`
	Share   float64         `json:"share"`   // percentage of the calls
	Before  int             `json:"before"`  // how many of the calls have it now
	Changed int             `json:"changed"` // numbers that would be written in another form
	Samples []PreviewNumber `json:"samples"` // some of them, all different
}

// PreviewNumber is a number that would be written in another form.
type PreviewNumber struct {
	Side     string `json:"side"`     // `caller` or `callee`
	Captured string `json:"captured"` // as the message had it
	Before   string `json:"before"`
	After    string `json:"after"`
}

// PreviewOverlap are calls that more than one trunk matches on the same side.
type PreviewOverlap struct {
	Side   string   `json:"side"`   // `in` or `out`
	Trunks []string `json:"trunks"` // the one that gets the calls first
	Calls  int      `json:"calls"`
}

// PreviewDestination is a group of called numbers.
type PreviewDestination struct {
	Name  string `json:"name"`
	Calls int    `json:"calls"`
}

func trunkEndpoints() []endpoint {
	settings := access.Rule{Permission: access.ManageSettings, Whole: true}
	either := access.Rule{Permission: access.ManageSettings, Or: []access.Permission{access.ManageUsers}, Whole: true}
	return []endpoint{
		{
			method: http.MethodGet, path: "/trunks", doc: "The trunks with their calls in progress.",
			rule: access.Rule{Permission: access.ViewCalls}, answer: Trunks{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.Trunks()) },
		},
		{
			method: http.MethodGet, path: "/trunks/candidates", doc: "Addresses with many calls that are in no trunk. Nothing becomes a trunk by itself.",
			rule: settings, answer: TrunkCandidates{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.TrunkCandidates()) },
		},
		{
			method: http.MethodPost, path: "/definitions/preview", doc: "What trunks, rules for numbers and tenants would do with recent calls, without changing anything. The samples of numbers need calls.view too, and leave an access record.",
			rule: either, body: PreviewRequest{}, most: 2 * definitions.MaxBytes, answer: Preview{}, records: []accesslog.Action{accesslog.Search},
			serve: func(c *call) error {
				var r PreviewRequest
				if err := c.body(&r); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.PreviewDefinitions(&r.Definitions, r.Last))
			},
		},
	}
}

// Trunks returns the trunks whose names the caller may know, with the calls in
// progress that they may see.
func (c *Caller) Trunks() *Trunks {
	d := c.InUse().Document()
	out := &Trunks{Version: d.Version, Trunks: []TrunkInUse{}}
	at := make(map[string]int, len(d.Trunks))
	for i := range d.Trunks {
		t := &d.Trunks[i]
		if !c.scope.SeesTrunk(t.Name) {
			continue
		}
		x := TrunkInUse{Name: t.Name, Label: cmp.Or(t.Label, t.Name), Enabled: t.Enabled == nil || *t.Enabled, Priority: definitions.DefaultPriority}
		if t.Priority != nil {
			x.Priority = *t.Priority
		}
		at[t.Name] = len(out.Trunks)
		out.Trunks = append(out.Trunks, x)
	}
	for r := range c.s.o.Live.Rows(c.scope) {
		if r.TrunkIn == "" && r.TrunkOut == "" {
			out.Without++
			continue
		}
		in, isIn := at[r.TrunkIn]
		to, isOut := at[r.TrunkOut]
		if isIn {
			out.Trunks[in].Incoming++
			out.Trunks[in].Calls++
		}
		if isOut {
			out.Trunks[to].Outgoing++
			if !isIn || in != to {
				out.Trunks[to].Calls++
			}
		}
	}
	return out
}

// TrunkCandidates returns the addresses with most calls that no trunk has.
func (c *Caller) TrunkCandidates() (*TrunkCandidates, error) {
	s, err := c.searcher()
	if err != nil {
		return nil, err
	}
	m := trunk.Compile(c.InUse().Document())
	found := map[string]*TrunkCandidate{}
	add := func(addr string) *TrunkCandidate {
		a, err := netip.ParseAddr(addr)
		if err != nil || m.Knows(a) {
			return &TrunkCandidate{}
		}
		if found[addr] == nil {
			found[addr] = &TrunkCandidate{Address: addr}
		}
		return found[addr]
	}
	n, err := c.Counts(search.CountRequest{Type: storage.TypeMinute, Range: query.RangeText{Last: "24h"}, Step: 24 * time.Hour, By: []storage.Dimension{storage.BySource}})
	if err != nil {
		return nil, err
	}
	for _, p := range n.Points {
		if p.Group != storage.OtherGroups {
			add(n.Groups[p.Group][0]).From += p.Count
		}
	}
	rows, _, _, err := c.recent(s, "/trunks/candidates", "1h")
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if d := rows[i].Dst; d != nil {
			add(d.Addr().String()).To++
		}
	}
	out := &TrunkCandidates{Candidates: []TrunkCandidate{}}
	for _, x := range found {
		out.Candidates = append(out.Candidates, *x)
	}
	slices.SortFunc(out.Candidates, func(a, b TrunkCandidate) int {
		return cmp.Or(cmp.Compare(max(b.From, uint64(b.To)), max(a.From, uint64(a.To))), strings.Compare(a.Address, b.Address))
	})
	out.Candidates = out.Candidates[:min(len(out.Candidates), maxCandidates)]
	return out, nil
}

// recent returns the newest stored calls of a range that ends now, up to the
// limit of a preview.
func (c *Caller) recent(s Searcher, endpoint, last string) (rows []storage.CallRow, r query.Range, more bool, err error) {
	q := search.Request{Identity: c.who, Endpoint: endpoint, Range: query.RangeText{Last: last}, Limit: search.MaxLimit}
	for {
		p, err := s.Calls(c.ctx, q)
		if err != nil {
			return nil, r, false, err
		}
		if q.Cursor == "" {
			r = p.Range
		}
		rows = append(rows, p.Calls...)
		if p.Next == "" || p.Partial || len(rows) >= previewCalls {
			return rows, r, p.Next != "" || p.Partial, nil
		}
		q.Cursor = p.Next
	}
}

// PreviewDefinitions assigns recent calls to the trunks of next, writes their
// numbers as it says, and changes nothing.
func (c *Caller) PreviewDefinitions(next *definitions.Document, last string) (*Preview, error) {
	last = cmp.Or(last, "24h")
	length, err := time.ParseDuration(last)
	if err != nil || length < time.Minute || length > previewMost {
		return nil, invalid("last is not a length between 1m and 24h")
	}
	if err := definitions.Validate(next); err != nil {
		return nil, err
	}
	p := &previewer{c: c, trunks: trunk.Compile(next), numbers: numbers.Compile(next), at: map[string]int{}, tenants: map[string]int{}, use: definitions.Compile(next), overlaps: map[string]int{}, samples: c.who.Can(access.ViewCalls)}
	out := &p.out
	out.Withheld, out.Trunks, out.Overlaps, out.Destinations = !p.samples, []PreviewTrunk{}, []PreviewOverlap{}, []PreviewDestination{}
	out.Without.Samples, out.Tenants = []PreviewNumber{}, []PreviewTenant{}
	for i := range next.Tenants {
		p.tenants[next.Tenants[i].Name] = i
		out.Tenants = append(out.Tenants, PreviewTenant{Name: next.Tenants[i].Name})
	}
	for i := range next.Trunks {
		if t := &next.Trunks[i]; t.Enabled == nil || *t.Enabled {
			p.at[t.Name] = len(out.Trunks)
			out.Trunks = append(out.Trunks, PreviewTrunk{Name: t.Name, Samples: []PreviewNumber{}})
		}
	}
	for i := range next.Destinations {
		out.Destinations = append(out.Destinations, PreviewDestination{Name: next.Destinations[i].Name})
	}

	now := c.s.o.Clock.Now()
	out.Range = Range{From: now.Add(-length).UTC(), To: now.UTC()}
	var rows []storage.CallRow
	if c.s.o.Searcher != nil {
		var r query.Range
		if rows, r, out.More, err = c.recent(c.s.o.Searcher, "/definitions/preview", last); err != nil {
			return nil, err
		}
		out.Range = Range{From: r.From, To: r.To}
	}
	if p.samples { // numbers of calls are about to be read
		n := len(rows)
		if err := c.record(accesslog.Record{Action: accesslog.Search, Object: &accesslog.Object{Query: new(""), From: &out.Range.From, To: &out.Range.To}, Calls: &n}); err != nil {
			return nil, err
		}
	}
	for i := range rows {
		r := &rows[i]
		x := previewed{id: r.UUID, nodes: r.Nodes, caller: r.Caller, callee: r.Callee, callerDigits: r.CallerDigits, calleeDigits: r.CalleeDigits, in: r.Trunk, out: r.TrunkOut, tenants: r.Places().Tenants, first: deref(r.CountNode)}
		if r.Src != nil {
			x.src = *r.Src
		}
		if r.Dst != nil {
			x.dst = *r.Dst
		}
		if err := p.add(&x); err != nil {
			return nil, err
		}
		out.Stored++
	}
	for r := range c.s.o.Live.Rows(c.scope) {
		id, err := writeq.ParseUUID(r.CallUUID)
		if err != nil {
			continue
		}
		v := r.Values()
		if err := p.add(&previewed{id: id, nodes: r.NodeIDs, src: r.Src, dst: r.Dst, caller: v.From.User, callee: v.To.User, callerDigits: v.From.Digits, calleeDigits: v.To.Digits, in: v.TrunkIn, out: v.TrunkOut, tenants: r.Places().Tenants}); err != nil {
			return nil, err
		}
		out.Live++
	}
	return p.finish(), nil
}

// previewer adds up a preview.
type previewer struct {
	c        *Caller
	trunks   *trunk.Matcher
	numbers  *numbers.Rules
	samples  bool
	use      *definitions.Set
	at       map[string]int // index of a trunk in out.Trunks
	tenants  map[string]int // index in out.Tenants
	overlaps map[string]int // index in out.Overlaps
	out      Preview
}

// previewed is a call of a preview, stored or in progress.
type previewed struct {
	id                         writeq.UUID
	nodes                      []string
	src, dst                   netip.AddrPort
	caller, callee             *string
	callerDigits, calleeDigits *string
	in, out                    *string // trunks that it has
	tenants                    [2]string
	first                      string // node that observed it first, when it is known
}

func (p *previewer) add(x *previewed) error {
	hops := []trunk.Hop{{Src: x.src, Dst: x.dst, Nodes: x.nodes, Answered: true}}
	if p.trunks.NeedsHeader(x.src) || p.trunks.NeedsHeader(x.dst) {
		read, err := p.read(x.id)
		if err != nil {
			return err
		}
		if read != nil {
			hops = read
		} else {
			p.out.NotRead++
		}
	}
	in, out := p.trunks.FindAll(hops)
	for side, l := range map[string][]string{"in": in, "out": out} {
		if len(l) < 2 {
			continue
		}
		key := side + " " + strings.Join(l, " ")
		i, ok := p.overlaps[key]
		if !ok {
			i = len(p.out.Overlaps)
			p.overlaps[key] = i
			p.out.Overlaps = append(p.out.Overlaps, PreviewOverlap{Side: side, Trunks: l})
		}
		p.out.Overlaps[i].Calls++
	}
	first := func(l []string) string {
		if len(l) == 0 {
			return ""
		}
		return l[0]
	}
	from, to := first(in), first(out)
	p.out.Calls++
	groups := []*PreviewTrunk{&p.out.Without}
	if from != "" || to != "" {
		groups = groups[:0]
		if from != "" {
			groups = append(groups, &p.out.Trunks[p.at[from]])
		}
		if to != "" && to != from {
			groups = append(groups, &p.out.Trunks[p.at[to]])
		}
	}
	for _, g := range groups {
		g.Calls++
	}
	p.whose(x, from, to)
	before := false
	for i, s := range []*string{x.in, x.out} {
		if s == nil || i == 1 && x.in != nil && *x.in == *s {
			continue
		}
		before = true
		if j, ok := p.at[*s]; ok {
			p.out.Trunks[j].Before++
		}
	}
	if !before {
		p.out.Without.Before++
	}
	number := func(side string, user, now *string) string {
		if user == nil {
			return ""
		}
		d, ok := query.Digits(*user)
		if !ok {
			return ""
		}
		after := p.numbers.Normalize(side, d, from, to)
		if n := (PreviewNumber{Side: side, Captured: *user, Before: d, After: after}); now != nil {
			if n.Before = *now; n.Before != after {
				for _, g := range groups {
					g.Changed++
					if p.samples && len(g.Samples) < previewSamples && !slices.Contains(g.Samples, n) {
						g.Samples = append(g.Samples, n)
					}
				}
			}
		}
		return after
	}
	number(definitions.SideCaller, x.caller, x.callerDigits)
	if callee := number(definitions.SideCallee, x.callee, x.calleeDigits); callee != "" {
		if d := p.numbers.Destination(callee); d != "" {
			p.out.Destinations[slices.IndexFunc(p.out.Destinations, func(x PreviewDestination) bool { return x.Name == d })].Calls++
		}
	}
	return nil
}

// whose adds up the tenants that a call would have, and those that it has.
func (p *previewer) whose(x *previewed, from, to string) {
	node := x.first
	if node == "" && len(x.nodes) > 0 {
		node = x.nodes[0]
	}
	tenant, other := p.use.TenantsOf(from, to, node)
	if other != "" {
		p.out.Shared++
	}
	count := func(names [2]string, add func(*PreviewTenant)) {
		if names[0] == "" {
			add(&p.out.WithoutTenant)
			return
		}
		for _, n := range names {
			if i, ok := p.tenants[n]; ok {
				add(&p.out.Tenants[i])
			}
		}
	}
	count([2]string{tenant, other}, func(t *PreviewTenant) { t.Calls++ })
	count(x.tenants, func(t *PreviewTenant) { t.Before++ })
}

// read returns the way of a call from its messages; nil when they cannot be
// read, or too many were.
func (p *previewer) read(id writeq.UUID) ([]trunk.Hop, error) {
	if p.out.Details == previewDetails || p.c.s.o.Opener == nil {
		return nil, nil
	}
	found, err := p.c.s.o.Opener.Open(p.c.ctx, id, p.c.scope)
	switch {
	case errors.Is(err, assembly.ErrCopies):
		return nil, nil
	case err != nil:
		return nil, err
	}
	hops := trunk.Hops(found.Detail)
	if len(hops) == 0 {
		return nil, nil
	}
	p.out.Details++
	return hops, nil
}

func (p *previewer) finish() *Preview {
	share := func(t *PreviewTrunk) {
		if p.out.Calls > 0 {
			t.Share = 100 * float64(t.Calls) / float64(p.out.Calls)
		}
	}
	for i := range p.out.Trunks {
		share(&p.out.Trunks[i])
	}
	share(&p.out.Without)
	if p.out.Calls > 0 {
		for i := range p.out.Tenants {
			p.out.Tenants[i].Share = 100 * float64(p.out.Tenants[i].Calls) / float64(p.out.Calls)
		}
		p.out.WithoutTenant.Share = 100 * float64(p.out.WithoutTenant.Calls) / float64(p.out.Calls)
	}
	slices.SortStableFunc(p.out.Overlaps, func(a, b PreviewOverlap) int {
		return cmp.Or(b.Calls-a.Calls, strings.Compare(a.Side, b.Side), slices.Compare(a.Trunks, b.Trunks))
	})
	return &p.out
}
