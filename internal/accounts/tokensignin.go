// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// TokenSignIn is what an API token opens in the web interface (R-14).
type TokenSignIn string

// States of TokenSignIn.
const (
	// UntilFirstAdmin is the start: everything, as before there were
	// accounts. It becomes Monitoring when the first administrator is ready.
	UntilFirstAdmin TokenSignIn = "until_first_admin"
	Monitoring      TokenSignIn = "monitoring" // only the monitoring screen
	Always          TokenSignIn = "always"
)

// TokenSignIns lists them all.
var TokenSignIns = []TokenSignIn{UntilFirstAdmin, Monitoring, Always}

// TokenSignIn returns the state.
func (s *Store) TokenSignIn() TokenSignIn { return s.now.Load().TokenSignIn }

// TokensOpenAll tells whether a token opens a full session of the web
// interface now.
func (s *Store) TokensOpenAll() bool {
	k := s.now.Load()
	return k.TokenSignIn == Always || k.TokenSignIn == UntilFirstAdmin && k.admins == 0
}

// SetTokenSignIn changes the state. The sessions that it no longer allows
// end by themselves, because each one is asked for who is behind it.
func (s *Store) SetTokenSignIn(to TokenSignIn, record func(before, after TokenSignIn) error) error {
	if !slices.Contains(TokenSignIns, to) {
		return invalid(i18n.Key("accounts.error.token_sign_in"))
	}
	_, err := s.change(func(e *edit) error {
		if e.same = e.TokenSignIn == to; e.same {
			return nil
		}
		was := e.TokenSignIn
		e.TokenSignIn = to
		e.record = func() error { return record(was, to) }
		return nil
	})
	return err
}
