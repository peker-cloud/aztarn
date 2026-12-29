// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/conf"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Commands of API tokens (spec 004 contracts/cli.md).
const (
	CmdAPITokenCreate      = "api_token_create"
	CmdAPITokenList        = "api_token_list"
	CmdAPITokenRevoke      = "api_token_revoke"
	CmdAPITokenRenew       = "api_token_renew"           // spec 005
	CmdAPITokenPermissions = "api_token_set_permissions" // spec 006
	CmdAPITokenOwner       = "api_token_set_owner"       // spec 008
)

// APIToken is one API token in a reply.
type APIToken struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Permissions []access.Permission `json:"permissions"`
	Tenants     []string            `json:"tenants"` // with trunks and nodes, what it is limited to; everything when all are empty
	Trunks      []string            `json:"trunks"`
	Nodes       []string            `json:"nodes"`
	CreatedAt   time.Time           `json:"created_at"`
	CreatedBy   string              `json:"created_by"`
	ExpiresAt   time.Time           `json:"expires_at"`
	LastUsedAt  *time.Time          `json:"last_used_at"`
	State       access.TokenState   `json:"state"`
	RevokedAt   *time.Time          `json:"revoked_at"`
	RenewedAt   *time.Time          `json:"renewed_at"`
	ExpiresSoon bool                `json:"expires_soon"` // valid, for access.TokenNotice or less
	// Owner is the person to whom it belongs; nil for one of a program.
	Owner *TokenOwner `json:"owner"`
	// Effective is what it can do now, with its owner: nil when nothing.
	Effective *access.Identity `json:"-"`
	Stopped   string           `json:"stopped,omitempty"`  // why it is valid and does nothing (access.Owner)
	StopsAt   *time.Time       `json:"stops_at,omitempty"` // when the groups of its owner have to be confirmed
}

// TokenOwner is an account that has a token.
type TokenOwner struct {
	ID   string `json:"id"`
	Name string `json:"name"` // empty when the account does not exist any more
}

// APITokenOwnerReply answers api_token_set_owner. Ended counts what went
// beyond the rights of the new owner, by kind.
type APITokenOwnerReply struct {
	V int `json:"v"`
	APIToken
	Ended map[string]int `json:"ended"`
}

// APITokenReply answers api_token_create. The token is shown once and never
// stored.
type APITokenReply struct {
	V     int    `json:"v"`
	Token string `json:"token"`
	APIToken
	NotEnrolled []string `json:"nodes_not_enrolled"`
}

// APITokensReply answers api_token_list.
type APITokensReply struct {
	V      int        `json:"v"`
	Tokens []APIToken `json:"tokens"`
}

// APITokenRevokeReply answers api_token_revoke. Ended counts what the token
// left running, by kind.
type APITokenRevokeReply struct {
	V int `json:"v"`
	APIToken
	Ended map[string]int `json:"ended"`
}

// APITokenRenewReply answers api_token_renew: another secret for the same
// token, shown once. Ended counts what the previous one left running.
type APITokenRenewReply struct {
	V     int    `json:"v"`
	Token string `json:"token"`
	APIToken
	Ended map[string]int `json:"ended"`
}

// APITokenPermissionsReply answers api_token_set_permissions. Ended counts
// what needed a permission that is gone, by kind.
type APITokenPermissionsReply struct {
	V int `json:"v"`
	APIToken
	Before []access.Permission `json:"permissions_before"`
	Ended  map[string]int      `json:"ended"`
}

func (s *Server) apiToken(t *access.Token) APIToken {
	now := s.d.Clock.Now()
	out := APIToken{
		ID: t.ID, Name: t.Name, Permissions: t.Permissions, Tenants: append([]string{}, t.Tenants...), Trunks: append([]string{}, t.Trunks...), Nodes: append([]string{}, t.Nodes...), CreatedAt: t.CreatedAt, CreatedBy: t.CreatedBy.User,
		ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt, State: t.State(now),
		RenewedAt: t.RenewedAt, ExpiresSoon: t.State(now) == access.TokenValid && t.ExpiresAt.Sub(now) <= access.TokenNotice,
	}
	if t.Revoked != nil {
		out.RevokedAt = &t.Revoked.At
	}
	if t.Owner != "" {
		out.Owner = &TokenOwner{t.Owner, s.ownerName(t.Owner)}
	}
	who, owner := s.d.APITokens.Now(t.ID)
	out.Effective, out.Stopped, out.StopsAt = who, owner.Stopped, owner.StopsAt
	return out
}

func (s *Server) ownerName(id string) string {
	if s.d.Accounts != nil {
		if u, err := s.d.Accounts.User(id); err == nil {
			return u.Name
		}
	}
	return ""
}

func audited(t *access.Token) *AuditedToken {
	return &AuditedToken{Name: t.Name, Permissions: t.Permissions, Tenants: t.Tenants, Trunks: t.Trunks, Nodes: append([]string{}, t.Nodes...), ExpiresAt: t.ExpiresAt, Owner: t.Owner}
}

// auditToken returns the step that records an action before it is done.
func (s *Server) auditToken(by state.Actor, action string) func(access.Token) error {
	return func(t access.Token) error {
		return s.d.Audit.Write(Record{At: s.d.Clock.Now(), Actor: by, Action: action, Target: t.ID, Result: ResultOK, APIToken: audited(&t)})
	}
}

// CreateAPIToken makes a token, of a person or of nobody. Nobody gives a
// permission that they do not have, or a limit that they cannot see (008
// FR-019).
func (s *Server) CreateAPIToken(by accounts.By, n access.NewToken) (access.Token, string, error) {
	if err := s.mayToken(by, n.Owner, n.Permissions); err != nil {
		return access.Token{}, "", err
	}
	if len(n.Tenants)+len(n.Trunks)+len(n.Nodes) > 0 {
		if i := slices.IndexFunc(n.Permissions, access.OfInstallation); i >= 0 {
			return access.Token{}, "", errcode.New(errcode.PermissionWithLimit, string(n.Permissions[i]))
		}
	}
	if by.Who != nil {
		for _, x := range []struct {
			names []string
			sees  func(string) bool
		}{{n.Tenants, by.Who.Scope.SeesTenant}, {n.Trunks, by.Who.Scope.SeesTrunk}, {n.Nodes, by.Who.Scope.SeesNode}} {
			if i := slices.IndexFunc(x.names, func(name string) bool { return !x.sees(name) }); i >= 0 {
				return access.Token{}, "", errcode.New(errcode.BeyondOwnRights, x.names[i])
			}
		}
	}
	if err := s.isOwner(n.Owner); err != nil {
		return access.Token{}, "", err
	}
	n.By = by.Actor
	t, text, err := s.d.APITokens.Create(n, s.auditToken(by.Actor, ActionAPITokenCreate))
	if err == nil {
		s.d.Log.Info("API token created", "token_id", t.ID, "expires_at", t.ExpiresAt, "actor", by.Actor.User)
	}
	return t, text, err
}

// mayToken refuses to give a token more than who acts has. A token does not
// obtain another one for its own owner, whatever it can do.
func (s *Server) mayToken(by accounts.By, owner string, permissions []access.Permission) error {
	if ofItsOwner(by, owner) {
		return errcode.New(errcode.NeedsPerson)
	}
	return by.May(permissions)
}

// ofItsOwner tells whether a token acts on what belongs to its own owner.
func ofItsOwner(by accounts.By, owner string) bool {
	return by.Who != nil && by.Who.Owner != nil && by.Who.Owner.ID == owner
}

func (s *Server) isOwner(id string) error {
	if id == "" {
		return nil
	}
	if _, err := s.d.Accounts.User(id); err != nil {
		return errcode.New(errcode.AccountUnknown, id)
	}
	return nil
}

// RenewAPIToken gives a token another secret. Its owner can always do it:
// what it can do does not become more than what they can.
func (s *Server) RenewAPIToken(by accounts.By, id string, ttl time.Duration) (access.Token, string, map[string]int, error) {
	t, err := s.d.APITokens.Get(id)
	if err != nil {
		return access.Token{}, "", nil, err
	}
	if by.Who == nil || by.Who.Kind != access.KindUser || by.Who.ID != t.Owner {
		if err := s.mayToken(by, t.Owner, t.Permissions); err != nil {
			return access.Token{}, "", nil, err
		}
	}
	t, text, ended, err := s.d.APITokens.Renew(id, ttl, by.Actor, s.auditToken(by.Actor, ActionAPITokenRenew))
	if err == nil {
		s.d.Log.Info("API token renewed", "token_id", t.ID, "expires_at", t.ExpiresAt, "actor", by.Actor.User)
	}
	return t, text, ended, err
}

// RevokeAPIToken ends a token.
func (s *Server) RevokeAPIToken(by accounts.By, id string) (access.Token, map[string]int, error) {
	t, ended, err := s.d.APITokens.Revoke(id, by.Actor, s.auditToken(by.Actor, ActionAPITokenRevoke))
	if err == nil {
		s.d.Log.Info("API token revoked", "token_id", t.ID, "actor", by.Actor.User)
	}
	return t, ended, err
}

// RevokeAPITokens ends those of an account that was deleted.
func (s *Server) RevokeAPITokens(by accounts.By, owner string) (int, error) {
	return s.d.APITokens.RevokeOf(owner, by.Actor, s.auditToken(by.Actor, ActionAPITokenRevoke))
}

// SetAPITokenOwner gives a token to an account, or to nobody.
func (s *Server) SetAPITokenOwner(by accounts.By, id, owner string) (access.Token, map[string]int, error) {
	t, err := s.d.APITokens.Get(id)
	if err != nil {
		return access.Token{}, nil, err
	}
	if ofItsOwner(by, t.Owner) || ofItsOwner(by, owner) {
		return access.Token{}, nil, errcode.New(errcode.NeedsPerson)
	}
	if err := by.May(t.Permissions); err != nil {
		return access.Token{}, nil, err
	}
	if err := s.isOwner(owner); err != nil {
		return access.Token{}, nil, err
	}
	name := func(id string) string {
		if id == "" {
			return "-"
		}
		return strings.TrimSpace(s.ownerName(id) + " (" + id + ")")
	}
	t, ended, err := s.d.APITokens.SetOwner(id, owner, func(before, after access.Token) error {
		return s.d.Audit.Write(Record{
			At: s.d.Clock.Now(), Actor: by.Actor, Action: ActionAPITokenOwner, Target: id, Result: ResultOK,
			Changes: []string{"owner: " + name(before.Owner) + " -> " + name(after.Owner)}, APIToken: audited(&after),
		})
	})
	if err == nil {
		s.d.Log.Info("API token has another owner", "token_id", id, "user_id", owner, "actor", by.Actor.User)
	}
	return t, ended, err
}

// APIToken describes a token, with what it can do now.
func (s *Server) APIToken(t *access.Token) APIToken { return s.apiToken(t) }

// APITokens returns the tokens of an account, or all of them when owner is
// nil, the oldest first.
func (s *Server) APITokens(owner *string) []APIToken {
	out := []APIToken{}
	for _, t := range s.d.APITokens.List(true) {
		if owner == nil || t.Owner == *owner {
			out = append(out, s.apiToken(&t))
		}
	}
	return out
}

// refusedToken records a refusal that has one of these codes.
func (s *Server) refusedToken(p Peer, cmd, id string, err error, codes ...errcode.Code) error {
	for _, c := range codes {
		if errcode.Is(err, c) {
			if aerr := s.audit(p, cmd, idOnly(id), c); aerr != nil {
				return aerr
			}
		}
	}
	return err
}

// named returns the ID of the account of --owner.
func (s *Server) named(owner string) (string, error) {
	if owner == "" {
		return "", nil
	}
	u, err := s.d.Accounts.Named(owner)
	if err != nil {
		return "", errcode.New(errcode.AccountUnknown, owner)
	}
	return u.ID, nil
}

func (s *Server) apiTokenOwner(p Peer, id, owner string) (any, error) {
	user, err := s.named(owner)
	if err == nil && user == "" {
		err = errcode.New(errcode.AccountUnknown, owner)
	}
	if err != nil {
		return nil, s.refusedToken(p, CmdAPITokenOwner, id, err, errcode.AccountUnknown)
	}
	t, ended, err := s.SetAPITokenOwner(accounts.By{Actor: p.actor()}, id, user)
	if err != nil {
		return nil, s.refusedToken(p, CmdAPITokenOwner, id, err, errcode.APITokenUnknown, errcode.APITokenNoRenewal, errcode.AccountsLimit)
	}
	return APITokenOwnerReply{V: Version, APIToken: s.apiToken(&t), Ended: ended}, nil
}

func (s *Server) apiTokenCreate(p Peer, req Request) (any, error) {
	n := access.NewToken{Name: req.Name, Tenants: req.Tenants, Trunks: req.Trunks, Nodes: req.Nodes}
	for _, v := range req.Permissions {
		n.Permissions = append(n.Permissions, access.Permission(v))
	}
	var err error
	if n.TTL, err = tokenTTL(req.TTL); err != nil {
		return nil, err
	}
	if n.Owner, err = s.named(req.Owner); err != nil {
		return nil, s.refusedToken(p, CmdAPITokenCreate, "", err, errcode.AccountUnknown)
	}
	t, text, err := s.CreateAPIToken(accounts.By{Actor: p.actor()}, n)
	if err != nil {
		return nil, s.refusedToken(p, CmdAPITokenCreate, "", err, errcode.APITokenLimit, errcode.AccountsLimit, errcode.PermissionWithLimit)
	}
	out := APITokenReply{V: Version, Token: text, APIToken: s.apiToken(&t), NotEnrolled: []string{}}
	for _, node := range t.Nodes {
		if _, ok := s.d.Nodes.Get(node); !ok {
			out.NotEnrolled = append(out.NotEnrolled, node)
		}
	}
	return out, nil
}

// tokenTTL reads --ttl; 0 when it is absent, for the default.
func tokenTTL(text string) (time.Duration, error) {
	if text == "" {
		return 0, nil
	}
	d, err := conf.ParseDuration(text)
	if err != nil {
		return 0, errcode.New(errcode.CollectorAdminBadRequest, "--ttl: "+err.Error())
	}
	if d == 0 { // which is not the default here
		d = -1
	}
	return d, nil
}

func (s *Server) apiTokenRenew(p Peer, req Request) (any, error) {
	ttl, err := tokenTTL(req.TTL)
	if err != nil {
		return nil, err
	}
	t, text, ended, err := s.RenewAPIToken(accounts.By{Actor: p.actor()}, req.ID, ttl)
	if err != nil {
		return nil, s.refusedToken(p, CmdAPITokenRenew, req.ID, err, errcode.APITokenLimit, errcode.AccountsLimit, errcode.APITokenUnknown, errcode.APITokenNoRenewal)
	}
	return APITokenRenewReply{V: Version, Token: text, APIToken: s.apiToken(&t), Ended: ended}, nil
}

func (s *Server) apiTokenPermissions(p Peer, req Request) (any, error) {
	list := make([]access.Permission, len(req.Permissions))
	for i, v := range req.Permissions {
		list[i] = access.Permission(v)
	}
	before, after, ended, err := s.d.APITokens.SetPermissions(req.ID, list, func(before, after access.Token) error {
		// A token from before 008 keeps what it has, and gets no more of it.
		if len(after.Tenants)+len(after.Trunks)+len(after.Nodes) > 0 {
			for _, x := range after.Permissions {
				if access.OfInstallation(x) && !slices.Contains(before.Permissions, x) {
					return errcode.New(errcode.PermissionWithLimit, string(x))
				}
			}
		}
		a := audited(&after)
		a.Before = before.Permissions
		return s.d.Audit.Write(Record{At: s.d.Clock.Now(), Actor: p.actor(), Action: ActionAPITokenPermissions, Target: after.ID, Result: ResultOK, APIToken: a})
	})
	if err != nil {
		return nil, s.refusedToken(p, CmdAPITokenPermissions, req.ID, err, errcode.APITokenUnknown, errcode.APITokenNoRenewal, errcode.PermissionWithLimit)
	}
	s.d.Log.Info("API token permissions changed", "token_id", after.ID, "permissions", after.Permissions, "actor", p.User)
	return APITokenPermissionsReply{V: Version, APIToken: s.apiToken(&after), Before: before.Permissions, Ended: ended}, nil
}

func (s *Server) apiTokenList(all bool) any {
	out := APITokensReply{V: Version, Tokens: []APIToken{}}
	for _, t := range s.d.APITokens.List(all) {
		out.Tokens = append(out.Tokens, s.apiToken(&t))
	}
	return out
}

func (s *Server) apiTokenRevoke(p Peer, id string) (any, error) {
	t, ended, err := s.RevokeAPIToken(accounts.By{Actor: p.actor()}, id)
	if err != nil {
		return nil, s.refusedToken(p, CmdAPITokenRevoke, id, err, errcode.APITokenUnknown)
	}
	if ended == nil {
		ended = map[string]int{}
	}
	return APITokenRevokeReply{V: Version, APIToken: s.apiToken(&t), Ended: ended}, nil
}

// idOnly returns what has the form of an ID, else nothing: somebody can have
// written the token itself, whose secret must not reach the audit.
func idOnly(id string) string {
	if b, err := hex.DecodeString(id); err != nil || len(b) != 8 {
		return ""
	}
	return id
}
