// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/conf"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// APITokens is the answer of GET /tokens and GET /me/tokens.
type APITokens struct {
	Tokens []APIToken `json:"tokens"` // the oldest first, those that ended in the last 90 days among them
}

// APIToken is a token of the API, without its secret.
type APIToken struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Owner       *TokenOwner         `json:"owner"` // null for one of a program
	State       string              `json:"state"` // `valid`, `expired` or `revoked`
	Permissions []access.Permission `json:"permissions"`
	Limits      Limits              `json:"limits"`
	Effective   *Effective          `json:"effective"` // what it can do now; null when nothing
	Stopped     *string             `json:"stopped"`   // why it is valid and does nothing for now: `owner_disabled`, `owner_setup_pending`, `owner_unconfirmed`, `owner_deleted` or `accounts_unreadable`
	StopsAt     *time.Time          `json:"stops_at"`  // when the provider has to have confirmed the groups of its owner again
	CreatedAt   time.Time           `json:"created_at"`
	CreatedBy   string              `json:"created_by"`
	ExpiresAt   time.Time           `json:"expires_at"`
	RenewedAt   *time.Time          `json:"renewed_at"`
	RevokedAt   *time.Time          `json:"revoked_at"`
	LastUsedAt  *time.Time          `json:"last_used_at"`
}

// TokenOwner is the person to whom a token belongs.
type TokenOwner struct {
	ID   string  `json:"id"`
	Name *string `json:"name"` // null when the account does not exist any more
}

// Effective is what a token and its owner can do both.
type Effective struct {
	Permissions []access.Permission `json:"permissions"`
	Limits      []Limits            `json:"limits"` // each one has to allow what is seen; empty for everything
}

// OwnTokenRequest is the body of POST /me/tokens.
type OwnTokenRequest struct {
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"` // `calls.view` when empty
	Limits      Limits   `json:"limits"`      // besides those of its owner
	TTL         string   `json:"ttl"`         // such as 30d, from 1h to 365d; 90d when empty
}

// TokenRequest is the body of POST /tokens.
type TokenRequest struct {
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"` // `calls.view` when empty
	Limits      Limits   `json:"limits"`
	TTL         string   `json:"ttl"`   // such as 30d, from 1h to 365d; 90d when empty
	Owner       *string  `json:"owner"` // ID of an account; null for a program
}

// RenewRequest is the body of the renewal of a token.
type RenewRequest struct {
	TTL string `json:"ttl"` // from now, such as 30d; 90d when empty
}

// OwnerRequest is the body of PUT /tokens/{id}/owner.
type OwnerRequest struct {
	User *string `json:"user"` // ID of an account; null for a program
}

// CreatedToken is the answer to a new token or secret. The token is shown
// this once.
type CreatedToken struct {
	Token    string   `json:"token"`
	APIToken APIToken `json:"api_token"`
	Ended    Ended    `json:"ended"` // by the previous secret
}

// ChangedToken is the answer to a change of a token.
type ChangedToken struct {
	APIToken APIToken `json:"api_token"`
	Ended    Ended    `json:"ended"`
}

func tokenEndpoints() []endpoint {
	reads, person := access.Rule{Person: true, Reads: true}, access.Rule{Person: true}
	return []endpoint{
		{
			method: http.MethodGet, path: "/me/tokens", doc: "The tokens of the person who asks. A token with an owner can read them too.",
			rule: reads, answer: APITokens{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.MyTokens()) },
		},
		{
			method: http.MethodPost, path: "/me/tokens", doc: "Creates a token of the person who asks, with permissions that they have. It never does more than they can at that moment. It leaves an audit record.",
			rule: person, body: OwnTokenRequest{}, answer: CreatedToken{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var in OwnTokenRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusCreated)(c.CreateMyToken(in))
			},
		},
		{
			method: http.MethodPost, path: "/me/tokens/{id}/renew", doc: "Gives an own token another secret and expiry. The previous secret ends at once. It leaves an audit record.",
			rule: person, body: RenewRequest{}, answer: CreatedToken{},
			serve: func(c *call) error {
				var in RenewRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.RenewMyToken(c.vars["id"], in.TTL))
			},
		},
		{
			method: http.MethodDelete, path: "/me/tokens/{id}", doc: "Revokes an own token, which cannot be undone. It leaves an audit record.",
			rule: person, answer: ChangedToken{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.RevokeMyToken(c.vars["id"])) },
		},
		{
			method: http.MethodGet, path: "/tokens", doc: "The tokens of everybody, and those of programs, without an owner.",
			rule: manageUsers, answer: APITokens{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.Tokens()) },
		},
		{
			method: http.MethodPost, path: "/tokens", doc: "Creates a token for a program or for a person, with permissions that who asks has. A token cannot create one for its own owner. It leaves an audit record.",
			rule: manageUsers, body: TokenRequest{}, answer: CreatedToken{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var in TokenRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusCreated)(c.CreateToken(in))
			},
		},
		{
			method: http.MethodPut, path: "/tokens/{id}/owner", doc: "Gives a token to a person, or to nobody. It can do what both can, from the next request on; its saved searches and preferences pass to the person. It leaves an audit record.",
			rule: manageUsers, body: OwnerRequest{}, answer: ChangedToken{},
			serve: func(c *call) error {
				var in OwnerRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.SetTokenOwner(c.vars["id"], deref(in.User)))
			},
		},
		{
			method: http.MethodPost, path: "/tokens/{id}/renew", doc: "Gives a token another secret and expiry. The previous secret ends at once. It leaves an audit record.",
			rule: manageUsers, body: RenewRequest{}, answer: CreatedToken{},
			serve: func(c *call) error {
				var in RenewRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.RenewToken(c.vars["id"], in.TTL))
			},
		},
		{
			method: http.MethodDelete, path: "/tokens/{id}", doc: "Revokes a token, which cannot be undone. It leaves an audit record.",
			rule: manageUsers, answer: ChangedToken{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.RevokeToken(c.vars["id"])) },
		},
	}
}

// allLimits are the limits of a scope, which have to allow all of them.
func allLimits(s access.Scope) []Limits {
	out := []Limits{}
	for _, l := range s.Limits() {
		out = append(out, Limits{array(l.Tenants), array(l.Trunks), array(l.Nodes)})
	}
	return out
}

func apiToken(t *admin.APIToken) APIToken {
	out := APIToken{
		ID: t.ID, Name: t.Name, State: string(t.State), Permissions: array(t.Permissions), Limits: Limits{array(t.Tenants), array(t.Trunks), array(t.Nodes)}, Stopped: text(t.Stopped), StopsAt: t.StopsAt,
		CreatedAt: t.CreatedAt, CreatedBy: t.CreatedBy, ExpiresAt: t.ExpiresAt, RenewedAt: t.RenewedAt, RevokedAt: t.RevokedAt, LastUsedAt: t.LastUsedAt,
	}
	if t.Owner != nil {
		out.Owner = &TokenOwner{t.Owner.ID, text(t.Owner.Name)}
	}
	if t.Effective != nil {
		out.Effective = &Effective{array(t.Effective.Permissions), allLimits(t.Effective.Scope)}
	}
	return out
}

func apiTokens(list []admin.APIToken) *APITokens {
	out := &APITokens{Tokens: []APIToken{}}
	for i := range list {
		out.Tokens = append(out.Tokens, apiToken(&list[i]))
	}
	return out
}

// ofTokens tells what went wrong as a request is answered, not a command.
func ofTokens(err error) error {
	e, ok := errors.AsType[*errcode.Error](err)
	switch {
	case !ok:
	case e.Code == errcode.APITokenUnknown:
		return errcode.New(errcode.APINotFound)
	case e.Code == errcode.CollectorAdminBadRequest:
		return errcode.New(errcode.APIRequestInvalid, e.Args...)
	}
	return err
}

func lifetime(ttl string) (time.Duration, error) {
	if ttl == "" {
		return 0, nil
	}
	d, err := conf.ParseDuration(ttl)
	if err != nil || d <= 0 {
		return 0, invalid("ttl is not a time such as 30d")
	}
	return d, nil
}

func (c *Caller) createToken(owner, name string, permissions []string, l Limits, ttl string) (*CreatedToken, error) {
	n := access.NewToken{Name: name, Owner: owner, Tenants: l.Tenants, Trunks: l.Trunks, Nodes: l.Nodes}
	for _, p := range permissions {
		n.Permissions = append(n.Permissions, access.Permission(p))
	}
	var err error
	if n.TTL, err = lifetime(ttl); err != nil {
		return nil, err
	}
	t, text, err := c.s.o.Admin.CreateAPIToken(c.by(), n)
	if err != nil {
		return nil, ofTokens(err)
	}
	return &CreatedToken{Token: text, APIToken: c.token(&t)}, nil
}

func (c *Caller) token(t *access.Token) APIToken {
	x := c.s.o.Admin.APIToken(t)
	return apiToken(&x)
}

func (c *Caller) renewToken(id, ttl string) (*CreatedToken, error) {
	d, err := lifetime(ttl)
	if err != nil {
		return nil, err
	}
	t, text, ended, err := c.s.o.Admin.RenewAPIToken(c.by(), id, d)
	if err != nil {
		return nil, ofTokens(err)
	}
	return &CreatedToken{text, c.token(&t), endedOf(ended)}, nil
}

func (c *Caller) changedToken(t access.Token, ended map[string]int, err error) (*ChangedToken, error) {
	if err != nil {
		return nil, ofTokens(err)
	}
	return &ChangedToken{c.token(&t), endedOf(ended)}, nil
}

// MyTokens returns the own tokens, also through one of them.
func (c *Caller) MyTokens() *APITokens {
	holder, _ := c.who.Holder()
	return apiTokens(c.s.o.Admin.APITokens(&holder.ID))
}

// mine refuses the token of somebody else as one that does not exist.
func (c *Caller) mine(id string) error {
	if !slices.ContainsFunc(c.MyTokens().Tokens, func(t APIToken) bool { return t.ID == id }) {
		return errcode.New(errcode.APINotFound)
	}
	return nil
}

// CreateMyToken makes a token of who asks.
func (c *Caller) CreateMyToken(r OwnTokenRequest) (*CreatedToken, error) {
	return c.createToken(c.who.ID, r.Name, r.Permissions, r.Limits, r.TTL)
}

// RenewMyToken gives an own token another secret.
func (c *Caller) RenewMyToken(id, ttl string) (*CreatedToken, error) {
	if err := c.mine(id); err != nil {
		return nil, err
	}
	return c.renewToken(id, ttl)
}

// RevokeMyToken ends an own token.
func (c *Caller) RevokeMyToken(id string) (*ChangedToken, error) {
	if err := c.mine(id); err != nil {
		return nil, err
	}
	return c.RevokeToken(id)
}

// Tokens returns those of everybody.
func (c *Caller) Tokens() *APITokens { return apiTokens(c.s.o.Admin.APITokens(nil)) }

// TokensOf returns those of an account.
func (c *Caller) TokensOf(user string) *APITokens { return apiTokens(c.s.o.Admin.APITokens(&user)) }

// Token returns one of anybody.
func (c *Caller) Token(id string) (*APIToken, error) {
	for _, t := range c.Tokens().Tokens {
		if t.ID == id {
			return &t, nil
		}
	}
	return nil, errcode.New(errcode.APINotFound)
}

// CreateToken makes a token for a program or a person.
func (c *Caller) CreateToken(r TokenRequest) (*CreatedToken, error) {
	return c.createToken(deref(r.Owner), r.Name, r.Permissions, r.Limits, r.TTL)
}

// RenewToken gives a token of anybody another secret.
func (c *Caller) RenewToken(id, ttl string) (*CreatedToken, error) { return c.renewToken(id, ttl) }

// SetTokenOwner gives a token to a person, or to nobody.
func (c *Caller) SetTokenOwner(id, owner string) (*ChangedToken, error) {
	return c.changedToken(c.s.o.Admin.SetAPITokenOwner(c.by(), id, owner))
}

// RevokeToken ends a token of anybody.
func (c *Caller) RevokeToken(id string) (*ChangedToken, error) {
	return c.changedToken(c.s.o.Admin.RevokeAPIToken(c.by(), id))
}
