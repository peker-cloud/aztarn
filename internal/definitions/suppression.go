// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Bounds of the suppressions (data-model.md Suppression).
const (
	MaxSuppressions = 500
	MaxReason       = 500 // characters
	keptOver        = 30 * 24 * time.Hour
	maxSuppressed   = 4 << 20 // bytes of the file
)

// States of a suppression.
const (
	SuppressionPlanned = "planned"
	SuppressionActive  = "active"
	SuppressionExpired = "expired" // its time passed
	SuppressionEnded   = "ended"   // somebody ended it before
)

// Suppression says that the findings of a rule are expected in a scope and
// for a time. They are stored, marked with it. Its scope is empty for the
// whole installation.
type Suppression struct {
	ID        string     `json:"id"`
	Rule      string     `json:"rule"`
	Scope     Scope      `json:"scope"`
	From      time.Time  `json:"from"`
	Until     time.Time  `json:"until"`
	Reason    string     `json:"reason,omitempty"`
	ByID      string     `json:"by_id"`
	ByName    string     `json:"by_name"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

// State at a moment.
func (x *Suppression) State(now time.Time) string {
	switch {
	case x.EndedAt != nil:
		return SuppressionEnded
	case now.Before(x.From):
		return SuppressionPlanned
	case now.Before(x.Until):
		return SuppressionActive
	}
	return SuppressionExpired
}

// over is when it stopped to apply.
func (x *Suppression) over() time.Time {
	if x.EndedAt != nil {
		return *x.EndedAt
	}
	return x.Until
}

// Suppressing are the suppressions that calls are analyzed with. Nobody may
// change them.
type Suppressing []Suppression

// By returns the one that a finding falls under, or nothing: of a rule, a
// node, the trunks of either side and the moment in which the call ended.
func (s Suppressing) By(rule, node, in, out string, at time.Time) string {
	for i := range s {
		x := &s[i]
		if x.Rule != rule || at.Before(x.From) || !at.Before(x.over()) {
			continue
		}
		if x.Scope == (Scope{}) || x.Scope.Node != "" && x.Scope.Node == node || x.Scope.Trunk != "" && (x.Scope.Trunk == in || x.Scope.Trunk == out) {
			return x.ID
		}
	}
	return ""
}

// Suppressions keeps them in the state directory and in memory.
type Suppressions struct {
	st    state.State
	clk   clock.Clock
	mu    sync.Mutex // one change at a time
	list  atomic.Pointer[Suppressing]
	fault error // why the file cannot be read; a change keeps it under another name
}

type suppressionFile struct {
	Format       int         `json:"format"`
	Suppressions Suppressing `json:"suppressions"`
}

// OpenSuppressions reads them. With a file that cannot be read (Unreadable)
// there are none.
func OpenSuppressions(st state.State, clk clock.Clock) *Suppressions {
	s := &Suppressions{st: st, clk: clk}
	list, err := s.load()
	if err != nil {
		list, s.fault = nil, err
	}
	s.list.Store(&list)
	return s
}

func (s *Suppressions) load() (Suppressing, error) {
	b, err := s.st.ReadSecret(state.FileSuppressions)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseSuppressions(b)
}

//aztarn:parser
func parseSuppressions(b []byte) (Suppressing, error) {
	if len(b) > maxSuppressed {
		return nil, errors.New("larger than what is written")
	}
	var f suppressionFile
	d := json.NewDecoder(bytes.NewReader(b))
	if err := d.Decode(&f); err != nil {
		return nil, err
	}
	if f.Format != Format {
		return nil, fmt.Errorf("format %d, and this version reads %d", f.Format, Format)
	}
	if len(f.Suppressions) > MaxSuppressions {
		return nil, fmt.Errorf("%d suppressions", len(f.Suppressions))
	}
	return f.Suppressions, nil
}

// Unreadable is why the file could not be read, or nil. No suppression is in
// use then, until somebody creates one: the file is kept under another name.
func (s *Suppressions) Unreadable() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fault
}

// Current are those in use, also planned and over ones.
func (s *Suppressions) Current() Suppressing { return *s.list.Load() }

// Create adds one: a rule, a scope, a time and a reason. Without a beginning,
// or with one in the past, it begins now. set has the trunks. record writes the
// audit record, and nothing changes when it fails.
func (s *Suppressions) Create(x Suppression, set *Set, record func(*Suppression) error) (*Suppression, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clk.Now().UTC().Truncate(time.Millisecond)
	if x.From.Before(now) {
		x.From = now
	}
	x.From, x.Until = x.From.UTC().Truncate(time.Millisecond), x.Until.UTC().Truncate(time.Millisecond)
	x.Reason = strings.TrimSpace(x.Reason)
	if err := x.validate(set); err != nil {
		return nil, err
	}
	list := s.kept(now)
	if len(list) >= MaxSuppressions {
		oldest := -1
		for i := range list {
			if at := list[i].over(); !now.Before(at) && (oldest < 0 || at.Before(list[oldest].over())) {
				oldest = i
			}
		}
		if oldest < 0 {
			return nil, Errors{{Path: "suppressions", Key: i18n.Key("definitions.error.limit"), Args: []any{MaxSuppressions}, Limit: true}}.Err()
		}
		list = slices.Delete(list, oldest, oldest+1)
	}
	var id [16]byte
	_, _ = rand.Read(id[:])
	x.ID, x.CreatedAt, x.EndedAt = fmt.Sprintf("%x", id), now, nil
	if err := s.save(append(list, x), now, func() error { return record(&x) }); err != nil {
		return nil, err
	}
	return &x, nil
}

func (x *Suppression) validate(set *Set) error {
	var out Errors
	add := func(path, key string, args ...any) { out = append(out, Error{Path: path, Key: key, Args: args}) }
	if RuleIndex(x.Rule) < 0 {
		add("rule", i18n.Key("definitions.error.rule"))
	}
	switch {
	case x.Scope.Node != "" && x.Scope.Trunk != "", x.Scope.Tenant != "":
		add("scope", i18n.Key("definitions.error.scope"))
	case !printable(x.Scope.Node, maxNode):
		add("node", i18n.Key("definitions.error.text"), maxNode)
	case x.Scope.Trunk != "" && !slices.ContainsFunc(set.doc.Trunks, func(t Trunk) bool { return t.Name == x.Scope.Trunk }):
		add("trunk", i18n.Key("definitions.error.trunk"))
	}
	if !x.Until.After(x.From) || x.Until.After(x.From.AddDate(1, 0, 0)) {
		add("until", i18n.Key("definitions.error.until"))
	}
	if !printable(x.Reason, MaxReason) {
		add("reason", i18n.Key("definitions.error.text"), MaxReason)
	}
	return out.Err()
}

// End ends one that is planned or active. AZ-1504: there is none.
func (s *Suppressions) End(id string, may func(*Suppression) bool, record func(*Suppression) error) (*Suppression, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clk.Now().UTC().Truncate(time.Millisecond)
	list := s.kept(now)
	i := slices.IndexFunc(list, func(x Suppression) bool { return x.ID == id })
	if i < 0 || !may(&list[i]) || !now.Before(list[i].over()) {
		return nil, errcode.New(errcode.DefinitionNotFound, short(id))
	}
	x := list[i]
	x.EndedAt = &now
	list[i] = x
	if err := s.save(list, now, func() error { return record(&x) }); err != nil {
		return nil, err
	}
	return &x, nil
}

func short(s string) string {
	if r := []rune(s); len(r) > 64 {
		return string(r[:64]) + "…"
	}
	return s
}

// kept is a copy without those that were over long ago.
func (s *Suppressions) kept(now time.Time) Suppressing {
	return slices.DeleteFunc(slices.Clone(s.Current()), func(x Suppression) bool { return now.Sub(x.over()) > keptOver })
}

func (s *Suppressions) save(list Suppressing, now time.Time, record func() error) error {
	b, err := json.MarshalIndent(suppressionFile{Format, list}, "", "  ")
	if err != nil {
		return err
	}
	if err := record(); err != nil {
		return err
	}
	if s.fault != nil {
		old, err := s.st.ReadSecret(state.FileSuppressions)
		if err == nil {
			err = s.st.WriteSecret(state.FileSuppressions+".unreadable-"+now.Format("20060102T150405Z"), old)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := s.st.WriteSecret(state.FileSuppressions, append(b, '\n')); err != nil {
		return err
	}
	s.fault = nil
	s.list.Store(&list)
	return nil
}

// Newest returns them with the newest first.
func (s Suppressing) Newest() Suppressing {
	out := slices.Clone(s)
	slices.SortStableFunc(out, func(a, b Suppression) int { return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID)) })
	return out
}
