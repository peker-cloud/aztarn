// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Accounts of a provider (008 FR-003, FR-017). The provider says who somebody
// is and which groups they have; the mappings say what that gives here.

// Proven is somebody who proved at a provider who they are.
type Proven struct {
	Provider string // its name in the configuration
	Subject  string // their permanent identifier there
	Name     string
	Display  string
	Groups   []string
}

// Sum is what several mappings give together.
type Sum struct {
	Mappings    []string // their IDs
	Roles       []string
	Limits      Limits
	Permissions []access.Permission
}

func subjectKey(provider, subject string) string { return provider + "\x00" + subject }

// add adds up some mappings: the roles, and the limits unless one of them has
// none.
func add(all []*Mapping, which func(*Mapping) bool) Sum {
	var out Sum
	free := false
	for _, m := range all {
		if !which(m) {
			continue
		}
		out.Mappings, out.Roles = append(out.Mappings, m.ID), append(out.Roles, m.Roles...)
		free = free || m.Limits.None()
		out.Limits.Tenants = append(out.Limits.Tenants, m.Limits.Tenants...)
		out.Limits.Trunks = append(out.Limits.Trunks, m.Limits.Trunks...)
		out.Limits.Nodes = append(out.Limits.Nodes, m.Limits.Nodes...)
	}
	if free {
		out.Limits = Limits{}
	}
	for _, l := range []*[]string{&out.Mappings, &out.Roles, &out.Limits.Tenants, &out.Limits.Trunks, &out.Limits.Nodes} {
		tidy(l)
	}
	return out
}

func of(provider string, groups []string) func(*Mapping) bool {
	return func(m *Mapping) bool { return m.Provider == provider && slices.Contains(groups, m.Group) }
}

// to gives a sum to an account. Without any mapping its access is withdrawn.
func (x Sum) to(u *User, checked *time.Time) {
	u.Mappings, u.Roles, u.Limits, u.GroupsCheckedAt = x.Mappings, x.Roles, x.Limits, checked
	if u.Roles == nil {
		u.Roles = []string{}
	}
	if len(x.Mappings) == 0 {
		u.GroupsCheckedAt = nil
	}
}

// Given returns what some groups of a provider give, without changing
// anything.
func (s *Store) Given(provider string, groups []string) Sum {
	k := s.now.Load()
	x := add(k.Mappings, of(provider, groups))
	x.Permissions = k.permissions(x.Roles)
	if !x.Limits.None() {
		x.Permissions = slices.DeleteFunc(x.Permissions, access.OfInstallation)
	}
	return x
}

// named makes a name that an account can have of what a provider says. It is
// only shown: the account is found by its identifier.
func named(s, subject string) string {
	clean := func(s string) string {
		s = strings.Map(func(r rune) rune {
			if r == utf8.RuneError || !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-@", r) {
				return '-'
			}
			return r
		}, strings.TrimSpace(s))
		if r := []rune(s); len(r) > maxName {
			s = string(r[:maxName])
		}
		return s
	}
	if n := clean(s); strings.Trim(n, "-") != "" {
		return n
	}
	return clean(subject)
}

func shown(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > maxDisplay {
		s = strings.TrimSpace(string(r[:maxDisplay]))
	}
	return s
}

// Enter lets somebody in whom a provider vouches for. Their account is made at
// the first time, and has the roles and limits that their groups give now.
// Without a mapping it is AZ-1713 and any access they had ends. A disabled
// account is AZ-1701. from is where they are.
func (s *Store) Enter(p Proven, from state.Actor, record func(action Change) Recorder) (Signed, error) {
	if s.fault != nil {
		return Signed{Why: Wrong}, errcode.New(errcode.AccountsUnreadable, s.fault.Error())
	}
	if !printable(p.Subject, 1, maxSubject) {
		return Signed{Why: Wrong}, errcode.New(errcode.ProviderFailed, p.Provider)
	}
	var out Signed
	none := false
	_, err := s.change(func(e *edit) error {
		was := e.was.bySubject[subjectKey(p.Provider, p.Subject)]
		sum := add(e.Mappings, of(p.Provider, p.Groups))
		none = len(sum.Mappings) == 0
		if was == nil {
			if none {
				return errcode.New(errcode.NoMappedGroup)
			}
			if len(e.Users) >= MaxUsers {
				return errcode.New(errcode.AccountsLimit, MaxUsers)
			}
			u := &User{ID: newID(), Name: named(p.Name, p.Subject), DisplayName: shown(p.Display), Kind: Provider, Provider: p.Provider, Subject: p.Subject, State: Active, Version: 1, CreatedAt: e.at, ChangedAt: e.at}
			sum.to(u, &e.at)
			by := from
			by.Kind, by.ID, by.User = state.ActorUser, u.ID, u.Name
			maker := by.Bare()
			u.CreatedBy = &maker
			e.Users = append(e.Users, u)
			e.record, out.User = record(Created).of(nil, u), u
			return nil
		}
		if out.User = was; was.State != Active {
			out.Why = Wrong
			return errcode.New(errcode.AccountRefused)
		}
		u, err := e.user(was.ID)
		if err != nil {
			return err
		}
		u.Name = named(p.Name, p.Subject)
		if d := shown(p.Display); d != "" {
			u.DisplayName = d
		}
		sum.to(u, &e.at)
		if out.User = u; sameGiven(was, u) && was.Name == u.Name && was.DisplayName == u.DisplayName {
			u.Version--
			e.same = none // it was withdrawn already
			return nil
		}
		e.record = record(Updated).of(was, u)
		return nil
	})
	if err == nil && none {
		err = errcode.New(errcode.NoMappedGroup)
	}
	if out.User = copyOf(out.User); err != nil && out.Why == "" {
		out.Why = Wrong
	}
	return out, err
}

// Change says whether an account is new, for its record.
type Change bool

// What a provider can do to an account.
const (
	Created Change = true
	Updated Change = false
)

func sameGiven(a, b *User) bool {
	return slices.Equal(a.Mappings, b.Mappings) && slices.Equal(a.Roles, b.Roles) && a.Limits.equal(&b.Limits) && a.Withdrawn() == b.Withdrawn()
}

// Checked is what a provider says of an account during a session, or of
// somebody who has tokens.
type Checked struct {
	ID     string
	Groups []string // nil: it does not let them in any more
}

// Confirm keeps what a provider said of some accounts: new roles and limits,
// or that the access is withdrawn. All of them are one change of the file.
// record writes each one whose roles or limits change.
func (s *Store) Confirm(list []Checked, record Recorder) (map[string]int, error) {
	return s.change(func(e *edit) error {
		var records []func() error
		e.same = true
		for _, x := range list {
			was := e.was.byID[x.ID]
			if was == nil || was.Kind != Provider || was.Withdrawn() {
				continue
			}
			u, err := e.user(x.ID)
			if err != nil {
				return err
			}
			e.same = false
			add(e.Mappings, of(u.Provider, x.Groups)).to(u, &e.at)
			if sameGiven(was, u) {
				u.Version--
				u.ChangedAt = was.ChangedAt
			} else if fn := record.of(was, u); fn != nil {
				records = append(records, fn)
			}
		}
		e.record = func() error {
			for _, fn := range records {
				if err := fn(); err != nil {
					return err
				}
			}
			return nil
		}
		return nil
	})
}

// OfProvider returns the accounts of a provider that have access now.
func (s *Store) OfProvider(name string) (out []User) {
	for _, u := range s.now.Load().Users {
		if u.Kind == Provider && u.Provider == name && u.State == Active && !u.Withdrawn() {
			out = append(out, *u.copy())
		}
	}
	return out
}
