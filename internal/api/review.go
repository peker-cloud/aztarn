// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// The review of links (007 FR-006, FR-022).

// ReviewRequest is the body of PUT /calls/{uuid}/links/{other}/review.
type ReviewRequest struct {
	State string `json:"state"` // `confirmed` or `rejected`
	Note  string `json:"note"`  // at most 500 characters
}

// Links is the answer of GET /correlation/links.
type Links struct {
	Range Range        `json:"range"` // when the links were found
	Links []LinkedLegs `json:"links"`
	Next  *string      `json:"next"` // cursor of the next page; null after the last one
}

// LinkedLegs is a link with both of its legs.
type LinkedLegs struct {
	Link Link  `json:"link"`
	Legs []Leg `json:"legs"` // two: the first one started first
}

// LinksRequest is a page of the links that need or had a review.
type LinksRequest struct {
	Range           query.RangeText
	State, Method   string
	ConfidenceBelow int // 0: any
	Limit           int
	Cursor          string
}

// Pending are the links that nobody reviewed, and AllLinks those of every
// state.
const (
	Pending  = "pending"
	AllLinks = "all"
)

// LinkStates are those of a list of links.
var LinkStates = []string{Pending, string(correlation.Confirmed), string(correlation.Rejected), string(correlation.Withdrawn), AllLinks}

// ReviewLink gives a state to the link of two calls, which this person may
// see. With automatic it undoes what was said before.
func (c *Caller) ReviewLink(uuid, other, state, note string) (*Link, error) {
	next := correlation.State(state)
	if next != correlation.Confirmed && next != correlation.Rejected && next != correlation.Automatic {
		return nil, invalid("state is not confirmed or rejected")
	}
	note, err := noteOf(note)
	if err != nil {
		return nil, err
	}
	o, err := c.OpenCall(uuid, false)
	if err != nil {
		return nil, err
	}
	id, err := writeq.ParseUUID(other)
	if err != nil {
		return nil, errcode.New(errcode.NotLinked)
	}
	if c.s.o.Groups == nil || c.s.o.Groups.Storage == nil {
		return nil, errcode.New(errcode.APIStorageNotAvailable)
	}
	found, err := c.s.o.Groups.Between(c.ctx, search.RefOf(&o.found.Row), correlation.ID(id), c.scope)
	if err != nil {
		return nil, err
	}
	if found == nil || found.Link.State == correlation.Withdrawn {
		return nil, errcode.New(errcode.NotLinked)
	}
	if o.State != search.CallStored || found.Legs[0].Where != search.CallStored || found.Legs[1].Where != search.CallStored {
		return nil, errcode.New(errcode.LinkInProgress)
	}
	l, before := found.Link, found.Link.State
	if next == correlation.Automatic && before == next {
		return new(linkRow(&l)), nil
	}
	l.State, l.Review = next, nil
	if next != correlation.Automatic {
		l.Review = &correlation.Review{ByID: c.who.ID, ByName: c.who.Name, Note: note, At: c.s.o.Clock.Now().UTC()}
	}
	if err := c.s.o.Admin.RecordReview(c.actor(), &l.Link, before, nil); err != nil {
		return nil, err
	}
	if err := c.s.o.Collector.ReviewLink(c.ctx, l.Link); err != nil {
		if again := c.s.o.Admin.RecordReview(c.actor(), &l.Link, before, err); again != nil {
			c.s.o.Log.Error("a review that failed is recorded as done", "error", again)
		}
		return nil, err
	}
	return new(linkRow(&l)), nil
}

// linkRange is what a request asks the storage for.
func (c *Caller) linkRange(r *LinksRequest) (storage.LinkRange, error) {
	q := storage.LinkRange{Method: r.Method, ConfidenceBelow: r.ConfidenceBelow, Limit: cmp.Or(r.Limit, search.DefaultLimit)}
	switch state := cmp.Or(r.State, Pending); state {
	case Pending:
		q.State = string(correlation.Automatic)
	case AllLinks:
	case string(correlation.Confirmed), string(correlation.Rejected), string(correlation.Withdrawn):
		q.State = state
	default:
		return q, invalid("state is not one of " + strings.Join(LinkStates, ", "))
	}
	if r.Method != "" && !slices.Contains(correlation.Methods, correlation.Method(r.Method)) {
		return q, invalid("there is no method " + clip(r.Method))
	}
	rng := r.Range
	if r.Cursor != "" {
		x, after, err := openLinks(r.Cursor)
		if err != nil {
			return q, err
		}
		q.From, q.To, q.After = x.From.UTC(), x.To.UTC(), after
		return q, nil
	}
	without, most := c.SearchRanges()
	at, err := rng.Parse(c.s.o.Clock.Now(), without)
	if err == nil {
		err = at.Check(&query.Query{}, most)
	}
	q.From, q.To = at.From, at.To
	return q, err
}

// openLinks reads where a page of links begins.
//
//aztarn:parser
func openLinks(s string) (*groupCursor, *storage.LinkCursor, error) {
	x, err := openCursor(s)
	if err != nil {
		return nil, nil, err
	}
	at, id, _ := strings.Cut(x.After, " ")
	us, err := strconv.ParseInt(at, 10, 64)
	uuid, err2 := writeq.ParseUUID(id)
	if found := time.UnixMicro(us).UTC(); err == nil && err2 == nil && !found.Before(x.From) && found.Before(x.To) {
		return x, &storage.LinkCursor{FoundAt: found, ID: uuid}, nil
	}
	return nil, nil, errcode.New(errcode.SearchCursorInvalid)
}

// Links lists the links that need or had a review. The first page leaves an
// access record.
func (c *Caller) Links(r LinksRequest) (*Links, error) {
	if c.s.o.Groups == nil || c.s.o.Groups.Storage == nil {
		return nil, errcode.New(errcode.APIStorageNotAvailable)
	}
	q, err := c.linkRange(&r)
	var found []search.LinkedLegs
	var next *storage.LinkCursor
	if err == nil {
		found, next, err = c.s.o.Groups.Links(c.ctx, q, c.scope)
	}
	if r.Cursor == "" {
		rec := accesslog.Record{Action: accesslog.Search, Object: &accesslog.Object{State: clip(cmp.Or(r.State, Pending)), Method: clip(cmp.Or(r.Method, "any"))}}
		if err == nil {
			rec.Object.From, rec.Object.To, rec.Calls = &q.From, &q.To, new(2*len(found))
		}
		err = c.recordOutcome(rec, err)
	}
	if err != nil {
		return nil, err
	}
	out := &Links{Range: Range{q.From, q.To, r.Cursor == "" && r.Range == query.RangeText{Zone: r.Range.Zone}}, Links: make([]LinkedLegs, len(found))}
	for i := range found {
		x := &found[i]
		out.Links[i] = LinkedLegs{Link: linkRow(&x.Link), Legs: []Leg{legRow(&x.Legs[0], ""), legRow(&x.Legs[1], "")}}
	}
	if next != nil {
		out.Next = new(groupCursor{q.From, q.To, strconv.FormatInt(next.FoundAt.UnixMicro(), 10) + " " + next.ID.String()}.text())
	}
	return out, nil
}
