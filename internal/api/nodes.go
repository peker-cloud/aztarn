// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"errors"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/conf"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Administrator does the audited actions on nodes (admin.Server).
type Administrator interface {
	CreateToken(by state.Actor, node string, ttl time.Duration, address string) (*admin.TokenReply, error)
	RevokeNode(by state.Actor, node string) (*admin.RevokeReply, error)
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
	Node      string    `json:"node"`
	RevokedAt time.Time `json:"revoked_at"`
}

func nodeEndpoints(o *Options) []endpoint {
	manage := access.Rule{Permission: access.ManageNodes, Whole: true}
	return []endpoint{
		{
			method: http.MethodGet, path: "/nodes", doc: "The nodes, with their connection and clock.",
			rule: access.Rule{Permission: access.ViewCalls}, answer: Nodes{},
			serve: func(c *call) error {
				out := Nodes{Nodes: []Node{}}
				for _, n := range o.Nodes.List() {
					if c.scope.AllowsNode(n.ID) {
						out.Nodes = append(out.Nodes, node(&n))
					}
				}
				slices.SortFunc(out.Nodes, func(a, b Node) int { return cmp.Compare(a.ID, b.ID) })
				return c.answer(http.StatusOK, &out)
			},
		},
		{
			method: http.MethodPost, path: "/enrollment-tokens", doc: "Creates a token with which one agent can enroll. It leaves an audit record.",
			rule: manage, body: EnrollmentRequest{}, answer: EnrollmentToken{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var r EnrollmentRequest
				if err := c.body(&r); err != nil {
					return err
				}
				var ttl time.Duration
				if r.TTL != "" {
					var err error
					if ttl, err = conf.ParseDuration(r.TTL); err != nil {
						return invalid("ttl: " + err.Error())
					}
					if ttl < state.MinTokenTTL || ttl > state.MaxTokenTTL {
						return invalid(state.ErrTokenTTL.Error())
					}
				}
				if r.Node != "" && !state.ValidNodeID(r.Node) {
					return invalid("node is not a name of a-z, 0-9 and -")
				}
				if r.Address != "" {
					if _, _, err := net.SplitHostPort(r.Address); err != nil {
						return invalid("address is not host:port")
					}
				}
				t, err := o.Admin.CreateToken(c.actor(), r.Node, ttl, r.Address)
				if err != nil {
					return err
				}
				return c.answer(http.StatusCreated, &EnrollmentToken{t.Token, t.TokenID, text(t.Node), t.Address, t.ExpiresAt.UTC()})
			},
		},
		{
			method: http.MethodPost, path: "/nodes/{id}/revoke", doc: "Revokes a node and ends its session. It leaves an audit record.",
			rule: manage, answer: RevokedNode{},
			serve: func(c *call) error {
				r, err := o.Admin.RevokeNode(c.actor(), c.vars["id"])
				if errcode.Is(err, errcode.CollectorNodeUnknown) {
					return errors.Join(errcode.New(errcode.APINotFound), err)
				}
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, &RevokedNode{r.Node, r.RevokedAt.UTC()})
			},
		},
	}
}

// actor is who asked, for the audit.
func (c *call) actor() state.Actor { return state.Actor{User: c.who.Name, APIToken: c.who.ID} }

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
