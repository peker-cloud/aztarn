// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"encoding/hex"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/conf"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Commands of API tokens (spec 004 contracts/cli.md).
const (
	CmdAPITokenCreate = "api_token_create"
	CmdAPITokenList   = "api_token_list"
	CmdAPITokenRevoke = "api_token_revoke"
)

// APIToken is one API token in a reply.
type APIToken struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Permissions []access.Permission `json:"permissions"`
	Nodes       []string            `json:"nodes"` // empty: every node
	CreatedAt   time.Time           `json:"created_at"`
	CreatedBy   string              `json:"created_by"`
	ExpiresAt   time.Time           `json:"expires_at"`
	LastUsedAt  *time.Time          `json:"last_used_at"`
	State       access.TokenState   `json:"state"`
	RevokedAt   *time.Time          `json:"revoked_at"`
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

func (s *Server) apiToken(t *access.Token) APIToken {
	out := APIToken{
		ID: t.ID, Name: t.Name, Permissions: t.Permissions, Nodes: append([]string{}, t.Nodes...), CreatedAt: t.CreatedAt, CreatedBy: t.CreatedBy.User,
		ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt, State: t.State(s.d.Clock.Now()),
	}
	if t.Revoked != nil {
		out.RevokedAt = &t.Revoked.At
	}
	return out
}

// auditToken returns the step that records an action before it is done.
func (s *Server) auditToken(p Peer, action string) func(access.Token) error {
	return func(t access.Token) error {
		return s.d.Audit.Write(Record{
			At: s.d.Clock.Now(), Actor: p.actor(), Action: action, Target: t.ID, Result: ResultOK,
			APIToken: &AuditedToken{Name: t.Name, Permissions: t.Permissions, Nodes: append([]string{}, t.Nodes...), ExpiresAt: t.ExpiresAt},
		})
	}
}

func (s *Server) apiTokenCreate(p Peer, req Request) (any, error) {
	n := access.NewToken{Name: req.Name, Nodes: req.Nodes, By: p.actor()}
	for _, v := range req.Permissions {
		n.Permissions = append(n.Permissions, access.Permission(v))
	}
	if req.TTL != "" {
		d, err := conf.ParseDuration(req.TTL)
		if err != nil {
			return nil, errcode.New(errcode.CollectorAdminBadRequest, "--ttl: "+err.Error())
		}
		if n.TTL = d; d == 0 { // 0 is not the default here
			n.TTL = -1
		}
	}
	t, text, err := s.d.APITokens.Create(n, s.auditToken(p, ActionAPITokenCreate))
	if err != nil {
		if errcode.Is(err, errcode.APITokenLimit) {
			if aerr := s.audit(p, CmdAPITokenCreate, "", errcode.APITokenLimit); aerr != nil {
				return nil, aerr
			}
		}
		return nil, err
	}
	out := APITokenReply{V: Version, Token: text, APIToken: s.apiToken(&t), NotEnrolled: []string{}}
	for _, node := range t.Nodes {
		if _, ok := s.d.Nodes.Get(node); !ok {
			out.NotEnrolled = append(out.NotEnrolled, node)
		}
	}
	s.d.Log.Info("API token created", "token_id", t.ID, "expires_at", t.ExpiresAt, "actor", p.User)
	return out, nil
}

func (s *Server) apiTokenList(all bool) any {
	out := APITokensReply{V: Version, Tokens: []APIToken{}}
	for _, t := range s.d.APITokens.List(all) {
		out.Tokens = append(out.Tokens, s.apiToken(&t))
	}
	return out
}

func (s *Server) apiTokenRevoke(p Peer, id string) (any, error) {
	t, ended, err := s.d.APITokens.Revoke(id, p.actor(), s.auditToken(p, ActionAPITokenRevoke))
	if err != nil {
		if errcode.Is(err, errcode.APITokenUnknown) {
			if aerr := s.audit(p, CmdAPITokenRevoke, idOnly(id), errcode.APITokenUnknown); aerr != nil {
				return nil, aerr
			}
		}
		return nil, err
	}
	if ended == nil {
		ended = map[string]int{}
	}
	s.d.Log.Info("API token revoked", "token_id", t.ID, "actor", p.User)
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
