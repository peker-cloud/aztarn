// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Signed is an attempt to sign in. Every refusal is AZ-1701; why is only for
// the records and the metrics.
type Signed struct {
	User *User // nil when there is no such account: what was typed can be a password
	Step Step  // what is left; empty when the person can enter
	Why  Refusal
}

// Refusal is why somebody was not let in.
type Refusal string

// Refusals.
const (
	Wrong   Refusal = "refused"
	Limited Refusal = "limited" // it has to wait
	Busy    Refusal = "busy"
)

func refused(u *User, why Refusal) (Signed, error) {
	return Signed{User: u, Why: why}, errcode.New(errcode.AccountRefused)
}

// SignIn checks a name and a password. The work and the answer are the same
// for an account that does not exist, is disabled, is of a provider or has to
// wait (FR-005).
func (s *Store) SignIn(ctx context.Context, name, password string) (Signed, error) {
	if s.fault != nil {
		return Signed{Why: Wrong}, errcode.New(errcode.AccountsUnreadable, s.fault.Error())
	}
	k := s.now.Load()
	u := k.byKey[(&User{Kind: Local, Name: name}).key()]
	key, want := fold(name), decoy
	if !ValidName(name) {
		key = "" // all of them together
	}
	if u != nil {
		key = u.ID
		if h, err := parseHash(u.Password); err == nil && u.State == Active {
			want = h
		}
	}
	right, err := s.hash.matches(ctx, password, want)
	if err != nil {
		return Signed{User: copyOf(u), Why: Busy}, err
	}
	now := s.o.Clock.Now()
	switch {
	case s.waits.waiting(key, u != nil, now):
		return refused(copyOf(u), Limited)
	case !right || len(password) > maxPassword || u.PasswordUntil != nil && !now.Before(*u.PasswordUntil):
		s.waits.fail(key, u != nil, now, s.o.Config().LockMax.D())
		return refused(copyOf(u), Wrong)
	}
	if want.old() {
		s.rehash(ctx, u.ID, u.Password, password)
	}
	if u.TOTP != nil {
		return Signed{User: u.copy(), Step: StepCode}, nil // the wait goes on until the code is right
	}
	s.waits.clear(u.ID, now)
	return Signed{User: u.copy(), Step: k.pending(u)}, nil
}

func copyOf(u *User) *User {
	if u == nil {
		return nil
	}
	return u.copy()
}

// rehash writes a password again with the parameters of today. When that is
// not possible, the next sign-in tries again.
func (s *Store) rehash(ctx context.Context, id, was, password string) {
	h, err := s.hash.make(ctx, password)
	if err != nil {
		return
	}
	_, _ = s.change(func(e *edit) error {
		u, err := e.user(id)
		if err != nil {
			return err
		}
		e.same = u.Password != was
		u.Password, u.Version = h, u.Version-1
		return nil
	})
}

// Code checks the code of the second factor, or a recovery code, of somebody
// whose password was right.
func (s *Store) Code(id, code string) (Signed, error) {
	code = cleanCode(code)
	var out Signed
	_, err := s.change(func(e *edit) error {
		u, err := e.user(id)
		if err != nil || u.State != Active || u.TOTP == nil {
			return errcode.New(errcode.AccountRefused)
		}
		u.Version-- // using a code is no change of the account
		now := s.o.Clock.Now()
		if out.User = u; s.waits.waiting(id, true, now) {
			out.Why = Limited
			return errcode.New(errcode.AccountRefused)
		}
		if step, ok := u.TOTP.accepts(code, now); ok {
			u.TOTP.LastStep = step
			return nil
		}
		sum := sha256.Sum256([]byte(code))
		for i, h := range u.Recovery {
			if subtle.ConstantTimeCompare(h, sum[:]) == 1 {
				u.Recovery = slices.Delete(u.Recovery, i, i+1)
				return nil
			}
		}
		s.waits.fail(id, true, now, s.o.Config().LockMax.D())
		out.Why = Wrong
		return errcode.New(errcode.AccountRefused)
	})
	if err != nil {
		return out, err
	}
	s.waits.clear(id, s.o.Clock.Now())
	k := s.now.Load()
	if u := k.byID[id]; u != nil {
		out.User, out.Step = u.copy(), k.pending(u)
	}
	return out, nil
}

// Entered notes that somebody signed in, for the list of accounts.
func (s *Store) Entered(id string) { s.signedIn(id) }

// Next returns what somebody still has to do, once their password and code
// were right.
func (s *Store) Next(id string) Step {
	k := s.now.Load()
	if u := k.byID[id]; u != nil {
		return k.pending(u)
	}
	return ""
}

// Verify checks the password of somebody who is signed in, before they change
// how they sign in. A wrong one is AZ-1701, and counts.
func (s *Store) Verify(ctx context.Context, id, password string) error {
	u := s.now.Load().byID[id]
	if u == nil || u.Kind != Local {
		return errcode.New(errcode.APINotFound)
	}
	h, err := parseHash(u.Password)
	if err != nil {
		return err
	}
	right, err := s.hash.matches(ctx, password, h)
	if err != nil {
		return err
	}
	now := s.o.Clock.Now()
	if s.waits.waiting(id, true, now) {
		return errcode.New(errcode.AccountRefused)
	}
	if !right {
		s.waits.fail(id, true, now, s.o.Config().LockMax.D())
		return errcode.New(errcode.AccountRefused)
	}
	return nil
}

// ChoosePassword gives somebody the password that they chose, which ends
// their other sessions. record runs before.
func (s *Store) ChoosePassword(ctx context.Context, id, password string, record Record) error {
	u := s.now.Load().byID[id]
	if u == nil || u.Kind != Local {
		return errcode.New(errcode.APINotFound)
	}
	if err := CheckPassword(u.Name, password); err != nil {
		return err
	}
	if h, err := parseHash(u.Password); err == nil {
		same, err := s.hash.matches(ctx, password, h)
		if err != nil {
			return err
		}
		if same {
			return notAccepted(i18n.Key("accounts.password.same"))
		}
	}
	h, err := s.hash.make(ctx, password)
	if err != nil {
		return err
	}
	_, err = s.change(func(e *edit) error {
		u, err := e.user(id)
		if err != nil {
			return err
		}
		u.Password, u.MustChange, u.PasswordUntil = h, false, nil
		u.Generation++
		e.record = record
		return nil
	})
	return err
}

// Enrol adds the second factor that a session began, once a code shows that
// the phone has it, and returns the recovery codes. They are not kept. A code
// that is not the current one is AZ-1704.
func (s *Store) Enrol(session, id, code string, record Record) ([]string, error) {
	s.mu.Lock()
	pending, ok := s.enrol[session]
	s.mu.Unlock()
	now := s.o.Clock.Now()
	if !ok || now.Sub(pending.at) >= enrolFor {
		return nil, errcode.New(errcode.FactorCodeWrong)
	}
	f := &Factor{Secret: pending.secret, EnrolledAt: now.UTC().Truncate(time.Second)}
	step, ok := f.accepts(cleanCode(code), now)
	if !ok {
		return nil, errcode.New(errcode.FactorCodeWrong)
	}
	f.LastStep = step
	codes, hashes := newRecovery()
	_, err := s.change(func(e *edit) error {
		u, err := e.user(id)
		if err != nil {
			return err
		}
		if u.Kind != Local {
			return errcode.New(errcode.FromProvider)
		}
		u.TOTP, u.Recovery = f, hashes
		e.record = record
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	delete(s.enrol, session)
	s.mu.Unlock()
	return codes, nil
}

// NewRecovery replaces the recovery codes of somebody with a second factor.
func (s *Store) NewRecovery(id string, record Record) ([]string, error) {
	codes, hashes := newRecovery()
	_, err := s.change(func(e *edit) error {
		u, err := e.user(id)
		if err != nil {
			return err
		}
		if u.TOTP == nil {
			return errcode.New(errcode.APINotFound)
		}
		u.Recovery, e.record = hashes, record
		return nil
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}
