// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"context"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// UserValues are what an administrator chooses for an account.
type UserValues struct {
	Name        string
	DisplayName string
	Roles       []string
	Limits      Limits
}

// Changed is an account before and after a change; Before is nil for a new
// one, and After for a deleted one.
type Changed struct {
	Before, After *User
}

// Recorder writes the record of a change before it is made.
type Recorder func(Changed) error

func (r Recorder) of(before, after *User) func() error {
	if r == nil {
		return nil
	}
	return func() error {
		c := Changed{Before: before}
		if after != nil {
			c.After = after.copy()
		}
		return r(c)
	}
}

func (e *edit) taken(u *User) bool {
	return u.Kind == Local && slices.ContainsFunc(e.Users, func(o *User) bool { return o.ID != u.ID && o.key() == u.key() })
}

func (v *UserValues) check() error {
	if !ValidName(v.Name) {
		return errcode.New(errcode.AccountNameInvalid)
	}
	if v.DisplayName != "" && !printable(v.DisplayName, 1, maxDisplay) {
		return invalid(i18n.Key("accounts.error.display_name"), maxDisplay)
	}
	return nil
}

// setOneTime gives an account a one-time password, whose hash is h.
func (s *Store) setOneTime(u *User, h string, at time.Time) {
	until := at.Add(s.o.Config().OneTimePassword.D())
	u.Password, u.MustChange, u.PasswordUntil = h, true, &until
	u.Generation++
}

// CreateUser makes a local account, and returns the one-time password with
// which it starts. It is not kept.
func (s *Store) CreateUser(ctx context.Context, by By, v UserValues, record Recorder) (Entry, string, error) {
	if err := v.check(); err != nil {
		return Entry{}, "", err
	}
	password := oneTime()
	h, err := s.hash.make(ctx, password)
	if err != nil {
		return Entry{}, "", err
	}
	id := newID()
	_, err = s.change(func(e *edit) error {
		if len(e.Users) >= MaxUsers {
			return errcode.New(errcode.AccountsLimit, MaxUsers)
		}
		maker := by.Actor.Bare()
		u := &User{ID: id, Name: v.Name, DisplayName: v.DisplayName, Kind: Local, State: Active, Roles: slices.Clone(v.Roles), Limits: v.Limits.copy(), Version: 1, CreatedAt: e.at, CreatedBy: &maker, ChangedAt: e.at}
		if e.taken(u) {
			return errcode.New(errcode.AccountNameInvalid)
		}
		set, err := e.checkGiven(u.Roles, &u.Limits)
		if err != nil {
			return err
		}
		if err := by.may(set); err != nil {
			return err
		}
		s.setOneTime(u, h, e.at)
		u.Generation = 0
		e.Users = append(e.Users, u)
		e.record = record.of(nil, u)
		return nil
	})
	if err != nil {
		return Entry{}, "", err
	}
	u, err := s.User(id)
	return u, password, err
}

// ChangeUser gives an account other values and another state. version is the
// one that was read: after another change it is AZ-1705. ended says what the
// change ended.
func (s *Store) ChangeUser(by By, id string, version int, v UserValues, to State, record Recorder) (after Entry, ended map[string]int, err error) {
	if to != Active && to != Disabled {
		return Entry{}, nil, invalid(i18n.Key("accounts.error.state"))
	}
	if ended, err = s.change(func(e *edit) error {
		u, err := e.user(id)
		if err != nil {
			return err
		}
		before := e.was.byID[id]
		if version != 0 && version != before.Version {
			return errcode.New(errcode.AccountChanged)
		}
		had := e.was.permissions(before.Roles)
		u.Name, u.DisplayName, u.State = v.Name, v.DisplayName, to
		u.Roles, u.Limits = slices.Compact(slices.Sorted(slices.Values(v.Roles))), v.Limits.copy()
		set, err := e.checkGiven(u.Roles, &u.Limits)
		if err != nil {
			return err
		}
		if u.Kind == Provider {
			if u.Name != before.Name || !slices.Equal(u.Roles, before.Roles) || !u.Limits.equal(&before.Limits) {
				return errcode.New(errcode.FromProvider)
			}
		} else if err := v.check(); err != nil {
			return err
		} else if e.taken(u) {
			return errcode.New(errcode.AccountNameInvalid)
		}
		if err := by.mayGive(had, set); err != nil {
			return err
		}
		if before.State == Disabled && to == Active {
			if err := by.may(set); err != nil {
				return err
			}
		}
		e.same = u.Name == before.Name && u.DisplayName == before.DisplayName && u.State == before.State && slices.Equal(u.Roles, before.Roles) && u.Limits.equal(&before.Limits)
		e.record = record.of(before, u)
		return nil
	}); err != nil {
		return Entry{}, nil, err
	}
	after, err = s.User(id)
	return after, ended, err
}

// local is an account whose way to sign in somebody else changes. They must
// have every permission of it: otherwise its new password would give them.
func (e *edit) local(by By, id string) (*User, error) {
	u, err := e.user(id)
	if err != nil {
		return nil, err
	}
	if u.Kind != Local {
		return nil, errcode.New(errcode.FromProvider)
	}
	return u, by.may(e.was.permissions(u.Roles))
}

// ResetPassword gives an account a one-time password and ends its sessions.
func (s *Store) ResetPassword(ctx context.Context, by By, id string, record Recorder) (string, map[string]int, error) {
	return s.reset(ctx, id, func(e *edit) (*User, error) { return e.local(by, id) }, record)
}

func (s *Store) reset(ctx context.Context, id string, which func(*edit) (*User, error), record Recorder) (string, map[string]int, error) {
	password := oneTime()
	h, err := s.hash.make(ctx, password)
	if err != nil {
		return "", nil, err
	}
	ended, err := s.change(func(e *edit) error {
		u, err := which(e)
		if err != nil {
			return err
		}
		s.setOneTime(u, h, e.at)
		e.record = record.of(e.was.byID[u.ID], u)
		id = u.ID
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	s.waits.clear(id, s.o.Clock.Now())
	return password, ended, nil
}

// RemoveFactor takes the second factor of an account away and ends its
// sessions. When a role requires one, the next sign-in asks for a new one.
func (s *Store) RemoveFactor(by By, id string, record Recorder) (map[string]int, error) {
	return s.change(func(e *edit) error {
		u, err := e.local(by, id)
		if err != nil {
			return err
		}
		if u.TOTP == nil {
			return errcode.New(errcode.APINotFound)
		}
		u.TOTP, u.Recovery = nil, nil
		u.Generation++
		e.record = record.of(e.was.byID[id], u)
		return nil
	})
}

// Unlock ends the wait of an account. It is false when there was none.
func (s *Store) Unlock(id string, record Recorder) (bool, error) {
	u, err := s.User(id)
	if err != nil {
		return false, err
	}
	if u.LockedUntil == nil {
		return false, nil
	}
	if record != nil {
		if err := record(Changed{Before: &u.User, After: &u.User}); err != nil {
			return false, err
		}
	}
	return s.waits.clear(id, s.o.Clock.Now()), nil
}

// CreateAdmin makes an administrator from the server, the first one or
// another.
func (s *Store) CreateAdmin(ctx context.Context, by By, name string, record Recorder) (Entry, string, error) {
	return s.CreateUser(ctx, by, UserValues{Name: name, Roles: []string{RoleAdmin}}, record)
}

// Recover gives a local account access again from the server: a one-time
// password, no second factor, enabled, and without a wait. It is the only way
// to do that with the last administrator.
func (s *Store) Recover(ctx context.Context, name string, record Recorder) (string, map[string]int, error) {
	return s.reset(ctx, "", func(e *edit) (*User, error) {
		i := slices.IndexFunc(e.Users, func(u *User) bool { return u.Kind == Local && fold(u.Name) == fold(name) })
		if i < 0 {
			return nil, errcode.New(errcode.APINotFound)
		}
		u, err := e.user(e.Users[i].ID)
		if err != nil {
			return nil, err
		}
		e.recover = true
		u.TOTP, u.Recovery, u.State = nil, nil, Active
		return u, nil
	}, record)
}

// RoleValues are what somebody chooses for a role.
type RoleValues struct {
	Name         string
	Permissions  []access.Permission
	SecondFactor bool
}

// ChangedRole is a role before and after a change.
type ChangedRole struct {
	Before, After *Role
}

func (e *edit) checkRole(r *Role) error {
	if !printable(r.Name, 1, maxName) {
		return invalid(i18n.Key("accounts.error.role_name"), maxName)
	}
	same := func(o Role) bool { return o.ID != r.ID && fold(o.Name) == fold(r.Name) }
	if slices.ContainsFunc(BuiltIn, same) || slices.ContainsFunc(e.Roles, func(o *Role) bool { return same(*o) }) {
		return invalid(i18n.Key("accounts.error.role_same_name"))
	}
	if len(r.Permissions) == 0 {
		return invalid(i18n.Key("accounts.error.role_empty"))
	}
	for _, p := range r.Permissions {
		if !slices.Contains(access.Permissions, p) {
			return invalid(i18n.Key("accounts.error.permission_unknown"), string(p))
		}
		if m := access.Missing(r.Permissions, p); len(m) > 0 {
			return invalid(i18n.Key("accounts.error.permission_needs"), string(p), string(m[0]))
		}
	}
	return nil
}

// CreateRole makes a role.
func (s *Store) CreateRole(by By, v RoleValues, record func(ChangedRole) error) (Role, error) {
	r := &Role{ID: newID(), Name: v.Name, Permissions: slices.Clone(v.Permissions), SecondFactor: v.SecondFactor, Version: 1}
	_, err := s.change(func(e *edit) error {
		if len(e.Roles) >= MaxRoles {
			return errcode.New(errcode.AccountsLimit, MaxRoles)
		}
		if err := e.checkRole(r); err != nil {
			return err
		}
		if err := by.may(r.Permissions); err != nil {
			return err
		}
		r.Permissions = access.Ordered(r.Permissions)
		e.Roles = append(e.Roles, r)
		e.record = func() error { return record(ChangedRole{After: r.copy()}) }
		return nil
	})
	if err != nil {
		return Role{}, err
	}
	return *r.copy(), nil
}

// ErrBuiltIn refuses a change of a built-in role: it can be cloned.
var ErrBuiltIn = invalid(i18n.Key("accounts.error.built_in"))

func (e *edit) role(id string) (int, error) {
	if slices.ContainsFunc(BuiltIn, func(r Role) bool { return r.ID == id }) {
		return 0, ErrBuiltIn
	}
	if i := slices.IndexFunc(e.Roles, func(r *Role) bool { return r.ID == id }); i >= 0 {
		return i, nil
	}
	return 0, errcode.New(errcode.APINotFound)
}

// ChangeRole gives a role other values. Whoever has it has the new
// permissions with the next request.
func (s *Store) ChangeRole(by By, id string, version int, v RoleValues, record func(ChangedRole) error) (Role, map[string]int, error) {
	var out Role
	ended, err := s.change(func(e *edit) error {
		i, err := e.role(id)
		if err != nil {
			return err
		}
		before := e.Roles[i]
		if version != before.Version {
			return errcode.New(errcode.AccountChanged)
		}
		r := &Role{ID: id, Name: v.Name, Permissions: slices.Clone(v.Permissions), SecondFactor: v.SecondFactor, Version: version + 1}
		if err := e.checkRole(r); err != nil {
			return err
		}
		if err := by.mayGive(before.Permissions, r.Permissions); err != nil {
			return err
		}
		r.Permissions = access.Ordered(r.Permissions)
		if e.same = r.Name == before.Name && slices.Equal(r.Permissions, before.Permissions) && r.SecondFactor == before.SecondFactor; e.same {
			out = *before.copy()
			return nil
		}
		e.Roles[i], out = r, *r.copy()
		e.record = func() error { return record(ChangedRole{before.copy(), r.copy()}) }
		return e.checkLimited()
	})
	return out, ended, err
}

// RoleUsers returns who has a role, by name, and how many mappings give it.
func (s *Store) RoleUsers(id string) (users []Entry, mappings int) {
	k := s.now.Load()
	for _, m := range k.Mappings {
		if slices.Contains(m.Roles, id) {
			mappings++
		}
	}
	return slices.DeleteFunc(s.Users(), func(u Entry) bool { return !slices.Contains(u.Roles, id) }), mappings
}

// DeleteRole removes a role that nobody has.
func (s *Store) DeleteRole(id string, record func(ChangedRole) error) error {
	_, err := s.change(func(e *edit) error {
		i, err := e.role(id)
		if err != nil {
			return err
		}
		used := 0
		for _, u := range e.Users {
			if slices.Contains(u.Roles, id) {
				used++
			}
		}
		for _, m := range e.Mappings {
			if slices.Contains(m.Roles, id) {
				used++
			}
		}
		if used > 0 {
			return invalid(i18n.Key("accounts.error.role_used"), used)
		}
		before := e.Roles[i]
		e.Roles = slices.Delete(e.Roles, i, i+1)
		e.record = func() error { return record(ChangedRole{Before: before.copy()}) }
		return nil
	})
	return err
}
