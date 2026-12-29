// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search/saved"
)

// SavedSearchRequest is the body of POST /saved-searches. It needs last, or both
// from and to.
type SavedSearchRequest struct {
	Name   string   `json:"name"`             // 1 to 100 characters; another search of the same owner cannot have it
	Query  string   `json:"query"`            // in the search language, for stored calls; empty for every call
	Last   string   `json:"last,omitempty"`   // a duration before the moment in which it is run, such as 24h
	From   string   `json:"from,omitempty"`   // start of a fixed range: a time with its offset, or a local time with tz
	To     string   `json:"to,omitempty"`     // end of a fixed range, which is not included
	TZ     string   `json:"tz,omitempty"`     // IANA name of the time zone of times without an offset; UTC by default
	Shared bool     `json:"shared,omitempty"` // everybody that can view calls sees it and can run it; false by default
	Roles  []string `json:"roles,omitempty"`  // IDs of up to 16 roles whose people see it and can run it: one's own, or any with `users.manage`
}

// SavedSearchChange is the body of PUT /saved-searches/{id}. It replaces
// every value: what is left out is not kept.
type SavedSearchChange struct {
	SavedSearchRequest
	Version int `json:"version"` // the one that was read; it is refused when somebody changed the search since
}

// SavedSearch is a search with a name.
type SavedSearch struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Query     string            `json:"query"` // as it was written
	Range     SavedSearchRange  `json:"range"`
	Owner     SavedSearchOwner  `json:"owner"`
	Shared    bool              `json:"shared"` // with everybody that can view calls
	Roles     []string          `json:"roles"`  // with the people of these roles; whoever is not the owner only reads those that they could share with
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	Version   int               `json:"version"` // grows with every change
	Error     *SavedSearchError `json:"error"`   // why it cannot be run now; null when it can
}

// SavedSearchRange is relative (last) or fixed (from and to).
type SavedSearchRange struct {
	Last *string    `json:"last"` // before the moment in which it is run
	From *time.Time `json:"from"`
	To   *time.Time `json:"to"` // not included
}

// SavedSearchOwner is who saved it.
type SavedSearchOwner struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SavedSearchError says why this version, or its limits, do not accept the
// query or the range.
type SavedSearchError struct {
	Code    string        `json:"code"`    // AZ code; the error reference explains it
	Message string        `json:"message"` // in English
	Details *ErrorDetails `json:"details"` // where in the query; null for the range
}

// SavedSearches is the answer of GET /saved-searches.
type SavedSearches struct {
	SavedSearches []SavedSearch `json:"saved_searches"` // by name
}

func savedEndpoints() []endpoint {
	rule := access.Rule{Permission: access.ViewCalls}
	return []endpoint{
		{
			method: http.MethodGet, path: "/saved-searches", rule: rule, answer: SavedSearches{},
			doc: "The saved searches of the caller, and those that others share with them.",
			serve: func(c *call) error {
				return c.answer(http.StatusOK, c.SavedSearches())
			},
		},
		{
			method: http.MethodPost, path: "/saved-searches", rule: rule, body: SavedSearchRequest{}, answer: SavedSearch{}, status: http.StatusCreated,
			doc: "Saves a search. GET /calls runs it with the parameter saved.",
			serve: func(c *call) error {
				var in SavedSearchRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusCreated)(c.CreateSavedSearch(in))
			},
		},
		{
			method: http.MethodGet, path: "/saved-searches/{id}", rule: rule, answer: SavedSearch{}, doc: "A saved search.",
			serve: func(c *call) error {
				return reply(c, http.StatusOK)(c.SavedSearch(c.vars["id"]))
			},
		},
		{
			method: http.MethodPut, path: "/saved-searches/{id}", rule: rule, body: SavedSearchChange{}, answer: SavedSearch{},
			doc: "Replaces a saved search. Only its owner can.",
			serve: func(c *call) error {
				var in SavedSearchChange
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.ChangeSavedSearch(c.vars["id"], in))
			},
		},
		{
			method: http.MethodDelete, path: "/saved-searches/{id}", rule: rule, answer: SavedSearch{},
			doc: "Deletes a saved search and answers with what it was. Only its owner can; with settings.manage and without a limit to nodes, also a shared one whose owner is no longer valid.",
			serve: func(c *call) error {
				return reply(c, http.StatusOK)(c.DeleteSavedSearch(c.vars["id"]))
			},
		},
	}
}

func (n *SavedSearchRequest) values() saved.Values {
	return saved.Values{Name: n.Name, Query: n.Query, Range: query.RangeText{From: n.From, To: n.To, Last: n.Last, Zone: n.TZ}, Shared: n.Shared, Roles: n.Roles}
}

func (c *Caller) toSavedSearch(x *saved.Search) SavedSearch {
	s := c.s.o.Saved
	out := SavedSearch{
		ID: x.ID, Name: x.Name, Query: x.Query, Range: SavedSearchRange{Last: text(x.Range.Last), From: x.Range.From, To: x.Range.To},
		Owner: SavedSearchOwner{string(x.Owner.Kind), x.Owner.ID, x.Owner.Name}, Shared: x.Shared, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, Version: x.Version,
	}
	mine := x.Owner.Kind == c.who.Kind && x.Owner.ID == c.who.ID
	out.Roles = []string{}
	for _, id := range x.Roles {
		if mine || c.who.Can(access.ManageUsers) || slices.Contains(c.who.Roles, id) {
			out.Roles = append(out.Roles, id)
		}
	}
	if err := s.Check(x); err != nil {
		_, b, _ := describe(err, "")
		out.Error = &SavedSearchError{Code: b.Error.Code, Message: b.Error.Message, Details: b.Error.Details}
	}
	return out
}

// savedRequest reads the parameter saved, which stands for a query and its
// range.
func (c *call) savedRequest() (*string, error) {
	if !c.params.Has("saved") {
		return nil, nil
	}
	for _, p := range []string{"q", "from", "to", "last", "tz"} {
		if c.params.Has(p) {
			return nil, invalid("saved is not accepted together with " + p)
		}
	}
	return new(c.params.Get("saved")), nil
}
