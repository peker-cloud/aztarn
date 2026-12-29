// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// Restored is the file of accounts after a restore.
type Restored struct {
	File []byte // nil when there is nothing to know
	// Disabled and Deleted are names of the backup that stay so, because
	// that is how they are here.
	Disabled, Deleted []string
}

// MergeRestored joins the accounts of a backup with those of the installation
// that it replaces; nil is a file that does not exist. The accounts come back
// as they were, but for what this installation knows better: who was disabled
// or deleted, and passwords, factors and codes that were replaced or used
// since. What is known of accounts that are not in the backup is kept for a
// later restore of another one.
func MergeRestored(here, backup []byte, now time.Time) (*Restored, error) {
	known, f := &file{}, &file{Format: Format, Users: []*User{}, TokenSignIn: UntilFirstAdmin}
	for _, x := range []struct {
		b    []byte
		into **file
		of   string
	}{{here, &known, "this host"}, {backup, &f, "the backup"}} {
		if x.b == nil {
			continue
		}
		p, err := parse(x.b)
		if err == nil {
			_, err = compile(p)
		}
		if err != nil {
			return nil, fmt.Errorf("the accounts of %s: %w", x.of, err)
		}
		*x.into = p
	}
	r := &Restored{}
	gone := func(l []Gone, id string) int { return slices.IndexFunc(l, func(g Gone) bool { return g.ID == id }) }
	find := func(l []*User, id string) int { return slices.IndexFunc(l, func(u *User) bool { return u.ID == id }) }

	f.Users = slices.DeleteFunc(f.Users, func(u *User) bool {
		if gone(known.Gone, u.ID) < 0 {
			return false
		}
		r.Deleted = append(r.Deleted, u.Name)
		return true
	})
	for _, u := range f.Users {
		i := find(known.Users, u.ID)
		if i < 0 {
			continue
		}
		k := known.Users[i]
		if k.State == Disabled && u.State != Disabled {
			u.State = Disabled
			r.Disabled = append(r.Disabled, u.Name)
		}
		if k.Kind == u.Kind && k.Generation >= u.Generation {
			u.Password, u.MustChange, u.PasswordUntil = k.Password, k.MustChange, k.PasswordUntil
			u.TOTP, u.Recovery, u.Generation = k.TOTP, k.Recovery, k.Generation
		}
		u.Version = max(u.Version, k.Version) + 1
	}
	for _, g := range known.Gone {
		if gone(f.Gone, g.ID) < 0 {
			f.Gone = append(f.Gone, g)
		}
	}
	for _, k := range known.Users {
		if k.State == Disabled && find(f.Users, k.ID) < 0 && gone(f.Gone, k.ID) < 0 {
			f.Gone = append(f.Gone, Gone{ID: k.ID, Name: k.Name, At: k.ChangedAt})
		}
	}
	f.Gone = slices.DeleteFunc(f.Gone, func(g Gone) bool { return now.Sub(g.At) >= goneFor || find(f.Users, g.ID) >= 0 })
	slices.SortStableFunc(f.Gone, func(a, b Gone) int { return a.At.Compare(b.At) })
	if backup == nil && len(f.Gone) == 0 {
		return r, nil
	}
	if _, err := compile(f); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	r.File = append(b, '\n')
	return r, err
}
