// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// When somebody leaves (008 R-16): their account is disabled, which keeps
// everything it has, and only a disabled one can be deleted. What each of the
// two ends is registered with OnEnd by whoever keeps it.

// SetState disables or enables an account, and nothing else.
func (s *Store) SetState(by By, id string, to State, record Recorder) (Entry, map[string]int, error) {
	u, err := s.User(id)
	if err != nil {
		return Entry{}, nil, err
	}
	return s.ChangeUser(by, id, u.Version, UserValues{u.Name, u.DisplayName, u.Roles, u.Limits}, to, record)
}

// DeleteUser removes a disabled account (AZ-1709). Its ID is not used again.
func (s *Store) DeleteUser(id string, record Recorder) (map[string]int, error) {
	return s.change(func(e *edit) error {
		i := slices.IndexFunc(e.Users, func(u *User) bool { return u.ID == id })
		if i < 0 {
			return errcode.New(errcode.APINotFound)
		}
		u := e.Users[i]
		if u.State != Disabled {
			return errcode.New(errcode.DisableFirst)
		}
		e.Users = slices.Delete(e.Users, i, i+1)
		e.Gone = append(e.Gone, Gone{ID: u.ID, Name: u.Name, At: e.at})
		e.record = record.of(u, nil)
		return nil
	})
}
