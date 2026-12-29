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
	MaxRoles = 16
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
	Shared    bool      `json:"shared"`          // with everybody that can view calls
	Roles     []string  `json:"roles,omitempty"` // IDs of those whose people see it
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int       `json:"version"`
	// Reach are the limits of who wrote it, when they had some: it is only
	// for who sees all that they allow, also after it passes to another
	// owner (008 FR-023).
	Reach []Limits `json:"reach,omitempty"`
}

// Limits are written as those of a person.
type Limits struct {
	Tenants []string `json:"tenants,omitempty"`
	Trunks  []string `json:"trunks,omitempty"`
	Nodes   []string `json:"nodes,omitempty"`
}

// Values are what the owner chooses.
type Values struct {
	Name   string
	Query  string
	Range  query.RangeText
	Shared bool
	Roles  []string
}

// Options configure a Store.
type Options struct {
	State       state.State
	MaxPerOwner func() int
	MaxRange    func() time.Duration
	// Current returns who an owner is now: false once it is not valid.
	Current func(access.Ref) (*access.Identity, bool)
	// Gone tells whether an owner does not come back: a token that is
	// revoked or not listed, or an account that was deleted. A token that
	// expired can be renewed, and finds its searches again.
	Gone func(access.Ref) bool
	// Role tells whether somebody can share with a role: one that they do
	// not have is as one that does not exist, since its name can say who
	// else is served here.
	Role  func(who *access.Identity, id string) bool
	Clock clock.Clock
}

// Store holds the saved searches. Every change is written before it takes
// effect.
type Store struct {
	o   Options
	mu  sync.Mutex
	all []Search // never changed in place
}

// Open reads the saved searches, and deletes the private ones of owners that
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
	kept := slices.DeleteFunc(slices.Clone(s.all), func(x Search) bool { return x.private() && o.Gone(x.Owner.ref()) })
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

func (o Owner) ref() access.Ref { return access.Ref{Kind: o.Kind, ID: o.ID} }

func (s *Store) ended(o Owner) bool {
	_, valid := s.o.Current(o.ref())
	return !valid
}

// owns tells whether a search is of who, or of the person to whom that token
// belongs: what a token keeps is of its owner (008 FR-011).
func owns(who *access.Identity, x *Search) bool {
	holder, _ := who.Holder()
	return x.Owner.ref() == holder
}

func ownerOf(who *access.Identity) Owner {
	holder, name := who.Holder()
	return Owner{holder.Kind, holder.ID, name}
}

func (x *Search) private() bool { return !x.Shared && len(x.Roles) == 0 }

// sees tells whether who can run a search. What it asks for can name what only
// its owner may know, so the limits of who has to contain theirs.
func (s *Store) sees(who *access.Identity, x *Search) bool {
	if owns(who, x) {
		// A token can be limited to less than its owner.
		return who.Owner == nil || who.Scope.All() || !x.tells(&who.Scope)
	}
	if !x.Shared && !slices.ContainsFunc(x.Roles, func(id string) bool { return slices.Contains(who.Roles, id) }) || !who.Scope.All() && !who.Scope.Contains(x.reach()) {
		return false
	}
	if who.Scope.All() {
		return true
	}
	if x.tells(&who.Scope) {
		return false
	}
	owner, valid := s.o.Current(x.Owner.ref())
	return !valid || owner == nil || owner.Scope.All() || who.Scope.Contains(owner.Scope)
}

// tells whether the query has a name that who has limits may not know, also
// when an administrator shared it with everybody (008 FR-020).
func (x *Search) tells(s *access.Scope) (yes bool) {
	q, err := query.Parse(x.Query, query.Calls)
	if err != nil {
		return true // nobody can run it, and it can have one
	}
	q.Conditions(func(c *query.Condition) {
		if c.Op == query.OpNone {
			return
		}
		switch c.Field.Name {
		case "trunk", "trunk.in", "trunk.out":
			yes = yes || !s.SeesTrunk(c.Text)
		case "tenant":
			yes = yes || !s.SeesTenant(c.Text)
		case "node":
			yes = yes || !s.SeesNode(c.Text)
		}
	})
	return yes
}

// reach returns the limits of who wrote a search. Without any it asks for
// nothing of who sees it.
func (x *Search) reach() access.Scope {
	if len(x.Reach) == 0 {
		return access.Scope{}
	}
	out := access.Everything()
	for _, l := range x.Reach {
		one, err := access.Limit(l.Tenants, l.Trunks, l.Nodes)
		if err != nil {
			return access.Everything() // which only who sees everything contains
		}
		out = out.And(one)
	}
	return out
}

// List returns what who can run, by name.
func (s *Store) List(who *access.Identity) []Search {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Search{}
	for i := range s.all {
		if x := &s.all[i]; s.sees(who, x) {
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
	if i < 0 || !s.sees(who, &s.all[i]) {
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

// apply sets the values that who chose for x, the search at position i or a
// new one at -1.
func (s *Store) apply(who *access.Identity, x *Search, v *Values, i int) error {
	if n := utf8.RuneCountInString(v.Name); n < 1 || n > MaxName || strings.TrimSpace(v.Name) != v.Name ||
		strings.ContainsFunc(v.Name, func(r rune) bool { return !unicode.IsPrint(r) || r == utf8.RuneError }) {
		return invalid(i18n.Key("saved_search.error.name"), MaxName)
	}
	for j := range s.all {
		if o := &s.all[j]; j != i && o.Owner.Kind == x.Owner.Kind && o.Owner.ID == x.Owner.ID && o.Name == v.Name {
			return invalid(i18n.Key("saved_search.error.same_name"))
		}
	}
	roles := slices.Clone(v.Roles)
	slices.Sort(roles)
	roles = slices.Compact(roles)
	if len(roles) > MaxRoles {
		return invalid(i18n.Key("saved_search.error.roles"), MaxRoles)
	}
	for _, id := range roles {
		if !slices.Contains(x.Roles, id) && !s.o.Role(who, id) {
			return invalid(i18n.Key("saved_search.error.role"))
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
	switch limits := who.Scope.Limits(); {
	case len(limits) > 0:
		x.Reach = make([]Limits, len(limits))
		for i, l := range limits {
			x.Reach[i] = Limits(l)
		}
	case v.Query != x.Query:
		x.Reach = nil // nothing is left of who had limits
	}
	x.Name, x.Query, x.Range, x.Shared, x.Roles = v.Name, v.Query, r, v.Shared, roles
	x.UpdatedAt = now.UTC().Truncate(time.Second)
	x.Version++
	return nil
}

// Create saves a search of who.
func (s *Store) Create(who *access.Identity, v Values) (Search, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := Search{ID: assembly.NewUUID().String(), Owner: ownerOf(who)}
	// EndOf waits for the lock, so what a valid identity saves here is
	// deleted when it ends.
	if s.ended(x.Owner) {
		return Search{}, errcode.New(errcode.APIUnauthenticated)
	}
	if err := s.apply(who, &x, &v, -1); err != nil {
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
	if err := s.apply(who, &x, &v, i); err != nil {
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

// EndOf deletes the private searches of an identity that does not come back,
// and returns how many there were. When the file cannot be written, the next
// start deletes them.
func (s *Store) EndOf(who access.Ref, why access.TokenState) int {
	if !why.Forever() {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := slices.DeleteFunc(slices.Clone(s.all), func(x Search) bool {
		return x.private() && x.Owner.ref() == who
	})
	n := len(s.all) - len(kept)
	if n > 0 && s.save(kept) != nil {
		s.all = kept
	}
	return n
}

// Pass gives the searches that somebody still has to another person, and
// returns how many: the shared ones of an account that was deleted (008
// FR-026), and all of a token that gets an owner (FR-024). A name that the new
// owner has already gets a number.
func (s *Store) Pass(from access.Ref, to *access.Identity) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner := ownerOf(to)
	taken := map[string]bool{}
	for i := range s.all {
		if owns(to, &s.all[i]) {
			taken[s.all[i].Name] = true
		}
	}
	next, n := slices.Clone(s.all), 0
	for i := range next {
		x := &next[i]
		if x.Owner.ref() != from {
			continue
		}
		x.Owner, x.Name = owner, free(x.Name, taken)
		x.Version++
		taken[x.Name] = true
		n++
	}
	if n > 0 && s.save(next) != nil {
		s.all = next // the next change writes it
	}
	return n
}

// free returns a name that is not taken, as near as possible to one.
func free(name string, taken map[string]bool) string {
	out := name
	for i := 2; taken[out]; i++ {
		end := fmt.Sprintf(" (%d)", i)
		cut := []rune(name)
		out = strings.TrimSpace(string(cut[:min(len(cut), MaxName-len(end))])) + end
	}
	return out
}

// WithoutRole takes a role that was deleted out of every search. One that was
// shared only with it stays, for its owner.
func (s *Store) WithoutRole(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, found := slices.Clone(s.all), false
	for i := range next {
		if x := &next[i]; slices.Contains(x.Roles, id) {
			x.Roles, found = slices.DeleteFunc(slices.Clone(x.Roles), func(r string) bool { return r == id }), true
			x.Version++
		}
	}
	if found && s.save(next) != nil {
		s.all = next
	}
}
