// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Administrator does the audited actions on nodes, and records the changes of
// the definitions (admin.Server).
type Administrator interface {
	CreateToken(by state.Actor, node string, ttl time.Duration, address string) (*admin.TokenReply, error)
	RevokeNode(by state.Actor, node string) (*admin.RevokeReply, error)
	RecordDefinitions(by state.Actor, action string, before, after *definitions.Document) error
	RecordSuppression(by state.Actor, action string, x *definitions.Suppression) error
	// Of accounts (008).
	Record(by state.Actor, action, target string, changes ...string) error
	RecordUser(by state.Actor, action string) accounts.Recorder
	RecordRole(by state.Actor, action string) func(accounts.ChangedRole) error
	RecordSignInTokens(by state.Actor) func(before, after accounts.TokenSignIn) error
	RecordMapping(by state.Actor, action string) accounts.MappingRecorder
	// Of API tokens with an owner (008).
	CreateAPIToken(by accounts.By, n access.NewToken) (access.Token, string, error)
	RenewAPIToken(by accounts.By, id string, ttl time.Duration) (access.Token, string, map[string]int, error)
	RevokeAPIToken(by accounts.By, id string) (access.Token, map[string]int, error)
	RevokeAPITokens(by accounts.By, owner string) (int, error)
	SetAPITokenOwner(by accounts.By, id, owner string) (access.Token, map[string]int, error)
	APIToken(t *access.Token) admin.APIToken
	APITokens(owner *string) []admin.APIToken
	RecordReview(by state.Actor, l *correlation.Link, before correlation.State, failed error) error
}

// Nodes is the answer of GET /nodes.
type Nodes struct {
	Nodes []Node `json:"nodes"`
}

// Node is an agent or a HEP source.
type Node struct {
	ID                   string            `json:"id"`
	Kind                 nodes.Kind        `json:"kind"`
	Auth                 nodes.Auth        `json:"auth"`
	SourceName           *string           `json:"source_name"` // of a HEP source
	Connection           nodes.Connection  `json:"connection"`
	ProtocolVersion      *uint32           `json:"protocol_version"` // of the session of an agent
	LastDataAt           *time.Time        `json:"last_data_at"`
	Clock                *Correction       `json:"clock"`
	Drops                map[string]uint64 `json:"drops"` // packets and records that the node dropped, by reason
	CertificateExpiresAt *time.Time        `json:"certificate_expires_at"`
	RevokedAt            *time.Time        `json:"revoked_at"`
}

// EnrollmentRequest is the body of POST /enrollment-tokens.
type EnrollmentRequest struct {
	Node    string `json:"node"`    // only this name can use it; any when empty
	TTL     string `json:"ttl"`     // such as 24h; agents.token_ttl when empty
	Address string `json:"address"` // of the collector, as host:port
}

// EnrollmentToken is its answer. The token is shown this once.
type EnrollmentToken struct {
	Token     string    `json:"token"`    // for `aztarn agent enroll`; shown this once
	TokenID   string    `json:"token_id"` // names the token in the audit
	Node      *string   `json:"node"`     // the only name that can use it; null when any can
	Address   string    `json:"address"`
	ExpiresAt time.Time `json:"expires_at"`
}

// RevokedNode is the answer of POST /nodes/{id}/revoke.
type RevokedNode struct {
	Node       string    `json:"node"`
	RevokedAt  time.Time `json:"revoked_at"`
	AlertRules []string  `json:"alert_rules"` // names of the alert rules that are limited to it
}

func nodeEndpoints() []endpoint {
	manage := access.Rule{Permission: access.ManageNodes, Whole: true}
	return []endpoint{
		{
			method: http.MethodGet, path: "/nodes", doc: "The nodes, with their connection and clock.",
			rule: access.Rule{Permission: access.ViewCalls}, answer: Nodes{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.Nodes()) },
		},
		{
			method: http.MethodPost, path: "/enrollment-tokens", doc: "Creates a token with which one agent can enroll. It leaves an audit record.",
			rule: manage, body: EnrollmentRequest{}, answer: EnrollmentToken{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var r EnrollmentRequest
				if err := c.body(&r); err != nil {
					return err
				}
				return reply(c, http.StatusCreated)(c.CreateEnrollmentToken(r))
			},
		},
		{
			method: http.MethodPost, path: "/nodes/{id}/revoke", doc: "Revokes a node and ends its session. It leaves an audit record.",
			rule: manage, answer: RevokedNode{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.RevokeNode(c.vars["id"])) },
		},
	}
}

func node(n *nodes.Status) Node {
	out := Node{ID: n.ID, Kind: n.Kind, Auth: n.Auth, SourceName: text(n.SourceName), Connection: n.Connection, Drops: counts(n.Drops)}
	if n.ProtocolVersion != 0 {
		out.ProtocolVersion = &n.ProtocolVersion
	}
	if !n.LastDataAt.IsZero() {
		out.LastDataAt = new(n.LastDataAt.UTC())
	}
	if c := n.Clock; c != nil {
		out.Clock = &Correction{Node: n.ID, OffsetNS: c.OffsetNS, Source: text(c.Source), Confidence: c.Confidence, EstimatedAgainst: text(c.EstimatedAgainst)}
	}
	if n.Cert != nil {
		out.CertificateExpiresAt = new(n.Cert.NotAfter.UTC())
	}
	if n.Revoked != nil {
		out.RevokedAt = new(n.Revoked.At.UTC())
	}
	return out
}
