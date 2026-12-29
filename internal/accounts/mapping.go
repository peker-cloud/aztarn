// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

const maxGroup = 512 // characters of the name of a group

// Mapping gives roles and limits to the people of a group of a provider
// (data-model.md Mapping).
type Mapping struct {
	ID       string   `json:"id"`
	Provider string   `json:"provider"` // its name in the configuration
	Group    string   `json:"group"`    // exact
	Roles    []string `json:"roles"`
	Limits   Limits   `json:"limits,omitzero"`
	Version  int      `json:"version"`
}

func (m *Mapping) copy() *Mapping {
	c := *m
	c.Roles, c.Limits = slices.Clone(m.Roles), m.Limits.copy()
	return &c
}

// Mapping returns one. Another ID is AZ-1323.
func (s *Store) Mapping(id string) (Mapping, error) {
	if m := s.now.Load().mappings[id]; m != nil {
		return *m.copy(), nil
	}
	return Mapping{}, errcode.New(errcode.APINotFound)
}

// Mappings returns every mapping, by provider and group.
func (s *Store) Mappings() []Mapping {
	k := s.now.Load()
	out := make([]Mapping, 0, len(k.Mappings))
	for _, m := range k.Mappings {
		out = append(out, *m.copy())
	}
	slices.SortFunc(out, func(a, b Mapping) int {
		return cmp.Or(strings.Compare(a.Provider, b.Provider), strings.Compare(fold(a.Group), fold(b.Group)), strings.Compare(a.ID, b.ID))
	})
	return out
}

// MappingUsers tells how many people have each mapping.
func (s *Store) MappingUsers() map[string]int {
	out := map[string]int{}
	for _, u := range s.now.Load().Users {
		for _, id := range u.Mappings {
			out[id]++
		}
	}
	return out
}

// MappingValues are what somebody chooses for a mapping. The provider and the
// group are those of a new one: they do not change.
type MappingValues struct {
	Provider, Group string
	Roles           []string
	Limits          Limits
}

// ChangedMapping is a mapping before and after a change.
type ChangedMapping struct {
	Before, After *Mapping
}

// MappingRecorder writes the record of a change before it is made.
type MappingRecorder func(ChangedMapping) error

func (r MappingRecorder) of(before, after *Mapping) func() error {
	if r == nil {
		return nil
	}
	var c ChangedMapping
	if before != nil {
		c.Before = before.copy()
	}
	if after != nil {
		c.After = after.copy()
	}
	return func() error { return r(c) }
}

func (e *edit) checkMapping(m *Mapping) ([]access.Permission, error) {
	if len(m.Roles) == 0 {
		return nil, invalid(i18n.Key("accounts.error.mapping_roles"))
	}
	return e.checkGiven(m.Roles, &m.Limits)
}

// CreateMapping makes a mapping. It reaches people at the next check of their
// groups.
func (s *Store) CreateMapping(by By, v MappingValues, record MappingRecorder) (Mapping, error) {
	m := &Mapping{ID: newID(), Provider: v.Provider, Group: v.Group, Roles: slices.Clone(v.Roles), Limits: v.Limits.copy(), Version: 1}
	_, err := s.change(func(e *edit) error {
		switch {
		case len(e.Mappings) >= MaxMappings:
			return errcode.New(errcode.AccountsLimit, MaxMappings)
		case !printable(m.Group, 1, maxGroup):
			return invalid(i18n.Key("accounts.error.group"), maxGroup)
		case slices.ContainsFunc(e.Mappings, func(o *Mapping) bool { return o.Provider == m.Provider && o.Group == m.Group }):
			return invalid(i18n.Key("accounts.error.group_twice"))
		}
		set, err := e.checkMapping(m)
		if err != nil {
			return err
		}
		if err := by.may(set); err != nil {
			return err
		}
		tidy(&m.Roles)
		e.Mappings = append(e.Mappings, m)
		e.record = record.of(nil, m)
		return nil
	})
	if err != nil {
		return Mapping{}, err
	}
	return *m.copy(), nil
}

// ChangeMapping gives a mapping other roles and limits, at once for whoever
// has it.
func (s *Store) ChangeMapping(by By, id string, version int, v MappingValues, record MappingRecorder) (Mapping, map[string]int, error) {
	var out Mapping
	ended, err := s.change(func(e *edit) error {
		i := slices.IndexFunc(e.Mappings, func(m *Mapping) bool { return m.ID == id })
		if i < 0 {
			return errcode.New(errcode.APINotFound)
		}
		before := e.Mappings[i]
		if version != before.Version {
			return errcode.New(errcode.AccountChanged)
		}
		m := before.copy()
		m.Roles, m.Limits, m.Version = slices.Clone(v.Roles), v.Limits.copy(), version+1
		set, err := e.checkMapping(m)
		if err != nil {
			return err
		}
		tidy(&m.Roles)
		// Without the former limits, what it gave already is more.
		had := e.was.permissions(before.Roles)
		if !before.Limits.equal(&m.Limits) {
			had = nil
		}
		if err := by.mayGive(had, set); err != nil {
			return err
		}
		if e.same = slices.Equal(m.Roles, before.Roles) && m.Limits.equal(&before.Limits); e.same {
			out = *before.copy()
			return nil
		}
		e.Mappings[i], out = m, *m.copy()
		e.record = record.of(before, m)
		return e.give(id)
	})
	return out, ended, err
}

// DeleteMapping removes a mapping. Whoever has no other one left loses the
// access at once.
func (s *Store) DeleteMapping(id string, record MappingRecorder) (map[string]int, error) {
	return s.change(func(e *edit) error {
		i := slices.IndexFunc(e.Mappings, func(m *Mapping) bool { return m.ID == id })
		if i < 0 {
			return errcode.New(errcode.APINotFound)
		}
		before := e.Mappings[i]
		e.Mappings = slices.Delete(e.Mappings, i, i+1)
		e.record = record.of(before, nil)
		return e.give(id)
	})
}

// give calculates again what the people of a mapping have.
func (e *edit) give(mapping string) error {
	for _, x := range e.Users {
		if !slices.Contains(x.Mappings, mapping) {
			continue
		}
		u, err := e.user(x.ID)
		if err != nil {
			return err
		}
		sum := add(e.Mappings, func(m *Mapping) bool { return slices.Contains(u.Mappings, m.ID) })
		sum.to(u, u.GroupsCheckedAt)
	}
	return nil
}

func (m *Mapping) check() error {
	switch {
	case !validID(m.ID) || m.Version < 1:
		return errors.New("the ID or the version is not valid")
	case m.Provider == "":
		return errors.New("a mapping needs a provider")
	case !printable(m.Group, 1, maxGroup):
		return fmt.Errorf("a group has 1 to %d printable characters", maxGroup)
	case len(m.Roles) == 0 || len(m.Roles) > MaxRolesOf:
		return fmt.Errorf("a mapping has 1 to %d roles", MaxRolesOf)
	}
	tidy(&m.Roles)
	return m.Limits.check()
}
