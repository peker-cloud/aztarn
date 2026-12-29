// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Store keeps the definitions in the state directory and in memory. Those in
// memory are replaced whole, so a call sees one version of them.
type Store struct {
	st    state.State
	clk   clock.Clock
	mu    sync.Mutex // one change at a time
	set   atomic.Pointer[Set]
	fault atomic.Pointer[error]
	// reserved are the destinations of alerts that are only for some tenants.
	reserved atomic.Pointer[func() map[string][]string]
	watch    []func(*Set) // told of every one in use
}

// Watch tells f what is in use now, and after each change.
func (s *Store) Watch(f func(*Set)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watch = append(s.watch, f)
	f(s.Current())
}

func (s *Store) put(set *Set) {
	s.set.Store(set)
	for _, f := range s.watch {
		f(set)
	}
}

// Open reads the definitions. Without a file, or with one that cannot be
// read (Unreadable), the defaults are in use. Such a file is left as it is.
func Open(st state.State, clk clock.Clock) *Store {
	s := &Store{st: st, clk: clk}
	d, err := s.load()
	if err != nil {
		s.fault.Store(&err)
	}
	if d == nil {
		d = &Document{Format: Format}
	}
	s.set.Store(Compile(d))
	return s
}

func (s *Store) load() (*Document, error) {
	b, err := s.st.ReadSecret(state.FileDefinitions)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The format first: the fields of a newer one have other names.
	var head struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(b, &head); err == nil && head.Format > Format {
		return nil, fmt.Errorf("format %d, and this version reads %d", head.Format, Format)
	}
	d, err := Parse(b)
	if err != nil {
		var list Errors
		if errors.As(err, &list) {
			return nil, list
		}
		return nil, err
	}
	return d, nil
}

// Current is what calls are analyzed with.
func (s *Store) Current() *Set { return s.set.Load() }

// Unreadable is why the file could not be read, or nil. The defaults are in
// use then, and changes are refused.
func (s *Store) Unreadable() error {
	if e := s.fault.Load(); e != nil {
		return *e
	}
	return nil
}

// Check validates a change without making it: next is based on the given
// version.
func (s *Store) Check(version int64, next *Document) error {
	cur := s.Current().doc
	switch {
	case s.Unreadable() != nil:
		return errcode.New(errcode.DefinitionsUnreadable)
	case version != cur.Version:
		return errcode.New(errcode.DefinitionsChanged)
	}
	if err := Validate(next); err != nil {
		return err
	}
	if err := checkAlertNames(cur, next); err != nil {
		return err
	}
	if f := s.reserved.Load(); f != nil {
		return checkReserved(s.Current(), next, (*f)())
	}
	return nil
}

// Reserve gives the destinations of alerts that only some tenants can use: the
// tenants of each. The configuration has them, and can change.
func (s *Store) Reserve(of func() map[string][]string) { s.reserved.Store(&of) }

// Change replaces the document whose version is given. record writes the
// audit record of it, with the document before and after; the change is not
// made when it fails. A document without a change keeps its version.
func (s *Store) Change(version int64, by string, next *Document, record func(before, after *Document) error) (*Set, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Check(version, next); err != nil {
		return nil, err
	}
	cur, now := s.Current(), s.clk.Now().UTC()
	next = next.Clone()
	next.Correlation.keepPrevious(&cur.doc.Correlation, version, now)
	next.keepSince(cur.doc, now)
	next.Alerts.giveIDs()
	if len(Changed(cur.doc, next)) == 0 {
		return cur, nil
	}
	next.Format, next.Version, next.ChangedAt, next.ChangedBy = Format, version+1, &now, by
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return nil, err
	}
	if b = append(b, '\n'); len(b) > MaxBytes {
		return nil, tooLarge().Err()
	}
	if err := record(cur.doc, next); err != nil {
		return nil, err
	}
	if err := s.st.WriteSecret(state.FileDefinitions, b); err != nil {
		return nil, err
	}
	set := Compile(next)
	s.put(set)
	return set, nil
}

var versionRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`"version"\s*:\s*(\d{1,18})\b`) })

// Reset puts the defaults in place of the document. A file that could not be
// read is kept under another name, which is returned. The version goes on
// from that of the file, so that two documents never have the same one.
func (s *Store) Reset(by string, record func(before, after *Document) error) (set *Set, kept string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, now := s.Current(), s.clk.Now().UTC()
	version := cur.doc.Version
	var old []byte
	if s.Unreadable() != nil {
		if old, err = s.st.ReadSecret(state.FileDefinitions); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, "", err
		}
		if m := versionRe().FindSubmatch(old); m != nil {
			n, _ := strconv.ParseInt(string(m[1]), 10, 64)
			version = max(version, n)
		}
		kept = state.FileDefinitions + ".unreadable-" + now.Format("20060102T150405Z")
	} else if len(Changed(cur.doc, &Document{})) == 0 {
		return cur, "", nil
	}
	next := &Document{Format: Format, Version: version + 1, ChangedAt: &now, ChangedBy: by}
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return nil, "", err
	}
	if err := record(cur.doc, next); err != nil {
		return nil, "", err
	}
	if kept != "" {
		if err := s.st.WriteSecret(kept, old); err != nil {
			return nil, "", err
		}
	}
	if err := s.st.WriteSecret(state.FileDefinitions, append(b, '\n')); err != nil {
		return nil, "", err
	}
	set = Compile(next)
	s.fault.Store(nil)
	s.put(set)
	return set, kept, nil
}
