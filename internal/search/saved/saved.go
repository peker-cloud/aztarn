// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package saved

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Bounds (data-model.md Saved search).
const (
	MaxTotal = 2000
	MaxName  = 100
)

// Owner is who saved a search.
type Owner struct {
	Kind access.Kind `json:"kind"`
	ID   string      `json:"id"`
	Name string      `json:"name"`
}

// Range is relative (Last) or fixed (From and To, in UTC).
type Range struct {
	Last string     `json:"last,omitempty"`
	From *time.Time `json:"from,omitempty"`
	To   *time.Time `json:"to,omitempty"`
}

// Text returns the range as a search takes it.
func (r Range) Text() query.RangeText {
	if r.From == nil || r.To == nil {
		return query.RangeText{Last: r.Last}
	}
	return query.RangeText{From: r.From.Format(time.RFC3339Nano), To: r.To.Format(time.RFC3339Nano)}
}

func (r Range) equal(o Range) bool { return r.Text() == o.Text() }

// Search is a saved search (data-model.md).
type Search struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Query     string    `json:"query"`
	Range     Range     `json:"range"`
	Owner     Owner     `json:"owner"`
	Shared    bool      `json:"shared"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int       `json:"version"`
}

// Values are what the owner chooses.
type Values struct {
	Name   string
	Query  string
	Range  query.RangeText
	Shared bool
}

// Options configure a Store.
type Options struct {
	State       state.State
	MaxPerOwner func() int
	MaxRange    func() time.Duration
	// Token tells whether the token of an owner can still be used.
	Token func(id string) (*access.Identity, bool)
	// Gone tells whether the token of an owner is revoked or not listed. One
	// that expired can be renewed, and finds its searches again.
	Gone  func(id string) bool
	Clock clock.Clock
}

// Store holds the saved searches. Every change is written before it takes
// effect.
type Store struct {
	o   Options
	mu  sync.Mutex
	all []Search // never changed in place
}

// Open reads the saved searches, and deletes the private ones of tokens that
// are gone since the collector stopped.
func Open(o Options) (*Store, error) {
	s := &Store{o: o}
	b, err := o.State.ReadSecret(state.FileSavedSearches)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &s.all)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", state.FileSavedSearches, err)
	}
	kept := slices.DeleteFunc(slices.Clone(s.all), func(x Search) bool { return !x.Shared && x.Owner.Kind == access.KindToken && o.Gone(x.Owner.ID) })
	if len(kept) < len(s.all) {
		if err := s.save(kept); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) save(all []Search) error {
	b, err := json.MarshalIndent(all, "", "  ")
	if err == nil {
		err = s.o.State.WriteSecret(state.FileSavedSearches, append(b, '\n'))
	}
	if err == nil {
		s.all = all
	}
	return err
}

func (s *Store) ended(o Owner) bool {
	if o.Kind != access.KindToken {
		return false
	}
	_, valid := s.o.Token(o.ID)
	return !valid
}

func owns(who *access.Identity, x *Search) bool {
	return x.Owner.Kind == who.Kind && x.Owner.ID == who.ID
}

// List returns what who can run, by name.
func (s *Store) List(who *access.Identity) []Search {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Search{}
	for i := range s.all {
		if x := &s.all[i]; x.Shared || owns(who, x) {
			out = append(out, *x)
		}
	}
	slices.SortFunc(out, func(a, b Search) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return out
}

// Get returns one that who can run. Any other is AZ-1323, whether or not it
// exists.
func (s *Store) Get(who *access.Identity, id string) (Search, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.find(who, id)
	if err != nil {
		return Search{}, err
	}
	return s.all[i], nil
}

func (s *Store) find(who *access.Identity, id string) (int, error) {
	i := slices.IndexFunc(s.all, func(x Search) bool { return x.ID == id })
	if i < 0 || !s.all[i].Shared && !owns(who, &s.all[i]) {
		return 0, errcode.New(errcode.APINotFound)
	}
	return i, nil
}

// Check returns why a search could not be run now: a *query.Error, or nil.
func (s *Store) Check(x *Search) error { return s.check(x.Query, x.Range.Text(), s.o.Clock.Now()) }

func (s *Store) check(text string, r query.RangeText, now time.Time) error {
	q, err := query.Parse(text, query.Calls)
	if err != nil {
		return err
	}
	rng, err := r.Parse(now, 0)
	if err != nil {
		return err
	}
	return rng.Check(q, s.o.MaxRange())
}

func invalid(key string, args ...any) error {
	return errcode.New(errcode.APIRequestInvalid, errcode.Say(key, args...))
}

// fixed turns the range that was asked for into the one that is kept.
func fixed(r query.RangeText, now time.Time) (Range, error) {
	if r.Last == "" && (r.From == "" || r.To == "") {
		return Range{}, invalid(i18n.Key("saved_search.error.range"))
	}
	rng, err := r.Parse(now, 0)
	if err != nil {
		return Range{}, err
	}
	if r.Last != "" {
		return Range{Last: r.Last}, nil
	}
	return Range{From: &rng.From, To: &rng.To}, nil
}

// apply sets the values of x, the search at position i or a new one at -1.
func (s *Store) apply(x *Search, v *Values, i int) error {
	if n := utf8.RuneCountInString(v.Name); n < 1 || n > MaxName || strings.TrimSpace(v.Name) != v.Name ||
		strings.ContainsFunc(v.Name, func(r rune) bool { return !unicode.IsPrint(r) || r == utf8.RuneError }) {
		return invalid(i18n.Key("saved_search.error.name"), MaxName)
	}
	for j := range s.all {
		if o := &s.all[j]; j != i && o.Owner.Kind == x.Owner.Kind && o.Owner.ID == x.Owner.ID && o.Name == v.Name {
			return invalid(i18n.Key("saved_search.error.same_name"))
		}
	}
	now := s.o.Clock.Now()
	r, err := fixed(v.Range, now)
	if err != nil {
		return err
	}
	// One that this version cannot read can still be renamed and shared.
	if i < 0 || v.Query != x.Query || !r.equal(x.Range) {
		if err := s.check(v.Query, r.Text(), now); err != nil {
			return err
		}
	}
	x.Name, x.Query, x.Range, x.Shared = v.Name, v.Query, r, v.Shared
	x.UpdatedAt = now.UTC().Truncate(time.Second)
	x.Version++
	return nil
}

// Create saves a search of who.
func (s *Store) Create(who *access.Identity, v Values) (Search, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := Search{ID: assembly.NewUUID().String(), Owner: Owner{who.Kind, who.ID, who.Name}}
	// EndToken waits for the lock, so what a valid token saves here is
	// deleted when it ends.
	if s.ended(x.Owner) {
		return Search{}, errcode.New(errcode.APIUnauthenticated)
	}
	if err := s.apply(&x, &v, -1); err != nil {
		return Search{}, err
	}
	x.CreatedAt = x.UpdatedAt
	mine := 0
	for i := range s.all {
		if owns(who, &s.all[i]) {
			mine++
		}
	}
	if mine >= s.o.MaxPerOwner() || len(s.all) >= MaxTotal {
		return Search{}, errcode.New(errcode.SavedSearchLimit)
	}
	if err := s.save(append(slices.Clone(s.all), x)); err != nil {
		return Search{}, err
	}
	return x, nil
}

// ErrNotOwner refuses a change of the search of somebody else.
var ErrNotOwner = invalid(i18n.Key("saved_search.error.owner"))

// Change replaces the values of a search. version is the one that was read:
// after another change it is AZ-1333.
func (s *Store) Change(who *access.Identity, id string, version int, v Values) (Search, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.find(who, id)
	if err != nil {
		return Search{}, err
	}
	x := s.all[i]
	if !owns(who, &x) {
		return Search{}, ErrNotOwner
	}
	if s.ended(x.Owner) {
		return Search{}, errcode.New(errcode.APIUnauthenticated)
	}
	if x.Version != version {
		return Search{}, errcode.New(errcode.SavedSearchChanged)
	}
	if err := s.apply(&x, &v, i); err != nil {
		return Search{}, err
	}
	next := slices.Clone(s.all)
	next[i] = x
	if err := s.save(next); err != nil {
		return Search{}, err
	}
	return x, nil
}

// removes tells whether who can delete a search that they see.
func (s *Store) removes(who *access.Identity, x *Search) bool {
	return owns(who, x) || s.ended(x.Owner) && who.Can(access.ManageSettings) && who.Scope.All()
}

// May tells what who can do with a search that they see, so that a page
// offers nothing else.
func (s *Store) May(who *access.Identity, x *Search) (change, remove bool) {
	return owns(who, x), s.removes(who, x)
}

// Delete deletes a search of who, or a shared one whose owner ended when who
// administers the installation.
func (s *Store) Delete(who *access.Identity, id string) (Search, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.find(who, id)
	if err != nil {
		return Search{}, err
	}
	x := s.all[i]
	if !s.removes(who, &x) {
		return Search{}, ErrNotOwner
	}
	return x, s.save(slices.Delete(slices.Clone(s.all), i, i+1))
}

// EndToken deletes the private searches of a token that was revoked or is no
// longer listed, and returns how many there were (access.Tokens OnEnd). When
// the file cannot be written, the next start deletes them.
func (s *Store) EndToken(id string, why access.TokenState) int {
	if why != access.TokenRevoked && why != access.TokenForgotten {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := slices.DeleteFunc(slices.Clone(s.all), func(x Search) bool {
		return !x.Shared && x.Owner.Kind == access.KindToken && x.Owner.ID == id
	})
	n := len(s.all) - len(kept)
	if n > 0 && s.save(kept) != nil {
		s.all = kept
	}
	return n
}
