// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/session"
)

// Users is the answer of GET /users.
type Users struct {
	Users []User `json:"users"` // by name
}

// User is an account.
type User struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	DisplayName  *string    `json:"display_name"`
	Kind         string     `json:"kind"`     // `local` or `provider`
	Provider     *string    `json:"provider"` // its name in the configuration
	State        string     `json:"state"`    // `active` or `disabled`
	Roles        []string   `json:"roles"`    // IDs
	Limits       Limits     `json:"limits"`
	SecondFactor bool       `json:"second_factor"`
	SetupPending bool       `json:"setup_pending"` // the password or the second factor is still to be chosen
	LockedUntil  *time.Time `json:"locked_until"`  // no sign-in before, after wrong attempts
	LastSignInAt *time.Time `json:"last_sign_in_at"`
	CreatedAt    time.Time  `json:"created_at"`
	Version      int        `json:"version"`
}

// UserRequest is the body of POST /users.
type UserRequest struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Roles       []string `json:"roles"` // IDs
	Limits      Limits   `json:"limits"`
}

// UserChange is the body of PUT /users/{id}. What is left out becomes empty.
type UserChange struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Roles       []string `json:"roles"`
	Limits      Limits   `json:"limits"`
	State       string   `json:"state"`   // `active` or `disabled`; disabling keeps everything and can be undone
	Version     int      `json:"version"` // the one that was read
}

// CreatedUser is the answer to a new account or password. The password is shown
// this once.
type CreatedUser struct {
	User            User      `json:"user"`
	OneTimePassword string    `json:"one_time_password"` // it has to be changed at the first sign-in
	PasswordUntil   time.Time `json:"password_until"`
	Ended           Ended     `json:"ended"`
}

// ChangedUser is the answer to a change of an account.
type ChangedUser struct {
	User  User  `json:"user"`
	Ended Ended `json:"ended"`
}

// Ended is what a change ended or deleted.
type Ended struct {
	Sessions      int `json:"sessions"`
	Streams       int `json:"streams"`
	DeepSearches  int `json:"deep_searches"`
	SavedSearches int `json:"saved_searches"` // private ones, deleted
	Preferences   int `json:"preferences"`    // deleted
	PassedOn      int `json:"passed_on"`      // shared searches that have a new owner: who deleted the account
	Tokens        int `json:"tokens"`         // API tokens of the account that was deleted, revoked
}

func endedOf(n map[string]int) Ended {
	return Ended{Sessions: n[access.EndedSessions], Streams: n[access.EndedStreams], DeepSearches: n[access.EndedDeepSearches], SavedSearches: n[access.EndedSaved], Preferences: n[access.EndedPreferences]}
}

// SignInTokens is who may sign in to the web interface with an API token.
type SignInTokens struct {
	State string `json:"state"` // `until_first_admin`, `monitoring` or `always`
}

var manageUsers = access.Rule{Permission: access.ManageUsers, Whole: true}

func userEndpoints() []endpoint {
	return []endpoint{
		{
			method: http.MethodGet, path: "/users", doc: "The accounts.",
			rule: manageUsers, answer: Users{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.Users()) },
		},
		{
			method: http.MethodPost, path: "/users", doc: "Creates a local account with a one-time password. It leaves an audit record.",
			rule: manageUsers, body: UserRequest{}, answer: CreatedUser{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var in UserRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusCreated)(c.CreateUser(in))
			},
		},
		{
			method: http.MethodGet, path: "/users/{id}", doc: "One account.",
			rule: manageUsers, answer: User{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.User(c.vars["id"])) },
		},
		{
			method: http.MethodPut, path: "/users/{id}", doc: "Changes, disables or enables an account. Of one of a provider only the state and the display name change: the rest comes from its groups. It leaves an audit record.",
			rule: manageUsers, body: UserChange{}, answer: ChangedUser{},
			serve: func(c *call) error {
				var in UserChange
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.ChangeUser(c.vars["id"], in))
			},
		},
		{
			method: http.MethodDelete, path: "/users/{id}", doc: "Deletes a disabled account with its password, second factor, preferences and private searches, and revokes its tokens. Its records stay, with its name; its shared searches pass to who deletes it. It leaves an audit record.",
			rule: manageUsers, answer: ChangedUser{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.DeleteUser(c.vars["id"])) },
		},
		{
			method: http.MethodPost, path: "/users/{id}/reset-password", doc: "Gives a local account a new one-time password, and ends its sessions. It leaves an audit record.",
			rule: manageUsers, answer: CreatedUser{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.ResetPassword(c.vars["id"])) },
		},
		{
			method: http.MethodPost, path: "/users/{id}/remove-second-factor", doc: "Removes the second factor of somebody who lost it, and ends their sessions. It leaves an audit record.",
			rule: manageUsers, answer: ChangedUser{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.RemoveSecondFactor(c.vars["id"])) },
		},
		{
			method: http.MethodPost, path: "/users/{id}/unlock", doc: "Ends the wait after wrong attempts to sign in. It leaves an audit record.",
			rule: manageUsers, answer: ChangedUser{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.UnlockUser(c.vars["id"])) },
		},
		{
			method: http.MethodPost, path: "/users/{id}/end-sessions", doc: "Ends the sessions of an account. It leaves an audit record.",
			rule: manageUsers, answer: ChangedUser{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.EndSessions(c.vars["id"])) },
		},
		{
			method: http.MethodGet, path: "/sign-in/tokens", doc: "What an API token opens in the web interface.",
			rule: manageUsers, answer: SignInTokens{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.SignInTokens()) },
		},
		{
			method: http.MethodPut, path: "/sign-in/tokens", doc: "Changes what an API token opens in the web interface: `until_first_admin`, `monitoring` or `always`. The use of tokens in the API does not change. It leaves an audit record.",
			rule: manageUsers, body: SignInTokens{}, answer: SignInTokens{},
			serve: func(c *call) error {
				var in SignInTokens
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.SetSignInTokens(in.State))
			},
		},
	}
}

func userOf(u *accounts.Entry) User {
	return User{
		ID: u.ID, Name: u.Name, DisplayName: text(u.DisplayName), Kind: string(u.Kind), Provider: text(u.Provider), State: string(u.State), Roles: array(u.Roles),
		Limits: limitsOf(&u.Limits), SecondFactor: u.TOTP != nil, SetupPending: u.Pending != "", LockedUntil: u.LockedUntil, LastSignInAt: u.LastSignInAt, CreatedAt: u.CreatedAt, Version: u.Version,
	}
}

// Users returns every account.
func (c *Caller) Users() *Users {
	out := &Users{Users: []User{}}
	for _, u := range c.s.o.Accounts.Users() {
		out.Users = append(out.Users, userOf(&u))
	}
	return out
}

// User returns one account.
func (c *Caller) User(id string) (*User, error) {
	u, err := c.s.o.Accounts.User(id)
	if err != nil {
		return nil, err
	}
	return new(userOf(&u)), nil
}

// CreateUser makes a local account.
func (c *Caller) CreateUser(r UserRequest) (*CreatedUser, error) {
	v := accounts.UserValues{Name: r.Name, DisplayName: r.DisplayName, Roles: r.Roles, Limits: r.Limits.stored()}
	u, password, err := c.s.o.Accounts.CreateUser(c.ctx, c.by(), v, c.s.o.Admin.RecordUser(c.actor(), admin.ActionUserCreate))
	if err != nil {
		return nil, err
	}
	return newUser(&u, password, nil), nil
}

func newUser(u *accounts.Entry, password string, ended map[string]int) *CreatedUser {
	out := &CreatedUser{User: userOf(u), OneTimePassword: password, Ended: endedOf(ended)}
	if u.PasswordUntil != nil {
		out.PasswordUntil = *u.PasswordUntil
	}
	return out
}

func (c *Caller) changed(id string, ended map[string]int, err error) (*ChangedUser, error) {
	if err != nil {
		return nil, err
	}
	u, err := c.User(id)
	if err != nil {
		return nil, err
	}
	return &ChangedUser{*u, endedOf(ended)}, nil
}

// ChangeUser changes an account.
func (c *Caller) ChangeUser(id string, r UserChange) (*ChangedUser, error) {
	v := accounts.UserValues{Name: r.Name, DisplayName: r.DisplayName, Roles: r.Roles, Limits: r.Limits.stored()}
	_, ended, err := c.s.o.Accounts.ChangeUser(c.by(), id, r.Version, v, accounts.State(r.State), c.s.o.Admin.RecordUser(c.actor(), admin.ActionUserChange))
	return c.changed(id, ended, err)
}

// SetUserState disables or enables an account, and changes nothing else.
func (c *Caller) SetUserState(id string, active bool) (*ChangedUser, error) {
	to, action := accounts.Disabled, admin.ActionUserDisable
	if active {
		to, action = accounts.Active, admin.ActionUserEnable
	}
	_, ended, err := c.s.o.Accounts.SetState(c.by(), id, to, c.s.o.Admin.RecordUser(c.actor(), action))
	return c.changed(id, ended, err)
}

// DeleteUser deletes a disabled account.
func (c *Caller) DeleteUser(id string) (*ChangedUser, error) {
	u, err := c.User(id)
	if err != nil {
		return nil, err
	}
	ended, err := c.s.o.Accounts.DeleteUser(id, c.s.o.Admin.RecordUser(c.actor(), admin.ActionUserDelete))
	if err != nil {
		return nil, err
	}
	out := &ChangedUser{*u, endedOf(ended)}
	out.Ended.PassedOn = c.s.o.Saved.Pass(access.Ref{Kind: access.KindUser, ID: id}, c.who)
	// They do nothing any more without the account: what is left is to say so.
	if out.Ended.Tokens, err = c.s.o.Admin.RevokeAPITokens(c.by(), id); err != nil {
		c.s.o.Log.Error("the tokens of a deleted account are not revoked: they stay without effect", "user_id", id, "error", err)
	}
	return out, nil
}

// ResetPassword gives an account a one-time password.
func (c *Caller) ResetPassword(id string) (*CreatedUser, error) {
	password, ended, err := c.s.o.Accounts.ResetPassword(c.ctx, c.by(), id, c.s.o.Admin.RecordUser(c.actor(), admin.ActionUserPassword))
	if err != nil {
		return nil, err
	}
	u, err := c.s.o.Accounts.User(id)
	if err != nil {
		return nil, err
	}
	return newUser(&u, password, ended), nil
}

// RemoveSecondFactor removes the second factor of an account.
func (c *Caller) RemoveSecondFactor(id string) (*ChangedUser, error) {
	ended, err := c.s.o.Accounts.RemoveFactor(c.by(), id, c.s.o.Admin.RecordUser(c.actor(), admin.ActionUserSecondFactor))
	return c.changed(id, ended, err)
}

// UnlockUser ends the wait of an account.
func (c *Caller) UnlockUser(id string) (*ChangedUser, error) {
	_, err := c.s.o.Accounts.Unlock(id, c.s.o.Admin.RecordUser(c.actor(), admin.ActionUserUnlock))
	return c.changed(id, nil, err)
}

// UserSessions returns the open sessions of an account.
func (c *Caller) UserSessions(id string) *Sessions {
	return c.sessionsOf(access.Ref{Kind: access.KindUser, ID: id})
}

// EndSessions ends the sessions of an account.
func (c *Caller) EndSessions(id string) (*ChangedUser, error) {
	if _, err := c.User(id); err != nil {
		return nil, err
	}
	if err := c.s.o.Admin.Record(c.actor(), admin.ActionUserSessionsEnd, id); err != nil {
		return nil, err
	}
	n := 0
	if c.s.o.Sessions != nil {
		n = c.s.o.Sessions.EndAll(access.Ref{Kind: access.KindUser, ID: id}, "", session.Ended)
	}
	return c.changed(id, map[string]int{access.EndedSessions: n}, nil)
}

// SignInTokens returns what a token opens in the web interface.
func (c *Caller) SignInTokens() *SignInTokens {
	return &SignInTokens{State: string(c.s.o.Accounts.TokenSignIn())}
}

// SetSignInTokens changes it.
func (c *Caller) SetSignInTokens(to string) (*SignInTokens, error) {
	if err := c.s.o.Accounts.SetTokenSignIn(accounts.TokenSignIn(to), c.s.o.Admin.RecordSignInTokens(c.actor())); err != nil {
		return nil, err
	}
	return c.SignInTokens(), nil
}
