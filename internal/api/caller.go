// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"context"
	"errors"
	"iter"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/conf"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/ladder"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/search/saved"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Caller is a request that passed the access decision, of the API or of a
// page. Its functions are everything that both can do: they limit the data
// to what the caller may see and write the access record before they return
// anything (spec 005 R-02).
type Caller struct {
	s      *Server
	ctx    context.Context
	id     string // of the request
	from   netip.Addr
	client string           // User-Agent, for the records
	who    *access.Identity // nil for a public endpoint
	scope  access.Scope

	session string // ID, for a request with a session

	place   string // the endpoint or page, never the address of a request
	records []accesslog.Action
}

// Request is what a page knows about a request.
type Request struct {
	ID      string
	From    netip.Addr
	Client  string // User-Agent
	Who     *access.Identity
	Rule    access.Rule
	Session string             // ID; empty without one
	Place   string             // the path in the page table
	Records []accesslog.Action // that it may write; others are refused
}

// Caller decides about a request of a page, as the API does about its own.
func (s *Server) Caller(ctx context.Context, r Request) (*Caller, error) {
	scope, err := access.Decide(r.Who, r.Rule)
	if err != nil {
		return nil, err
	}
	who, scope := s.within(r.Who, scope)
	return &Caller{s: s, ctx: ctx, id: r.ID, from: r.From, client: r.Client, who: who, scope: scope, session: r.Session, place: r.Place, records: r.Records}, nil
}

// current tells whether who asked is still who they were, for a stream: its
// end can come before the stream is counted.
func (c *Caller) current() bool {
	now, ok := c.s.o.Current(c.who.Ref())
	return ok && now.Generation == c.who.Generation && now.Can(access.ViewCalls) && (c.session == "" || c.s.o.Sessions.Open(c.session))
}

// record writes what the request did, before its answer. Without the
// record there is no answer.
func (c *Caller) record(r accesslog.Record) error {
	if !slices.Contains(c.records, r.Action) {
		return errors.New("api: " + c.place + " does not declare the record " + string(r.Action))
	}
	r.ID, r.Who, r.Client = c.id, accesslog.WhoIs(c.who), c.client
	if c.from.IsValid() {
		r.From = c.from.String()
	}
	if r.Result == "" {
		r.Result = accesslog.OK
	}
	return c.s.o.AccessLog.Write(r)
}

// recordOutcome records an action that failed with err, or that did not. It
// returns err, or why there is no record.
func (c *Caller) recordOutcome(rec accesslog.Record, err error) error {
	if err != nil {
		status, body, _ := describe(err, c.id)
		rec.Code, rec.Result = body.Error.Code, accesslog.Refused
		if status >= http.StatusInternalServerError {
			rec.Result = accesslog.Failed
		}
	}
	if werr := c.record(rec); werr != nil {
		return werr
	}
	return err
}

// SearchRequest is a page of a search.
type SearchRequest struct {
	Query  string
	Range  query.RangeText
	Saved  *string // ID of a saved search, instead of the query and range
	Limit  int
	Cursor string
}

func (c *Caller) searcher() (Searcher, error) {
	if c.s.o.Searcher == nil {
		return nil, errcode.New(errcode.APIStorageNotAvailable)
	}
	return c.s.o.Searcher, nil
}

// Search finds stored calls.
func (c *Caller) Search(r SearchRequest) (*Calls, error) {
	p, err := c.search(accesslog.Search, "/calls", r, accesslog.Object{}, func(s Searcher, r search.Request) (*search.Page, error) { return s.Calls(c.ctx, r) })
	if err != nil {
		return nil, err
	}
	out := Calls{Calls: make([]FoundCall, len(p.Calls)), PageInfo: c.pageInfo(p)}
	for i := range p.Calls {
		out.Calls[i] = foundCall(p, i, &c.scope)
	}
	if err := c.countLegs(p.Calls, func(i int) *Call { return &out.Calls[i].Call }); err != nil {
		return nil, err
	}
	return &out, nil
}

// countLegs writes the size of the whole call of each row, with one read for
// all of them.
func (c *Caller) countLegs(rows []storage.CallRow, call func(int) *Call) error {
	if c.s.o.Groups == nil || len(rows) == 0 {
		return nil
	}
	refs := make([]correlation.Ref, len(rows))
	for i := range rows {
		refs[i] = search.RefOf(&rows[i])
	}
	sizes, err := c.s.o.Groups.Sizes(c.ctx, refs, c.scope)
	if err != nil {
		return err
	}
	for i, r := range refs {
		x := call(i)
		x.Legs, x.LegsMore = legsOf(sizes[r.ID])
	}
	return nil
}

// legsOf is null for a call without linked legs that the caller may see.
func legsOf(n correlation.Size) (*int, bool) {
	if n.Legs < 2 {
		return nil, false
	}
	return &n.Legs, n.More
}

func foundCall(p *search.Page, i int, s *access.Scope) FoundCall {
	r := &p.Calls[i]
	f := FoundCall{Call: callRow(r, false, s), Detail: "expired"}
	var stored bool
	if stored, f.Rehydrated = p.Detail(r.Day); stored {
		f.Detail = "stored"
	}
	return f
}

// SearchRanges returns the range of a search that has none, and the longest
// one.
func (c *Caller) SearchRanges() (without, most time.Duration) {
	s := c.s.o.Search()
	return s.DefaultRange.D(), s.MaxRange.D()
}

// Counts adds the counts per minute.
func (c *Caller) Counts(r search.CountRequest) (*search.Counts, error) {
	s, err := c.searcher()
	if err != nil {
		return nil, err
	}
	r.Identity = c.who
	return s.Counts(c.ctx, r)
}

// SearchTransactions finds requests outside calls.
func (c *Caller) SearchTransactions(r SearchRequest) (*Transactions, error) {
	p, err := c.search(accesslog.TransactionsSearch, "/transactions", r, accesslog.Object{}, func(s Searcher, r search.Request) (*search.Page, error) { return s.Transactions(c.ctx, r) })
	if err != nil {
		return nil, err
	}
	out := Transactions{Transactions: make([]Transaction, len(p.Transactions)), PageInfo: c.pageInfo(p)}
	for i := range p.Transactions {
		out.Transactions[i] = transaction(&p.Transactions[i])
	}
	return &out, nil
}

// search runs a search and records its first page: every other page needs
// the cursor that the first one gave. A cursor belongs to its endpoint. object
// has what else was asked for.
func (c *Caller) search(action accesslog.Action, endpoint string, in SearchRequest, object accesslog.Object, run func(Searcher, search.Request) (*search.Page, error)) (*search.Page, error) {
	s, err := c.searcher()
	if err != nil {
		return nil, err
	}
	r := search.Request{Identity: c.who, Endpoint: endpoint, Query: in.Query, Range: in.Range, Limit: in.Limit, Cursor: in.Cursor}
	id := ""
	if in.Saved != nil {
		id = *in.Saved
		var x saved.Search
		if x, err = c.s.o.Saved.Get(c.who, id); err == nil {
			r.Query, r.Range = x.Query, x.Range.Text()
		}
	}
	var p *search.Page
	if err == nil {
		p, err = run(s, r)
	}
	if r.Cursor != "" {
		return p, err
	}
	object.Query, object.Saved = &r.Query, clip(id)
	rec := accesslog.Record{Action: action, Object: &object}
	if err == nil {
		n := len(p.Calls) + len(p.Transactions)
		rec.Object.From, rec.Object.To, rec.Calls = &p.Range.From, &p.Range.To, &n
		if p.Partial {
			rec.Result = accesslog.Partial
		}
	}
	if err := c.recordOutcome(rec, err); err != nil {
		return nil, err
	}
	return p, nil
}

// Opened is a call with its messages, which are made one by one.
type Opened struct {
	CallHead
	Count    int // of Messages
	Messages iter.Seq[Message]

	found *search.OpenedCall
}

// OpenCall opens a call, wherever it is. With raw, and the permission for
// it, the messages have their captured text, and it leaves a record.
func (c *Caller) OpenCall(uuid string, raw bool) (*Opened, error) {
	return c.open(uuid, raw, always)
}

// look reads a call for an action that leaves a record of its own.
func (c *Caller) look(uuid string) (*Opened, error) {
	id, _, err := c.opening(uuid, false)
	if err != nil {
		return nil, err
	}
	found, err := c.find(id)
	if err != nil {
		return nil, err
	}
	return c.opened(found, new("request"), nil)
}

func (c *Caller) find(id writeq.UUID) (*search.OpenedCall, error) {
	found, err := c.s.o.Opener.Open(c.ctx, id, c.scope)
	if errors.Is(err, assembly.ErrCopies) {
		return nil, errcode.Wrap(errcode.SearchBusy, err)
	}
	return found, err
}

// recordOpen says that somebody opened a call without its captured text,
// once an hour.
func (c *Caller) recordOpen(call string) error {
	return c.s.opens.Do(string(c.who.Kind)+"/"+c.who.ID+"/"+call, c.s.o.Clock.Now(), func() error {
		return c.record(accesslog.Record{Action: accesslog.CallOpen, Object: &accesslog.Object{Call: call}})
	})
}

// OpenCallOnce opens a call with its captured text for somebody who may have
// read it a moment ago. once gets what leaves the record, and calls it
// unless there is one of the same visit.
func (c *Caller) OpenCallOnce(uuid string, once func(record func() error) error) (*Opened, error) {
	return c.open(uuid, true, func(_ int, record func() error) error { return once(record) })
}

// OpenMessage opens one message of a call with its captured text, by its
// position. It leaves a record each time.
func (c *Caller) OpenMessage(uuid string, seq int) (*Opened, *Message, error) {
	out, err := c.open(uuid, true, func(count int, record func() error) error {
		if seq < 1 || seq > count {
			return errcode.New(errcode.APINotFound)
		}
		return record()
	})
	if err != nil {
		return nil, nil, err
	}
	for m := range out.Messages {
		if m.Seq == seq {
			return out, &m, nil
		}
	}
	return nil, nil, errcode.New(errcode.APINotFound) // only its summary is stored
}

// reading decides about captured text that is about to be returned: how many
// messages have it, and what leaves the access record.
type reading func(count int, record func() error) error

func always(_ int, record func() error) error { return record() }

func (c *Caller) open(uuid string, raw bool, read reading) (*Opened, error) {
	id, withheld, err := c.opening(uuid, raw)
	if err != nil {
		return nil, err
	}
	found, err := c.find(id)
	if err != nil {
		return nil, err
	}
	out, err := c.opened(found, withheld, read)
	if err == nil && (withheld != nil || out.Count == 0) {
		err = c.recordOpen(found.Row.UUID.String())
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Caller) opened(found *search.OpenedCall, withheld *string, read reading) (out *Opened, err error) {
	if found.State == storage.StateNotFound {
		return nil, errcode.New(errcode.APINotFound)
	}
	d := found.Detail
	out = &Opened{found: found, CallHead: CallHead{
		State: found.Where, Call: callRow(&found.Row, found.Where == search.CallLive, &c.scope), DetailState: string(found.State), Archived: found.Archived, Rehydrated: found.Rehydrated,
		OrderConflict: d.GetOrderConflict(), Overflow: counts(d.GetOverflow()), RawWithheld: withheld,
		Corrections: corrections(d.GetCorrections()), Flows: flows(d.GetFlows()), RTCP: rtcp(d.GetRtcp()),
	}}
	for _, a := range found.Additions {
		out.RTCP = append(out.RTCP, rtcp(a.GetRtcp())...)
	}
	if withheld != nil {
		read = nil
	}
	out.Messages, out.Count, err = c.messages(d, found.Additions, read, &accesslog.Object{Call: found.Row.UUID.String()})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// opening reads what to open, and why it comes without its captured text,
// if it does.
func (c *Caller) opening(uuid string, raw bool) (id writeq.UUID, withheld *string, err error) {
	if id, err = writeq.ParseUUID(uuid); err != nil {
		return id, nil, errcode.New(errcode.APINotFound)
	}
	switch {
	case !c.who.Can(access.ViewRaw):
		return id, new("permission"), nil
	case !raw:
		return id, new("request"), nil
	}
	return id, nil, nil
}

// messages returns the messages of a detail and how many they are. With
// read they have their captured text, and the access record is written
// first.
func (c *Caller) messages(d *callv1.CallDetail, late []*callv1.LateAddition, read reading, object *accesslog.Object) (iter.Seq[Message], int, error) {
	hops := ladder.Merge(d, late)
	if read != nil && len(hops) > 0 {
		record := func() error { return c.record(accesslog.Record{Action: accesslog.CallReadRaw, Object: object}) }
		if err := read(len(hops), record); err != nil {
			return nil, 0, err
		}
	}
	return func(yield func(Message) bool) {
		for i, h := range hops {
			if !yield(message(i+1, h, read != nil, c.who.Can(access.ListenAudio))) {
				return
			}
		}
	}, len(hops), nil
}

// LiveCalls returns the calls in progress that match a query.
func (c *Caller) LiveCalls(text string) (*LiveCalls, error) {
	out := LiveCalls{Calls: []LiveCall{}}
	if err := c.LookLive(text, func(q *query.Query, s access.Scope) int {
		var rows []*live.IndexRow
		rows, out.More = c.s.o.Live.Query(q, s, live.MaxRows)
		sizes := c.s.o.Live.Sizes(rows, s)
		for _, r := range rows {
			out.Calls = append(out.Calls, liveCall(r, sizes[r.CallUUID], &c.scope))
		}
		return len(rows)
	}); err != nil {
		return nil, err
	}
	return &out, nil
}

// liveQuery reads a query over the calls in progress.
func (c *Caller) liveQuery(text string) (*query.Query, error) {
	q, err := query.Parse(text, query.Live)
	if err != nil {
		return nil, err
	}
	q = q.WithForms(c.s.o.Forms)
	if c.s.o.Groups == nil {
		return q, nil
	}
	return q.WithLegs(func(call string) ([]string, error) { return c.s.o.Groups.Legs(c.ctx, call, c.scope) })
}

// LookLive lets look read the calls in progress that match a query within
// what the caller may see, and records how many it says that it read.
func (c *Caller) LookLive(text string, look func(*query.Query, access.Scope) int) error {
	q, err := c.liveQuery(text)
	rec := accesslog.Record{Action: accesslog.LiveSearch, Object: &accesslog.Object{Query: &text}}
	if err == nil {
		rec.Calls = new(look(q, c.scope))
	}
	return c.recordOutcome(rec, err)
}

// Nodes returns the nodes that the caller may see.
func (c *Caller) Nodes() *Nodes {
	out := Nodes{Nodes: []Node{}}
	for _, n := range c.s.o.Nodes.List() {
		if c.scope.SeesNode(n.ID) {
			out.Nodes = append(out.Nodes, node(&n))
		}
	}
	slices.SortFunc(out.Nodes, func(a, b Node) int { return cmp.Compare(a.ID, b.ID) })
	return &out
}

// actor is who asked, for the audit.
func (c *Caller) actor() state.Actor {
	a := state.Actor{Kind: string(c.who.Kind), ID: c.who.ID, User: c.who.Name, Client: c.client}
	if o := c.who.Owner; o != nil {
		a.Kind, a.ID, a.User, a.Token = string(access.KindUser), o.ID, o.Name, c.who.ID
	}
	if c.from.IsValid() {
		a.From = c.from.String()
	}
	return a
}

// userAgent is what the client says that it is, for the records: 256
// printable characters at most.
func userAgent(r *http.Request) string {
	n := 0
	return strings.Map(func(c rune) rune {
		if n++; n > 256 || !unicode.IsPrint(c) || c == unicode.ReplacementChar {
			return -1
		}
		return c
	}, clipBytes(r.UserAgent(), 1024))
}

// clipBytes cuts a text that is longer than n bytes.
func clipBytes(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// CreateEnrollmentToken creates a token with which one agent can enroll.
func (c *Caller) CreateEnrollmentToken(r EnrollmentRequest) (*EnrollmentToken, error) {
	var ttl time.Duration
	if r.TTL != "" {
		var err error
		if ttl, err = conf.ParseDuration(r.TTL); err != nil {
			return nil, invalid("ttl: " + err.Error())
		}
		if ttl < state.MinTokenTTL || ttl > state.MaxTokenTTL {
			return nil, invalid(state.ErrTokenTTL.Error())
		}
	}
	if r.Node != "" && !state.ValidNodeID(r.Node) {
		return nil, errcode.New(errcode.APIRequestInvalid, errcode.Say("node.error.name"))
	}
	if r.Address != "" {
		if host, port, err := net.SplitHostPort(r.Address); err != nil || host == "" || port == "" {
			return nil, errcode.New(errcode.APIRequestInvalid, errcode.Say("node.error.address"))
		}
	}
	t, err := c.s.o.Admin.CreateToken(c.actor(), r.Node, ttl, r.Address)
	if err != nil {
		return nil, err
	}
	return &EnrollmentToken{t.Token, t.TokenID, text(t.Node), t.Address, t.ExpiresAt.UTC()}, nil
}

// RevokeNode revokes a node and ends its session.
func (c *Caller) RevokeNode(id string) (*RevokedNode, error) {
	r, err := c.s.o.Admin.RevokeNode(c.actor(), id)
	if errcode.Is(err, errcode.CollectorNodeUnknown) {
		return nil, errors.Join(errcode.New(errcode.APINotFound), err)
	}
	if err != nil {
		return nil, err
	}
	return &RevokedNode{r.Node, r.RevokedAt.UTC(), append([]string{}, c.InUse().Document().RulesUsing(definitions.ByNode, id)...)}, nil
}

func (c *Caller) savedSearch(x saved.Search, err error) (*SavedSearch, error) {
	if errors.Is(err, saved.ErrNotOwner) {
		return nil, statusError{err, http.StatusForbidden}
	}
	if err != nil {
		return nil, err
	}
	return new(c.toSavedSearch(&x)), nil
}

// SavedSearches returns those of the caller, and those that others share.
func (c *Caller) SavedSearches() *SavedSearches {
	out := SavedSearches{SavedSearches: []SavedSearch{}}
	for _, x := range c.s.o.Saved.List(c.who) {
		out.SavedSearches = append(out.SavedSearches, c.toSavedSearch(&x))
	}
	return &out
}

// SavedSearch returns a saved search.
func (c *Caller) SavedSearch(id string) (*SavedSearch, error) {
	return c.savedSearch(c.s.o.Saved.Get(c.who, id))
}

// SavedNames returns the same searches as they are stored, without looking
// whether each one can be run: every page lists them.
func (c *Caller) SavedNames() []saved.Search { return c.s.o.Saved.List(c.who) }

// MaySavedSearch tells whether the caller can change and delete a saved
// search.
func (c *Caller) MaySavedSearch(id string) (change, remove bool) {
	x, err := c.s.o.Saved.Get(c.who, id)
	if err != nil {
		return false, false
	}
	return c.s.o.Saved.May(c.who, &x)
}

// CreateSavedSearch saves a search.
func (c *Caller) CreateSavedSearch(r SavedSearchRequest) (*SavedSearch, error) {
	return c.savedSearch(c.s.o.Saved.Create(c.who, r.values()))
}

// ChangeSavedSearch replaces a saved search, if it still is the version that
// was read.
func (c *Caller) ChangeSavedSearch(id string, r SavedSearchChange) (*SavedSearch, error) {
	return c.savedSearch(c.s.o.Saved.Change(c.who, id, r.Version, r.values()))
}

// DeleteSavedSearch deletes a saved search and returns what it was.
func (c *Caller) DeleteSavedSearch(id string) (*SavedSearch, error) {
	return c.savedSearch(c.s.o.Saved.Delete(c.who, id))
}

func (c *Caller) jobs() (*deep.Manager, error) {
	if c.s.o.Deep == nil {
		return nil, errcode.New(errcode.APIStorageNotAvailable)
	}
	return c.s.o.Deep, nil
}

// DeepSearchLimits returns what a deep search can ask for.
func (c *Caller) DeepSearchLimits() (deep.Limits, error) {
	m, err := c.jobs()
	if err != nil {
		return deep.Limits{}, err
	}
	return m.Limits(), nil
}

// CreateDeepSearch starts a deep search.
func (c *Caller) CreateDeepSearch(in DeepSearchRequest) (*DeepSearch, error) {
	m, err := c.jobs()
	if err != nil {
		return nil, err
	}
	rec := accesslog.Record{Action: accesslog.DeepSearchCreate, Object: &accesslog.Object{Query: &in.Query, Text: in.Text, Header: in.Header}}
	recorded := false
	j, err := m.Create(c.who, deep.Request{
		Query: in.Query, Range: query.RangeText{From: in.From, To: in.To, Last: in.Last, Zone: in.TZ}, Text: in.Text, Regex: in.Regex,
		CaseSensitive: in.CaseSensitive, Header: in.Header, Method: in.Method, Code: in.Code,
	}, func(j deep.Job) error {
		recorded = true
		rec.Object.Job, rec.Object.From, rec.Object.To = j.ID, &j.From, &j.To
		return c.record(rec)
	})
	if err != nil && !recorded {
		return nil, c.recordOutcome(rec, err)
	}
	if err != nil {
		return nil, err
	}
	// An identity that ended before there was a job did not cancel it.
	now, valid := c.s.o.Current(c.who.Ref())
	if !valid {
		m.EndOf(c.who.Ref(), access.TokenRevoked)
		return nil, errcode.New(errcode.APIUnauthenticated)
	}
	if missing := access.Missing(now.Permissions, access.DeepSearch); len(missing) > 0 {
		m.EndOf(c.who.Ref(), access.TokenChanged)
		return nil, errcode.New(errcode.APIPermissionMissing, string(missing[0]))
	}
	return new(deepSearch(&j)), nil
}

// DeepSearches returns those that the caller may see.
func (c *Caller) DeepSearches() (*DeepSearches, error) {
	m, err := c.jobs()
	if err != nil {
		return nil, err
	}
	out := DeepSearches{DeepSearches: []DeepSearch{}}
	for _, j := range m.List(c.who) {
		out.DeepSearches = append(out.DeepSearches, deepSearch(&j))
	}
	return &out, nil
}

// DeepSearch returns a deep search and its progress.
func (c *Caller) DeepSearch(id string) (*DeepSearch, error) {
	m, err := c.jobs()
	if err != nil {
		return nil, err
	}
	j, err := m.Get(c.who, id)
	if err != nil {
		return nil, err
	}
	return new(deepSearch(&j)), nil
}

// DeepSearchMatches returns a page of the matches of a deep search.
func (c *Caller) DeepSearchMatches(id, cursor string, limit int) (*DeepSearchMatches, error) {
	m, err := c.jobs()
	if err != nil {
		return nil, err
	}
	p, err := m.Matches(c.ctx, c.who, id, cursor, limit)
	if cursor == "" { // the other pages need the cursor of this one
		err = c.recordOutcome(accesslog.Record{Action: accesslog.DeepSearchMatches, Object: &accesslog.Object{Job: clip(id)}}, err)
	}
	if err != nil {
		return nil, err
	}
	out := DeepSearchMatches{State: string(p.Job.State), Matches: make([]DeepSearchMatch, len(p.Matches)), Next: text(p.Next)}
	for i := range p.Matches {
		x := &p.Matches[i]
		out.Matches[i] = DeepSearchMatch{
			CallUUID: x.CallUUID.String(), FirstAt: x.FirstAt, Seq: x.Hop, Late: x.Late, Node: x.Node, Message: x.Message,
			CapturedAt: x.CapturedAt, Offset: x.Offset, Context: x.Context, ContextEncoding: x.Encoding, KeysHidden: x.KeysHidden,
		}
	}
	return &out, nil
}

// CancelDeepSearch ends a deep search.
func (c *Caller) CancelDeepSearch(id string) (*DeepSearch, error) {
	m, err := c.jobs()
	if err != nil {
		return nil, err
	}
	j, err := m.Cancel(c.who, id)
	if err := c.recordOutcome(accesslog.Record{Action: accesslog.DeepSearchCancel, Object: &accesslog.Object{Job: clip(id)}}, err); err != nil {
		return nil, err
	}
	return new(deepSearch(&j)), nil
}

// CollectorStatus returns the state of the collector.
func (c *Caller) CollectorStatus() statusview.Status { return c.s.o.Collector.StatusView() }

// Notices returns what every page says about the state of the collector.
func (c *Caller) Notices() statusview.Notices { return c.s.o.Collector.Notices() }

// Setup returns what connecting a node needs to know.
func (c *Caller) Setup() statusview.Setup { return c.s.o.Collector.SetupView() }

// CollectorStorage returns the state of the storage.
func (c *Caller) CollectorStorage() *statusview.StorageStatus { return c.s.o.Collector.StorageView() }

// CollectorEvents returns the latest events, the newest first.
func (c *Caller) CollectorEvents(n int) *Events {
	out := Events{Events: c.s.o.Collector.RecentEvents(n)}
	if out.Events == nil {
		out.Events = []observe.Event{}
	}
	return &out
}
