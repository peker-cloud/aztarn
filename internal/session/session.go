// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Bounds of data-model.md.
const (
	MaxTotal       = 1000
	MaxPerIdentity = 20
	// Of those of people who are still signing in, apart from the others:
	// whoever has only a password must not end the sessions of its owner.
	MaxSetup       = 500
	MaxSetupPerson = 3
	SetupFor       = 15 * time.Minute

	// previousFor is how long the former secret of a session works after a
	// change of it: a page asks for its files while it opens.
	previousFor = time.Minute

	idBytes     = 8
	secretBytes = 32
	textLength  = 2*idBytes + 1 + 2*secretBytes

	sweepEvery = time.Second // so that an end reaches the streams within 5 s
	useEvery   = 5 * time.Minute
)

// Kind of a session.
type Kind string

// A monitoring session is for a screen that nobody uses: it has no limit of
// time, and may ask only for what the page table says.
const (
	Normal     Kind = "normal"
	Monitoring Kind = "monitoring"
	// Setup is that of a person whose password was right and who still has
	// something to do. It opens only the pages for it, has no permission, and
	// ends with the program (008 R-05).
	Setup Kind = "setup"
)

// Kinds lists them all.
var Kinds = []Kind{Normal, Monitoring, Setup}

// Reason why a session ended.
type Reason string

// Reasons.
const (
	SignOut Reason = "sign_out"
	Idle    Reason = "idle"
	Max     Reason = "max"
	Token   Reason = "token" // it is expired, revoked, renewed or unknown
	Limit   Reason = "limit" // its identity opened too many

	Account  Reason = "account"  // disabled, deleted, or with other credentials
	Ended    Reason = "ended"    // by its person from another session, or by an administrator
	Finished Reason = "finished" // the setup is done, and a normal one begins
	Provider Reason = "provider" // the groups have to be looked at again
)

// Owner is the identity behind a session.
type Owner = access.Ref

// Session is data-model.md Session. It has no permissions of its own: they
// are those of its identity at each request.
type Session struct {
	ID           string     `json:"id"`
	SecretSHA256 []byte     `json:"secret_sha256"`
	Kind         Kind       `json:"kind"`
	Identity     Owner      `json:"identity"`
	Generation   int        `json:"generation"` // of the secret of its identity
	BeganAt      time.Time  `json:"began_at"`
	LastUsedAt   time.Time  `json:"last_used_at"`
	From         netip.Addr `json:"from"`
	Zone         string     `json:"zone"` // IANA name
	// Permissions are those of its identity when its secret was made: with
	// more of them it gets another one (008 FR-004).
	Permissions []access.Permission `json:"permissions,omitempty"`
	// ProviderUntil ends a session whose provider does not let its groups be
	// looked at again (008 FR-017).
	ProviderUntil *time.Time `json:"provider_until,omitempty"`
	// CodeRight tells that the code of a Setup was right.
	CodeRight bool `json:"-"`

	previous      []byte // the former hash
	previousUntil time.Time
}

func (s *Session) check() error {
	id, err := hex.DecodeString(s.ID)
	switch {
	case err != nil || len(id) != idBytes || len(s.SecretSHA256) != sha256.Size:
		return errors.New("the ID or the hash is not valid")
	case s.Kind != Normal && s.Kind != Monitoring:
		return fmt.Errorf("unknown kind %q", s.Kind)
	case s.Identity.Kind != access.KindToken && s.Identity.Kind != access.KindUser || s.Identity.ID == "":
		return errors.New("it has no identity")
	}
	return nil
}

// Options configure a Store.
type Options struct {
	State  state.State
	Config func() config.UI
	// Identity returns who an identity is now, false once it is not valid.
	Identity func(Owner, Kind) (*access.Identity, bool)
	// Used is Identity for a request, which counts as a use of the token.
	Used    func(Owner, Kind) (*access.Identity, bool)
	Clock   clock.Clock
	Metrics *metrics.Registry
	Log     *slog.Logger
	// Ended learns of every session that ended, without a lock held. who is
	// nil when its identity is not valid any more.
	Ended func(s Session, who *access.Identity, why Reason)
}

// Store keeps the sessions. Each request looks at the session and at the
// identity behind it, so the end of a token needs nothing else.
type Store struct {
	o Options

	mu        sync.Mutex
	all       []*Session
	used      bool // a time of use is not written yet
	unwritten bool // an end is not written yet: it would come back
}

// Open reads the sessions. A file that cannot be read does not stop the
// collector: everybody signs in again.
func Open(o Options) (*Store, error) {
	s := &Store{o: o}
	b, err := o.State.ReadSecret(state.FileSessions)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if s.all, err = parse(b); err != nil {
			s.all = nil
			o.Log.Warn("the file of sessions is not valid: everybody signs in again", "file", state.FileSessions, "error", err)
		}
	}
	s.count()
	return s, nil
}

func parse(b []byte) (all []*Session, err error) {
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	for i, x := range all {
		if x == nil {
			return nil, fmt.Errorf("record %d is empty", i+1)
		}
		if err := x.check(); err != nil {
			return nil, fmt.Errorf("record %d: %w", i+1, err)
		}
	}
	return all, nil
}

// write saves the sessions; s.mu is held.
func (s *Store) write(all []*Session) error {
	kept := []*Session{}
	for _, x := range all {
		if x.Kind != Setup {
			kept = append(kept, x)
		}
	}
	b, err := json.Marshal(kept)
	if err == nil {
		err = s.o.State.WriteSecret(state.FileSessions, append(b, '\n'))
	}
	if err == nil {
		s.used, s.unwritten = false, false
	}
	return err
}

func (s *Store) count() {
	n := map[Kind]int{}
	for _, x := range s.all {
		n[x.Kind]++
	}
	for _, k := range Kinds {
		s.o.Metrics.Gauge("collector_ui_sessions", string(k)).Set(float64(n[k]))
	}
}

// Counts returns how many sessions there are of each kind.
func (s *Store) Counts() map[Kind]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := map[Kind]int{Normal: 0, Monitoring: 0, Setup: 0}
	for _, x := range s.all {
		n[x.Kind]++
	}
	return n
}

// Begin opens a session of who and returns its text, which is not kept.
// audit runs before it exists; when it fails there is no session. Over the
// limit of its identity, the one that was used least recently ends. AZ-1403
// tells that there are too many in total.
func (s *Store) Begin(who *access.Identity, kind Kind, from netip.Addr, zone string, audit func(Session) error) (Session, string, error) {
	return s.BeginUntil(who, kind, from, zone, nil, audit)
}

// BeginUntil is Begin for a session that ends at a time in any case.
func (s *Store) BeginUntil(who *access.Identity, kind Kind, from netip.Addr, zone string, until *time.Time, audit func(Session) error) (Session, string, error) {
	if _, err := time.LoadLocation(zone); err != nil || zone == "" || zone == "Local" {
		zone = "UTC"
	}
	var id [idBytes]byte
	_, _ = rand.Read(id[:])
	secret, sum := newSecret()
	now := s.o.Clock.Now().UTC().Truncate(time.Second)
	x := &Session{
		ID: hex.EncodeToString(id[:]), SecretSHA256: sum, Kind: kind, Identity: who.Ref(), Generation: who.Generation,
		BeganAt: now, LastUsedAt: now, From: from.Unmap().WithZone(""), Zone: zone, Permissions: slices.Clone(who.Permissions), ProviderUntil: until,
	}
	out, err := func() (*Session, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		var oldest *Session
		mine, total, most, mostOf := 0, 0, MaxTotal, MaxPerIdentity
		if kind == Setup {
			most, mostOf = MaxSetup, MaxSetupPerson
		}
		for _, o := range s.all {
			if (o.Kind == Setup) != (kind == Setup) {
				continue
			}
			if total++; o.Identity != x.Identity {
				continue
			}
			if mine++; oldest == nil || o.LastUsedAt.Before(oldest.LastUsedAt) {
				oldest = o
			}
		}
		next := slices.Clone(s.all)
		if mine < mostOf {
			oldest = nil
		} else {
			next = slices.DeleteFunc(next, func(o *Session) bool { return o == oldest })
			total--
		}
		if total >= most {
			return nil, errcode.New(errcode.SessionLimit)
		}
		if audit != nil {
			if err := audit(*x); err != nil {
				return nil, err
			}
		}
		next = append(next, x)
		if kind != Setup {
			if err := s.write(next); err != nil {
				return nil, err
			}
		}
		s.all = next
		s.count()
		return oldest, nil
	}()
	if err != nil {
		return Session{}, "", err
	}
	if out != nil {
		s.ended(*out, Limit)
	}
	return *x, x.ID + "." + secret, nil
}

func newSecret() (text string, hash []byte) {
	var secret [secretBytes]byte
	_, _ = rand.Read(secret[:])
	sum := sha256.Sum256(secret[:])
	return hex.EncodeToString(secret[:]), sum[:]
}

// Find returns the session of a request, and who is behind it now. use tells
// that a person did something; what a screen asks for by itself is no use,
// except that it keeps a monitoring screen among those of its identity.
func (s *Store) Find(text string, use bool) (Session, *access.Identity, bool) {
	var secret [secretBytes]byte
	id, known := "", false
	if len(text) == textLength && text[2*idBytes] == '.' {
		id = text[:2*idBytes]
		_, err := hex.Decode(secret[:], []byte(text[2*idBytes+1:]))
		known = err == nil
	}
	sum := sha256.Sum256(secret[:])
	want, before := make([]byte, sha256.Size), make([]byte, sha256.Size)
	s.mu.Lock()
	i := s.index(id)
	if i >= 0 {
		want = s.all[i].SecretSHA256
		if x := s.all[i]; x.previous != nil && s.o.Clock.Now().Before(x.previousUntil) {
			before = x.previous
		}
	}
	if subtle.ConstantTimeCompare(sum[:], want)|subtle.ConstantTimeCompare(sum[:], before) != 1 || !known || i < 0 {
		s.mu.Unlock()
		return Session{}, nil, false
	}
	x := s.all[i]
	who, why := s.over(x, s.o.Used)
	if why != "" {
		s.remove(x)
		s.mu.Unlock()
		s.ended(*x, why)
		return Session{}, nil, false
	}
	if x.Kind != Setup && (use || x.Kind == Monitoring) {
		x.LastUsedAt, s.used = s.o.Clock.Now().UTC().Truncate(time.Second), true
	}
	out := *x
	s.mu.Unlock()
	return out, who, true
}

// Grown gives a session another secret when its identity has more permissions
// than when it was made, and returns its new text. The former one works for a
// minute more, for what the open page still asks for. Without a new one it is
// empty.
func (s *Store) Grown(id string, who *access.Identity) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 || s.all[i].Kind == Setup || slices.Equal(s.all[i].Permissions, who.Permissions) {
		return ""
	}
	x := *s.all[i]
	had := x.Permissions
	x.Permissions = slices.Clone(who.Permissions)
	text := ""
	if slices.ContainsFunc(who.Permissions, func(p access.Permission) bool { return !slices.Contains(had, p) }) {
		x.previous, x.previousUntil = x.SecretSHA256, s.o.Clock.Now().Add(previousFor)
		text, x.SecretSHA256 = newSecret()
		text = x.ID + "." + text
	}
	next := slices.Clone(s.all)
	next[i] = &x
	if err := s.write(next); err != nil {
		s.o.Log.Error("the new secret of a session is not written: it keeps the former one", "error", err)
		return ""
	}
	s.all = next
	return text
}

// Follow lets a session go on after its own person changed their password,
// which ends the others. It has to be told before the password changes; with
// the former generation it undoes that.
func (s *Store) Follow(id string, generation int) {
	s.update(id, func(x *Session) { x.Generation = generation })
}

// CodeWasRight notes that the code of a Setup was right.
func (s *Store) CodeWasRight(id string) { s.update(id, func(x *Session) { x.CodeRight = true }) }

func (s *Store) update(id string, fn func(*Session)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(id); i >= 0 {
		x := *s.all[i]
		fn(&x)
		s.all = slices.Clone(s.all)
		s.all[i], s.used = &x, true
	}
}

// Extend moves the time at which the provider has to be asked again.
func (s *Store) Extend(id string, until time.Time) {
	s.update(id, func(x *Session) {
		if x.ProviderUntil != nil {
			x.ProviderUntil = &until
		}
	})
}

// List returns the sessions of an identity, the last one that was used first.
func (s *Store) List(who Owner) []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Session{}
	for _, x := range s.all {
		if x.Identity == who && x.Kind != Setup {
			out = append(out, *x)
		}
	}
	slices.SortStableFunc(out, func(a, b Session) int { return b.LastUsedAt.Compare(a.LastUsedAt) })
	return out
}

// Open tells whether a session goes on, for what lasts longer than a
// request.
func (s *Store) Open(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return false
	}
	_, why := s.over(s.all[i], s.o.Identity)
	return why == ""
}

func (s *Store) index(id string) int {
	return slices.IndexFunc(s.all, func(x *Session) bool { return x.ID == id })
}

// over returns who is behind a session, or why it has to end.
func (s *Store) over(x *Session, identity func(Owner, Kind) (*access.Identity, bool)) (*access.Identity, Reason) {
	who, ok := identity(x.Identity, x.Kind)
	// The session can be ahead for a moment: see Follow.
	if !ok || who.Generation > x.Generation {
		if x.Identity.Kind == access.KindUser {
			return nil, Account
		}
		return nil, Token
	}
	now, c := s.o.Clock.Now(), s.o.Config()
	if x.Kind == Setup {
		if now.Sub(x.BeganAt) >= SetupFor {
			return who, Max
		}
		return who, ""
	}
	if x.ProviderUntil != nil && !now.Before(*x.ProviderUntil) {
		return who, Provider
	}
	if x.Kind == Monitoring {
		return who, ""
	}
	switch {
	case now.Sub(x.BeganAt) >= c.SessionMax.D():
		return who, Max
	case now.Sub(x.LastUsedAt) >= c.SessionIdle.D():
		return who, Idle
	}
	return who, ""
}

// remove takes a session out; s.mu is held. When that cannot be written it
// is tried again, because the session would come back with the next start.
func (s *Store) remove(x *Session) {
	s.all = slices.DeleteFunc(slices.Clone(s.all), func(o *Session) bool { return o == x })
	s.count()
	if x.Kind == Setup {
		return
	}
	s.unwritten = true
	if err := s.write(s.all); err != nil {
		s.o.Log.Error("the end of a session is not written yet", "error", err)
	}
}

// ended tells the others, without the lock.
func (s *Store) ended(x Session, why Reason) {
	s.o.Metrics.Counter("collector_ui_sessions_ended_total", string(why)).Inc()
	if s.o.Ended != nil {
		who, _ := s.o.Identity(x.Identity, x.Kind)
		s.o.Ended(x, who, why)
	}
}

// End ends a session because its person signed out. It is false when the
// session had ended already.
func (s *Store) End(id string) bool { return s.EndFor(id, SignOut) }

// EndFor is End for another reason.
func (s *Store) EndFor(id string, why Reason) bool {
	s.mu.Lock()
	i := s.index(id)
	if i < 0 {
		s.mu.Unlock()
		return false
	}
	x := s.all[i]
	s.remove(x)
	s.mu.Unlock()
	s.ended(*x, why)
	return true
}

// EndAll ends the sessions of an identity, except one, and returns how many
// there were.
func (s *Store) EndAll(who Owner, except string, why Reason) int {
	return s.end(func(x *Session) Reason {
		if x.Identity != who || x.ID == except {
			return ""
		}
		return why
	})
}

// EndOf ends the sessions of an identity that cannot go on, and returns how
// many there were.
func (s *Store) EndOf(who Owner, _ access.TokenState) int {
	return s.end(func(x *Session) Reason {
		if x.Identity != who {
			return ""
		}
		// One that began with the new secret already goes on.
		_, why := s.over(x, s.o.Identity)
		return why
	})
}

func (s *Store) end(which func(*Session) Reason) int {
	s.mu.Lock()
	var out []Session
	var why []Reason
	kept := slices.DeleteFunc(slices.Clone(s.all), func(x *Session) bool {
		r := which(x)
		if r != "" {
			out, why = append(out, *x), append(why, r)
		}
		return r != ""
	})
	if len(out) > 0 {
		s.all, s.unwritten = kept, true
		s.count()
	}
	if s.unwritten {
		if err := s.write(s.all); err != nil && len(out) > 0 {
			s.o.Log.Error("the end of a session is not written yet", "error", err)
		}
	}
	s.mu.Unlock()
	for i := range out {
		s.ended(out[i], why[i])
	}
	return len(out)
}

func (s *Store) sweep() {
	s.end(func(x *Session) Reason { _, why := s.over(x, s.o.Identity); return why })
}

// Run ends the sessions whose time is over, and writes when they were used,
// until ctx ends.
func (s *Store) Run(ctx context.Context) {
	sweep, use := s.o.Clock.NewTicker(sweepEvery), s.o.Clock.NewTicker(useEvery)
	defer sweep.Stop()
	defer use.Stop()
	for {
		select {
		case <-ctx.Done():
			s.writeUse()
			return
		case <-sweep.C():
			s.sweep()
		case <-use.C():
			s.writeUse()
		}
	}
}

func (s *Store) writeUse() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used || s.unwritten {
		if err := s.write(s.all); err != nil {
			s.o.Log.Warn("the last use of the sessions is not written", "error", strings.TrimSpace(err.Error()))
		}
	}
}
