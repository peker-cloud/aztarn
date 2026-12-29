// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Format of accounts.json. A file of a newer one is not read.
const Format = 1

// useEvery is how often the times of the last sign-ins are written.
const useEvery = 5 * time.Minute

// Gone is an account that was deleted, for the merge of a restored backup.
type Gone struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

// file is accounts.json.
type file struct {
	Format   int        `json:"format"`
	Users    []*User    `json:"users"`
	Roles    []*Role    `json:"roles,omitempty"`
	Mappings []*Mapping `json:"mappings,omitempty"`
	// TokenSignIn is what a token opens in the web interface.
	TokenSignIn TokenSignIn `json:"token_sign_in"`
	Gone        []Gone      `json:"gone,omitempty"`
}

// book is the content of the file, ready to be asked. It is never changed in
// place: a change makes another one, so reading needs no lock.
type book struct {
	file
	byID      map[string]*User
	byKey     map[string]*User // of an active or disabled account, by kind, provider and name
	bySubject map[string]*User // of the providers
	mappings  map[string]*Mapping
	roles     map[string]*Role
	who       map[string]*access.Identity // of the active ones
	admins    int                         // see ready
}

// Options configure a Store.
type Options struct {
	State   state.State
	Config  func() config.SignIn
	Clock   clock.Clock
	Metrics *metrics.Registry
	// FirstAdmin records that tokens open only the monitoring screen from
	// now on, because the first administrator is ready. The change is not
	// made when it fails.
	FirstAdmin func(User) error
	// MaxUnchecked is how long the groups of an account of a provider can go
	// unconfirmed while its tokens are used (sso.token_max_unchecked).
	MaxUnchecked func() time.Duration
}

// Store keeps the accounts. Every change is recorded and written before it
// takes effect.
type Store struct {
	o     Options
	hash  *hasher
	waits *waits
	now   atomic.Pointer[book]
	fault error // why the file could not be read; nothing can change then

	mu    sync.Mutex // of a change, and of what follows
	onEnd []ending
	use   map[string]time.Time // last sign-ins
	used  bool                 // one is not written yet
	enrol map[string]enrolment // by session
}

type ending struct {
	kind string
	fn   func(id string, why access.TokenState) int
}

// Open reads the accounts. A file that cannot be read does not stop the
// collector: Unreadable says why, nobody signs in with an account, and the
// file is left as it is.
func Open(o Options) *Store {
	s := &Store{o: o, hash: newHasher(o.Clock), waits: newWaits(), use: map[string]time.Time{}, enrol: map[string]enrolment{}}
	b, err := o.State.ReadSecret(state.FileAccounts)
	f := &file{Format: Format, TokenSignIn: UntilFirstAdmin}
	if err == nil {
		f, err = parse(b)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	var k *book
	if err == nil {
		k, err = compile(f)
	}
	if err != nil {
		s.fault = fmt.Errorf("%s: %w", state.FileAccounts, err)
		k, _ = compile(&file{Format: Format, TokenSignIn: Monitoring})
	}
	s.now.Store(k)
	if b, err := o.State.ReadSecret(state.FileAccountUse); err == nil {
		_ = json.Unmarshal(b, &s.use) // it only informs
		maps.DeleteFunc(s.use, func(id string, _ time.Time) bool { return k.byID[id] == nil })
	}
	if s.use == nil {
		s.use = map[string]time.Time{}
	}
	s.count(k)
	return s
}

// Unreadable is why the file could not be read, or nil.
func (s *Store) Unreadable() error { return s.fault }

func parse(b []byte) (*file, error) {
	var head struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return nil, err
	}
	if head.Format != Format {
		return nil, fmt.Errorf("format %d, and this version reads %d", head.Format, Format)
	}
	f := &file{}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return f, d.Decode(f)
}

// compile checks a file as a whole.
func compile(f *file) (*book, error) {
	k := &book{file: *f, byID: map[string]*User{}, byKey: map[string]*User{}, bySubject: map[string]*User{}, mappings: map[string]*Mapping{}, roles: map[string]*Role{}, who: map[string]*access.Identity{}}
	if len(f.Users) > MaxUsers || len(f.Roles) > MaxRoles || len(f.Mappings) > MaxMappings {
		return nil, errors.New("more accounts, roles or mappings than there can be")
	}
	if !slices.Contains(TokenSignIns, f.TokenSignIn) {
		return nil, fmt.Errorf("unknown token_sign_in %q", f.TokenSignIn)
	}
	names := map[string]bool{}
	add := func(r *Role) error {
		if k.roles[r.ID] != nil || names[fold(r.Name)] {
			return fmt.Errorf("the role %q is repeated", r.Name)
		}
		k.roles[r.ID], names[fold(r.Name)] = r, true
		return nil
	}
	for i := range BuiltIn {
		_ = add(&BuiltIn[i])
	}
	for i, r := range f.Roles {
		if r == nil {
			return nil, fmt.Errorf("role %d is empty", i+1)
		}
		if err := r.check(); err != nil {
			return nil, fmt.Errorf("role %d: %w", i+1, err)
		}
		if err := add(r); err != nil {
			return nil, err
		}
	}
	for i, u := range f.Users {
		if u == nil {
			return nil, fmt.Errorf("account %d is empty", i+1)
		}
		if err := u.check(); err != nil {
			return nil, fmt.Errorf("account %d: %w", i+1, err)
		}
		if k.byID[u.ID] != nil || u.Kind == Local && k.byKey[u.key()] != nil {
			return nil, fmt.Errorf("account %d: the ID or the name is repeated", i+1)
		}
		k.byID[u.ID], k.byKey[u.key()] = u, u
		if u.Kind == Provider {
			key := subjectKey(u.Provider, u.Subject)
			if k.bySubject[key] != nil {
				return nil, fmt.Errorf("account %d: its identifier at the provider is repeated", i+1)
			}
			k.bySubject[key] = u
		}
	}
	seen := map[string]bool{}
	for i, m := range f.Mappings {
		if m == nil {
			return nil, fmt.Errorf("mapping %d is empty", i+1)
		}
		if err := m.check(); err != nil {
			return nil, fmt.Errorf("mapping %d: %w", i+1, err)
		}
		if id := m.Provider + "\x00" + m.Group; seen[m.ID] || seen[id] {
			return nil, fmt.Errorf("mapping %d is repeated", i+1)
		} else {
			seen[m.ID], seen[id] = true, true
			k.mappings[m.ID] = m
		}
	}
	for _, u := range f.Users {
		if u.State == Active && !u.Withdrawn() {
			k.who[u.ID] = k.identity(u)
			if k.ready(u) {
				k.admins++
			}
		}
	}
	return k, nil
}

// permissions of some roles together. A role that does not exist gives
// nothing.
func (k *book) permissions(roles []string) []access.Permission {
	var all []access.Permission
	for _, id := range roles {
		if r := k.roles[id]; r != nil {
			all = append(all, r.Permissions...)
		}
	}
	return access.Ordered(all)
}

func (k *book) identity(u *User) *access.Identity {
	who := &access.Identity{Kind: access.KindUser, ID: u.ID, Name: u.Name, Permissions: k.permissions(u.Roles), Roles: u.Roles, Generation: u.Generation}
	scope, err := access.Limit(u.Limits.Tenants, u.Limits.Trunks, u.Limits.Nodes)
	if err != nil {
		return who // which sees nothing
	}
	who.Scope = scope
	if !scope.All() { // it was refused when it was saved
		who.Permissions = slices.DeleteFunc(who.Permissions, access.OfInstallation)
	}
	return who
}

// Step is what a person still has to do before anything else.
type Step string

// Steps of a sign-in, in their order.
const (
	StepCode     Step = "code"
	StepPassword Step = "password"
	StepEnroll   Step = "enroll"
)

// pending returns what the account lacks: a password of its own, or the
// second factor that a role requires.
func (k *book) pending(u *User) Step {
	switch {
	case u.Kind == Provider:
		return ""
	case u.MustChange:
		return StepPassword
	case u.TOTP == nil && k.needsFactor(u):
		return StepEnroll
	}
	return ""
}

func (k *book) needsFactor(u *User) bool {
	return slices.ContainsFunc(u.Roles, func(id string) bool { r := k.roles[id]; return r != nil && r.SecondFactor })
}

// ready tells whether somebody is one of the administrators that FR-019
// counts: local, active, without limits, and with nothing left to set up.
func (k *book) ready(u *User) bool {
	return u.Kind == Local && u.State == Active && u.Limits.None() && k.pending(u) == "" && slices.Contains(k.permissions(u.Roles), access.ManageUsers)
}

func newID() string {
	var b [idBytes]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Record writes what is going to change, before it does. Without it nothing
// changes.
type Record func() error

// edit is a change in progress.
type edit struct {
	*file
	was     *book
	at      time.Time
	record  func() error
	recover bool // it may leave no administrator
	same    bool // nothing changed
}

// user returns a copy of an account that can be changed.
func (e *edit) user(id string) (*User, error) {
	i := slices.IndexFunc(e.Users, func(u *User) bool { return u.ID == id })
	if i < 0 {
		return nil, errcode.New(errcode.APINotFound)
	}
	u := e.Users[i].copy()
	u.Version++
	u.ChangedAt = e.at
	e.Users[i] = u
	return u, nil
}

// change makes a change: fn edits a copy, which is checked, recorded,
// written and then used. It returns what the change ended, by kind.
func (s *Store) change(fn func(*edit) error) (map[string]int, error) {
	s.mu.Lock()
	ended, err := func() (func() map[string]int, error) {
		defer s.mu.Unlock()
		if s.fault != nil {
			return nil, errcode.New(errcode.AccountsUnreadable, s.fault.Error())
		}
		was := s.now.Load()
		f := was.file
		f.Users, f.Roles, f.Mappings, f.Gone = slices.Clone(f.Users), slices.Clone(f.Roles), slices.Clone(f.Mappings), slices.Clone(f.Gone)
		e := &edit{file: &f, was: was, at: s.o.Clock.Now().UTC().Truncate(time.Second)}
		if err := fn(e); err != nil {
			return nil, err
		}
		if e.same {
			return func() map[string]int { return nil }, nil
		}
		f.Gone = slices.DeleteFunc(f.Gone, func(g Gone) bool { return e.at.Sub(g.At) >= goneFor })
		next, err := compile(&f)
		if err != nil {
			return nil, errcode.Wrap(errcode.CollectorAdminBadRequest, err, err.Error())
		}
		if next.admins == 0 && was.admins > 0 && !e.recover {
			return nil, errcode.New(errcode.LastAdministrator)
		}
		if e.record != nil {
			if err := e.record(); err != nil {
				return nil, err
			}
		}
		if next.admins > 0 && was.admins == 0 && f.TokenSignIn == UntilFirstAdmin {
			i := slices.IndexFunc(f.Users, next.ready)
			if s.o.FirstAdmin != nil {
				if err := s.o.FirstAdmin(*f.Users[i].copy()); err != nil {
					return nil, err
				}
			}
			f.TokenSignIn, next.TokenSignIn = Monitoring, Monitoring
		}
		b, err := json.MarshalIndent(&f, "", " ")
		if err == nil {
			err = s.o.State.WriteSecret(state.FileAccounts, append(b, '\n'))
		}
		if err != nil {
			return nil, err
		}
		s.now.Store(next)
		s.count(next)
		fns := slices.Clone(s.onEnd)
		return func() map[string]int { return settle(was, next, fns) }, nil
	}()
	if err != nil {
		return nil, err
	}
	return ended(), nil
}

// usedBy is the permission without which something cannot go on.
var usedBy = map[string]access.Permission{access.EndedStreams: access.ViewCalls, access.EndedDeepSearches: access.DeepSearch}

// settle ends what people cannot go on with after a change.
func settle(was, now *book, fns []ending) map[string]int {
	out := map[string]int{}
	end := func(id string, why access.TokenState, which func(kind string) bool) {
		for _, f := range fns {
			if which(f.kind) {
				out[f.kind] += f.fn(id, why)
			}
		}
	}
	all := func(string) bool { return true }
	for id, b := range was.byID {
		a := now.byID[id]
		if a == b && now.who[id] != nil && slices.Equal(now.who[id].Permissions, was.who[id].Permissions) && was.pending(b) == now.pending(b) {
			continue
		}
		switch {
		case a == nil:
			end(id, access.UserDeleted, all)
		case a.State == Disabled:
			if b.State == Active {
				end(id, access.UserDisabled, all)
			}
		case b.State == Disabled || b.Withdrawn():
		case a.Withdrawn():
			end(id, access.UserWithdrawn, all)
		default:
			x, y := was.who[id], now.who[id]
			if a.Generation != b.Generation || now.pending(a) != "" && was.pending(b) == "" {
				end(id, access.UserSecret, func(kind string) bool { return kind == access.EndedSessions })
			}
			if !a.Limits.equal(&b.Limits) {
				end(id, access.UserLimits, func(kind string) bool { return usedBy[kind] != "" })
				continue
			}
			end(id, access.TokenChanged, func(kind string) bool {
				p := usedBy[kind]
				return p != "" && slices.Contains(x.Permissions, p) && !slices.Contains(y.Permissions, p)
			})
		}
	}
	return out
}

// OnEnd registers what a person leaves running, as access.Tokens does: fn
// ends it and returns how many there were.
func (s *Store) OnEnd(kind string, fn func(id string, why access.TokenState) int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onEnd = append(s.onEnd, ending{kind, fn})
}

func (s *Store) count(k *book) {
	n := map[State]int{}
	for _, u := range k.Users {
		n[u.State]++
	}
	for _, x := range []State{Active, Disabled} {
		s.o.Metrics.Gauge("collector_users", string(x)).Set(float64(n[x]))
	}
}

// Identity returns who a person is now: false when the account does not
// exist, is disabled, or has something left to set up.
func (s *Store) Identity(id string) (*access.Identity, bool) {
	k := s.now.Load()
	who := k.who[id]
	if who == nil || k.pending(k.byID[id]) != "" {
		return nil, false
	}
	return who, true
}

// Owner returns what a person can do now through one of their tokens, or why
// nothing. Of somebody of a provider, the groups have to have been confirmed
// not too long ago: nobody signs in when a program uses a token (FR-017).
func (s *Store) Owner(id string) access.Owner {
	if s.fault != nil {
		return access.Owner{Stopped: access.OwnerUnreadable}
	}
	k := s.now.Load()
	u := k.byID[id]
	switch {
	case u == nil:
		return access.Owner{Stopped: access.OwnerDeleted}
	case u.State != Active:
		return access.Owner{Stopped: access.OwnerDisabled}
	case u.Withdrawn():
		return access.Owner{Stopped: access.OwnerWithdrawn}
	case k.pending(u) != "":
		return access.Owner{Stopped: access.OwnerSetup}
	}
	o := access.Owner{Who: k.who[id]}
	if u.Kind == Provider && s.o.MaxUnchecked != nil {
		until := u.GroupsCheckedAt.Add(s.o.MaxUnchecked())
		o.StopsAt = &until
		if !s.o.Clock.Now().Before(until) {
			o.Who, o.Stopped = nil, access.OwnerUnconfirmed
		}
	}
	return o
}

// Setup returns somebody who is still signing in: without any permission.
func (s *Store) Setup(id string) (*access.Identity, bool) {
	who := s.now.Load().who[id]
	if who == nil {
		return nil, false
	}
	return &access.Identity{Kind: who.Kind, ID: who.ID, Name: who.Name, Generation: who.Generation}, true
}

// Exists tells whether there is an account, active or not.
func (s *Store) Exists(id string) bool { return s.now.Load().byID[id] != nil }

// Users tells how many accounts there are.
func (s *Store) Count() int { return len(s.now.Load().Users) }

// Entry is an account as an administrator sees it.
type Entry struct {
	User
	Pending     Step       // what is left to set up
	LockedUntil *time.Time // nobody can sign in with it before
	Permissions []access.Permission
}

func (s *Store) entry(k *book, u *User) Entry {
	e := Entry{User: *u.copy(), Pending: k.pending(u), Permissions: k.permissions(u.Roles), LockedUntil: s.waits.until(u.ID, s.o.Clock.Now())}
	s.mu.Lock()
	defer s.mu.Unlock()
	if at, ok := s.use[u.ID]; ok {
		e.LastSignInAt = &at
	}
	return e
}

// Users returns every account, by name.
func (s *Store) Users() []Entry {
	k := s.now.Load()
	out := make([]Entry, 0, len(k.Users))
	for _, u := range k.Users {
		out = append(out, s.entry(k, u))
	}
	slices.SortFunc(out, func(a, b Entry) int {
		if c := strings.Compare(fold(a.Name), fold(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// User returns one account. Another ID is AZ-1323.
func (s *Store) User(id string) (Entry, error) {
	k := s.now.Load()
	u := k.byID[id]
	if u == nil {
		return Entry{}, errcode.New(errcode.APINotFound)
	}
	return s.entry(k, u), nil
}

// Named returns the local account with a name, or the only one of a provider
// that has it.
func (s *Store) Named(name string) (Entry, error) {
	k := s.now.Load()
	if u := k.byKey[(&User{Kind: Local, Name: name}).key()]; u != nil {
		return s.entry(k, u), nil
	}
	var found *User
	for _, u := range k.Users {
		if fold(u.Name) == fold(name) {
			if found != nil {
				return Entry{}, errcode.New(errcode.APINotFound)
			}
			found = u
		}
	}
	if found == nil {
		return Entry{}, errcode.New(errcode.APINotFound)
	}
	return s.entry(k, found), nil
}

// Roles returns every role: the built-in ones, and the others by name.
func (s *Store) Roles() []Role {
	k := s.now.Load()
	var out []Role
	for i := range BuiltIn {
		out = append(out, *BuiltIn[i].copy())
	}
	n := len(out)
	for _, r := range k.Roles {
		out = append(out, *r.copy())
	}
	slices.SortFunc(out[n:], func(a, b Role) int { return strings.Compare(fold(a.Name), fold(b.Name)) })
	return out
}

// Role returns one role. Another ID is AZ-1323.
func (s *Store) Role(id string) (Role, error) {
	if r := s.now.Load().roles[id]; r != nil {
		return *r.copy(), nil
	}
	return Role{}, errcode.New(errcode.APINotFound)
}

// Run writes the times of the last sign-ins, and forgets the waits that are
// over, until ctx ends.
func (s *Store) Run(ctx context.Context) {
	tick := s.o.Clock.NewTicker(useEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.writeUse()
			return
		case <-tick.C():
			s.writeUse()
			s.waits.clean(s.o.Clock.Now())
			s.forgetEnrolments()
		}
	}
}

func (s *Store) writeUse() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.used {
		return
	}
	k := s.now.Load()
	maps.DeleteFunc(s.use, func(id string, _ time.Time) bool { return k.byID[id] == nil })
	b, err := json.Marshal(s.use)
	if err == nil {
		err = s.o.State.WriteSecret(state.FileAccountUse, append(b, '\n'))
	}
	s.used = err != nil
}

func (s *Store) signedIn(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.use[id], s.used = s.o.Clock.Now().UTC().Truncate(time.Second), true
}
