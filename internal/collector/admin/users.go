// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"context"
	"time"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Commands of accounts (008 contracts/configuration.md).
const (
	CmdUserCreateAdmin = "user_create_admin"
	CmdUserRecover     = "user_recover"
	CmdUserUnlock      = "user_unlock"
	CmdUserList        = "user_list"
	CmdUserDisable     = "user_disable"
	CmdUserEnable      = "user_enable"
	CmdSignInTokens    = "sign_in_tokens"
)

var userActions = map[string]string{
	CmdUserCreateAdmin: ActionUserCreate, CmdUserRecover: ActionUserPassword, CmdUserUnlock: ActionUserUnlock,
	CmdUserDisable: ActionUserDisable, CmdUserEnable: ActionUserEnable, CmdSignInTokens: ActionSignInTokens,
}

// User is an account in a reply.
type User struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	DisplayName  string          `json:"display_name,omitempty"`
	Kind         accounts.Kind   `json:"kind"`
	Provider     string          `json:"provider,omitempty"`
	State        accounts.State  `json:"state"`
	Roles        []string        `json:"roles"` // their names
	Limits       accounts.Limits `json:"limits"`
	SecondFactor bool            `json:"second_factor"`
	Pending      accounts.Step   `json:"setup_pending,omitempty"`
	LockedUntil  *time.Time      `json:"locked_until"`
	LastSignInAt *time.Time      `json:"last_sign_in_at"`
}

// UserReply answers the commands about one account. The one-time password is
// shown once and never stored.
type UserReply struct {
	V int `json:"v"`
	User
	OneTimePassword string     `json:"one_time_password,omitempty"`
	PasswordUntil   *time.Time `json:"password_until,omitempty"`
	// Waited tells that an unlock ended a wait.
	Waited bool           `json:"waited,omitempty"`
	Ended  map[string]int `json:"ended,omitempty"`
}

// UsersReply answers user_list.
type UsersReply struct {
	V     int    `json:"v"`
	Users []User `json:"users"`
}

// SignInTokensReply answers sign_in_tokens.
type SignInTokensReply struct {
	V int `json:"v"`
	// State is what was chosen, and OpensAll what a token opens now.
	State    accounts.TokenSignIn `json:"state"`
	OpensAll bool                 `json:"opens_all"`
}

// RecordUser returns the step that records a change of an account before it
// is made. A change of its state and nothing else has an action of its own.
func (s *Server) RecordUser(by state.Actor, action string) accounts.Recorder {
	return func(c accounts.Changed) error {
		u, action := c.After, action
		if u == nil {
			u = c.Before
		} else if c.Before != nil && action == ActionUserChange && c.Before.State != u.State {
			action = ActionUserEnable
			if u.State == accounts.Disabled {
				action = ActionUserDisable
			}
		}
		return s.record(by, action, u.ID, c.Lines())
	}
}

// RecordRole is RecordUser for a role.
func (s *Server) RecordRole(by state.Actor, action string) func(accounts.ChangedRole) error {
	return func(c accounts.ChangedRole) error {
		r := c.After
		if r == nil {
			r = c.Before
		}
		return s.record(by, action, r.ID, c.Lines())
	}
}

// RecordMapping is RecordUser for a mapping of a group of a provider.
func (s *Server) RecordMapping(by state.Actor, action string) accounts.MappingRecorder {
	return func(c accounts.ChangedMapping) error {
		m := c.After
		if m == nil {
			m = c.Before
		}
		return s.record(by, action, m.ID, c.Lines())
	}
}

// RecordSignInTokens records who may sign in with a token from now on.
func (s *Server) RecordSignInTokens(by state.Actor) func(before, after accounts.TokenSignIn) error {
	return func(before, after accounts.TokenSignIn) error {
		return s.record(by, ActionSignInTokens, string(after), []string{"sign_in.tokens: " + string(before) + " -> " + string(after)})
	}
}

// Record writes an administrative action that is about to be done.
func (s *Server) Record(by state.Actor, action, target string, changes ...string) error {
	return s.record(by, action, target, changes)
}

func (s *Server) record(by state.Actor, action, target string, changes []string) error {
	return s.d.Audit.Write(Record{At: s.d.Clock.Now(), Actor: by, Action: action, Target: target, Result: ResultOK, Changes: changes})
}

func (s *Server) user(u *accounts.Entry) User {
	out := User{
		ID: u.ID, Name: u.Name, DisplayName: u.DisplayName, Kind: u.Kind, Provider: u.Provider, State: u.State, Roles: []string{}, Limits: u.Limits,
		SecondFactor: u.TOTP != nil, Pending: u.Pending, LockedUntil: u.LockedUntil, LastSignInAt: u.LastSignInAt,
	}
	for _, id := range u.Roles {
		if r, err := s.d.Accounts.Role(id); err == nil {
			out.Roles = append(out.Roles, r.Name)
		}
	}
	return out
}

func (s *Server) userList() any {
	out := UsersReply{V: Version, Users: []User{}}
	for _, u := range s.d.Accounts.Users() {
		out.Users = append(out.Users, s.user(&u))
	}
	return out
}

// userCommand answers the commands that change an account.
func (s *Server) userCommand(p Peer, cmd, name string) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	by := accounts.By{Actor: p.actor()}
	record := s.RecordUser(by.Actor, userActions[cmd])
	out, target := UserReply{V: Version}, ""
	var u accounts.Entry
	err := func() (err error) {
		if cmd == CmdUserCreateAdmin {
			u, out.OneTimePassword, err = s.d.Accounts.CreateAdmin(ctx, by, name, record)
			return err
		}
		if u, err = s.d.Accounts.Named(name); err != nil {
			return errcode.New(errcode.AccountUnknown, name)
		}
		target = u.ID
		switch cmd {
		case CmdUserRecover:
			if u.Kind != accounts.Local {
				return errcode.New(errcode.FromProvider)
			}
			out.OneTimePassword, out.Ended, err = s.d.Accounts.Recover(ctx, u.Name, record)
		case CmdUserUnlock:
			out.Waited, err = s.d.Accounts.Unlock(u.ID, record)
		case CmdUserDisable:
			_, out.Ended, err = s.d.Accounts.SetState(by, u.ID, accounts.Disabled, record)
		case CmdUserEnable:
			_, out.Ended, err = s.d.Accounts.SetState(by, u.ID, accounts.Active, record)
		}
		if err == nil {
			u, err = s.d.Accounts.User(u.ID)
		}
		return err
	}()
	if err != nil {
		return nil, s.refusedAccount(p, cmd, target, err)
	}
	out.User, out.PasswordUntil = s.user(&u), u.PasswordUntil
	s.d.Log.Info("account changed", "action", userActions[cmd], "user_id", u.ID, "actor", p.User)
	return out, nil
}

// refusedAccount records a refusal that has a code. The name that was typed
// is not in the record.
func (s *Server) refusedAccount(p Peer, cmd, target string, err error) error {
	for _, c := range []errcode.Code{errcode.LastAdministrator, errcode.AccountsLimit, errcode.AccountNameInvalid, errcode.FromProvider, errcode.AccountUnknown, errcode.AccountsUnreadable} {
		if errcode.Is(err, c) {
			if aerr := s.audit(p, cmd, target, c); aerr != nil {
				return aerr
			}
		}
	}
	return err
}

func (s *Server) signInTokens(p Peer, to string) (any, error) {
	if to != "" {
		if err := s.d.Accounts.SetTokenSignIn(accounts.TokenSignIn(to), s.RecordSignInTokens(p.actor())); err != nil {
			return nil, s.refusedAccount(p, CmdSignInTokens, "", err)
		}
	}
	return SignInTokensReply{V: Version, State: s.d.Accounts.TokenSignIn(), OpensAll: s.d.Accounts.TokensOpenAll()}, nil
}
