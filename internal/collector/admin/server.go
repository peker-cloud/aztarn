// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/conf"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// Protocol limits (research R-16).
const (
	Version        = 1
	MaxRequest     = 64 << 10
	MaxDefinitions = 2 << 20 // of a request of root, which can have the definitions
	Timeout        = 5 * time.Second
	// LongTimeout is that of CmdStatisticsRecompute and CmdAlertTest.
	LongTimeout = time.Minute
)

// Commands.
const (
	CmdStatus      = "status"
	CmdDiag        = "diag"
	CmdTokenCreate = "token_create"
	CmdAgentList   = "agent_list"
	CmdAgentRevoke = "agent_revoke"
)

// Request is one admin request: one JSON line per connection.
type Request struct {
	V       int    `json:"v,omitempty"`
	Cmd     string `json:"cmd"`
	Node    string `json:"node,omitempty"`
	TTL     string `json:"ttl,omitempty"`
	Address string `json:"address,omitempty"`
	// Of API tokens.
	ID          string   `json:"id,omitempty"`
	Name        string   `json:"name,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	Nodes       []string `json:"nodes,omitempty"`
	All         bool     `json:"all,omitempty"`
	Tenants     []string `json:"tenants,omitempty"` // with trunks and an owner, since 008
	Trunks      []string `json:"trunks,omitempty"`
	Owner       string   `json:"owner,omitempty"` // name of an account
	// Of the definitions.
	Version   *int64          `json:"version,omitempty"`
	Document  json.RawMessage `json:"definitions,omitempty"`
	Effective bool            `json:"effective,omitempty"`
	// Of the statistics.
	Day    string `json:"day,omitempty"`
	Part   int    `json:"part,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
	// To is the state of CmdSignInTokens; empty only shows it.
	To string `json:"to,omitempty"`
}

// ErrorReply carries an AZ code and its message arguments.
type ErrorReply struct {
	V     int    `json:"v"`
	Error string `json:"error"`
	Args  []any  `json:"args,omitempty"`
}

// TokenReply answers token_create. The token is shown once and never
// stored.
type TokenReply struct {
	V         int       `json:"v"`
	Token     string    `json:"token"`
	TokenID   string    `json:"token_id"`
	Node      string    `json:"node,omitempty"`
	Address   string    `json:"address"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Agent is one row of agent_list.
type Agent struct {
	ID              string           `json:"id"`
	Connection      nodes.Connection `json:"connection"`
	Serial          string           `json:"serial,omitempty"`
	CertNotAfter    time.Time        `json:"cert_not_after,omitzero"`
	Revoked         bool             `json:"revoked"`
	RevokedAt       time.Time        `json:"revoked_at,omitzero"`
	ProtocolVersion uint32           `json:"protocol_version,omitempty"`
	LastDataAt      time.Time        `json:"last_data_at,omitzero"`
}

// AgentsReply answers agent_list.
type AgentsReply struct {
	V      int     `json:"v"`
	Agents []Agent `json:"agents"`
}

// RevokeReply answers agent_revoke.
type RevokeReply struct {
	V         int       `json:"v"`
	Node      string    `json:"node"`
	RevokedAt time.Time `json:"revoked_at"`
}

// Peer is the process on the other end of the socket.
type Peer struct {
	UID   uint32
	User  string
	Root  bool // UID 0
	Group bool // member of admin.group
}

func (p Peer) actor() state.Actor {
	return state.Actor{Kind: state.ActorProcess, UID: p.UID, User: p.User}
}

// Deps are what the admin server works with.
type Deps struct {
	// Status and Diag build the status view and the diagnostic bundle.
	Status func() any
	Diag   func() any
	Tokens *state.Tokens
	// APITokens are those of the API (spec 004).
	APITokens *access.Tokens
	Accounts  *accounts.Store
	// Definitions are the trunks and the rules (spec 006).
	Definitions *definitions.Store
	// Recompute computes a part of the statistics of a day again.
	Recompute func(ctx context.Context, day writeq.Date, part int, dry bool) (quality.Recomputed, error)
	// Alerts are those that are active, and TestDestination sends a test to
	// one after record, which writes who asked (spec 009).
	Alerts          func() AlertsReply
	TestDestination func(ctx context.Context, name string, record func() error) (notify.Tested, error)
	Store           *state.NodeStore
	Nodes           *nodes.Registry
	// Disconnect ends the session of a revoked node at once.
	Disconnect func(node string)
	// Pin is the CA pin embedded in tokens.
	Pin func() [sha256.Size]byte
	// TokenDefaults are agents.token_ttl and the default address.
	TokenDefaults func() (ttl time.Duration, address string)
	Audit         AuditSink
	Clock         clock.Clock
	Log           *slog.Logger
}

// Server serves the admin socket.
type Server struct {
	d Deps
	// Peer identifies the peer (SO_PEERCRED on Linux); tests replace it.
	Peer func(net.Conn) (Peer, error)
	wg   sync.WaitGroup
}

// New returns an admin server.
func New(d Deps) *Server { return &Server{d: d, Peer: peerOf} }

// Serve answers connections until ctx ends.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	defer s.wg.Wait()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		s.wg.Go(func() { s.serve(c) })
	}
}

func (s *Server) serve(c net.Conn) {
	defer c.Close()
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		defer cw.CloseWrite()
	}
	_ = c.SetDeadline(time.Now().Add(Timeout))
	// The request is read before the peer is refused, so a refused client gets
	// its answer instead of a reset; it is bounded and not acted on.
	p, perr := s.Peer(c)
	most := MaxRequest
	if perr == nil && p.Root {
		most = MaxDefinitions
	}
	line, err := bufio.NewReader(io.LimitReader(c, int64(most)+1)).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	if len(line) > most {
		writeLine(c, errReply(errcode.New(errcode.CollectorAdminBadRequest, "request above "+strconv.Itoa(most>>10)+" KiB")))
		return
	}
	if perr != nil {
		writeLine(c, errReply(errcode.Wrap(errcode.CollectorAdminDenied, perr)))
		return
	}
	if bytes.Contains(line, []byte(CmdStatisticsRecompute)) || bytes.Contains(line, []byte(CmdAlertTest)) {
		_ = c.SetDeadline(time.Now().Add(LongTimeout))
	}
	writeLine(c, s.Handle(p, line))
}

func writeLine(c net.Conn, v any) {
	// Replies are for people and scripts, not for HTML: "<redacted>" stays
	// readable.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if err != nil {
		return
	}
	_, _ = c.Write(append(b, '\n'))
}

// ParseRequest decodes one request line.
func ParseRequest(line []byte) (Request, error) {
	var r Request
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(line)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Request{}, err
	}
	if dec.More() {
		return Request{}, errors.New("more than one request")
	}
	if r.V != 0 && r.V != Version {
		return Request{}, fmt.Errorf("version %d", r.V)
	}
	return r, nil
}

// Handle answers one request from p: status and diag for root and the
// admin group, the rest for root only (AZ-1151).
func (s *Server) Handle(p Peer, line []byte) any {
	req, err := ParseRequest(line)
	if err != nil {
		return errReply(errcode.New(errcode.CollectorAdminBadRequest, err.Error()))
	}
	switch req.Cmd {
	case CmdStatus, CmdDiag:
		if !p.Root && !p.Group {
			return errReply(errcode.New(errcode.CollectorAdminDenied))
		}
		if req.Cmd == CmdStatus {
			return s.d.Status()
		}
		return s.d.Diag()
	case CmdTokenCreate, CmdAgentRevoke, CmdAgentList, CmdAPITokenCreate, CmdAPITokenList, CmdAPITokenRevoke, CmdAPITokenRenew, CmdAPITokenPermissions, CmdAPITokenOwner,
		CmdDefinitionsShow, CmdDefinitionsApply, CmdDefinitionsReset, CmdStatisticsRecompute, CmdAlertList, CmdAlertTest,
		CmdUserCreateAdmin, CmdUserRecover, CmdUserUnlock, CmdUserList, CmdUserDisable, CmdUserEnable, CmdSignInTokens:
		if !p.Root {
			if req.Cmd != CmdAgentList && req.Cmd != CmdAPITokenList && req.Cmd != CmdDefinitionsShow && req.Cmd != CmdUserList && req.Cmd != CmdAlertList {
				s.audit(p, req.Cmd, cmp.Or(req.Node, idOnly(req.ID), dayOnly(req.Day)), errcode.CollectorAdminDenied)
			}
			return errReply(errcode.New(errcode.CollectorAdminDenied))
		}
	default:
		return errReply(errcode.New(errcode.CollectorAdminBadRequest, "unknown command "+strconv.Quote(req.Cmd)))
	}
	var reply any
	switch req.Cmd {
	case CmdTokenCreate:
		reply, err = s.tokenCreate(p, req)
	case CmdAgentRevoke:
		reply, err = s.agentRevoke(p, req.Node)
	case CmdAgentList:
		reply = s.agentList()
	case CmdAPITokenCreate:
		reply, err = s.apiTokenCreate(p, req)
	case CmdAPITokenList:
		reply = s.apiTokenList(req.All)
	case CmdAPITokenRevoke:
		reply, err = s.apiTokenRevoke(p, req.ID)
	case CmdAPITokenRenew:
		reply, err = s.apiTokenRenew(p, req)
	case CmdAPITokenPermissions:
		reply, err = s.apiTokenPermissions(p, req)
	case CmdAPITokenOwner:
		reply, err = s.apiTokenOwner(p, req.ID, req.Owner)
	case CmdDefinitionsShow:
		reply = s.definitionsShow(req.Effective)
	case CmdDefinitionsApply:
		reply, err = s.definitionsApply(p, req.Version, req.Document)
	case CmdStatisticsRecompute:
		reply, err = s.statisticsRecompute(p, req)
	case CmdDefinitionsReset:
		reply, err = s.definitionsReset(p)
	case CmdAlertList:
		reply = s.d.Alerts()
	case CmdAlertTest:
		reply, err = s.alertTest(p, req.Name)
	case CmdUserList:
		reply = s.userList()
	case CmdUserCreateAdmin, CmdUserRecover, CmdUserUnlock, CmdUserDisable, CmdUserEnable:
		reply, err = s.userCommand(p, req.Cmd, req.Name)
	case CmdSignInTokens:
		reply, err = s.signInTokens(p, req.To)
	}
	if err != nil {
		return errReply(err)
	}
	return reply
}

func (s *Server) tokenCreate(p Peer, req Request) (any, error) {
	var ttl time.Duration
	if req.TTL != "" {
		d, err := conf.ParseDuration(req.TTL)
		if err != nil {
			return nil, errcode.New(errcode.CollectorAdminBadRequest, "--ttl: "+err.Error())
		}
		ttl = d
	}
	if req.Address != "" {
		if _, _, err := net.SplitHostPort(req.Address); err != nil {
			return nil, errcode.New(errcode.CollectorAdminBadRequest, "--address: "+err.Error())
		}
	}
	reply, err := s.CreateToken(p.actor(), req.Node, ttl, req.Address)
	if err != nil {
		switch {
		case errcode.Is(err, errcode.CollectorAuditUnwritable):
		case errcode.Is(err, errcode.CollectorTokenLimit):
			if aerr := s.audit(p, CmdTokenCreate, req.Node, errcode.CollectorTokenLimit); aerr != nil {
				return nil, aerr
			}
		default:
			err = errcode.New(errcode.CollectorAdminBadRequest, err.Error())
		}
		return nil, err
	}
	return reply, nil
}

// CreateToken creates an enrollment token after its audit record. A ttl of
// 0 and an empty address are the defaults.
func (s *Server) CreateToken(by state.Actor, node string, ttl time.Duration, address string) (*TokenReply, error) {
	defaultTTL, defaultAddress := s.d.TokenDefaults()
	ttl, address = cmp.Or(ttl, defaultTTL), cmp.Or(address, defaultAddress)
	rec, secret, err := s.d.Tokens.CreateAudited(node, ttl, by, func(r state.TokenRecord) error {
		return s.d.Audit.Write(Record{At: s.d.Clock.Now(), Actor: by, Action: ActionTokenCreate, Target: hex.EncodeToString(r.ID), Result: ResultOK})
	})
	if err != nil {
		return nil, err
	}
	tok := &enroll.Token{ID: rec.ID, Secret: secret, Pin: s.d.Pin(), Address: address}
	s.d.Log.Info("enrollment token created", "token_id", hex.EncodeToString(rec.ID), "node", node, "expires_at", rec.ExpiresAt, "actor", by.String())
	return &TokenReply{V: Version, Token: tok.Encode(), TokenID: hex.EncodeToString(rec.ID), Node: node, Address: address, ExpiresAt: rec.ExpiresAt}, nil
}

func (s *Server) agentRevoke(p Peer, node string) (any, error) {
	reply, err := s.RevokeNode(p.actor(), node)
	if err != nil {
		if errcode.Is(err, errcode.CollectorNodeUnknown) {
			if aerr := s.audit(p, CmdAgentRevoke, node, errcode.CollectorNodeUnknown); aerr != nil {
				return nil, aerr
			}
		}
		return nil, err
	}
	return reply, nil
}

// RevokeNode revokes a node after its audit record, and ends its session.
func (s *Server) RevokeNode(by state.Actor, node string) (*RevokeReply, error) {
	at := s.d.Clock.Now()
	rec, err := s.d.Store.RevokeAudited(node, by.String(), at, func(state.NodeRecord) error {
		return s.d.Audit.Write(Record{At: at, Actor: by, Action: ActionAgentRevoke, Target: node, Result: ResultOK})
	})
	if err != nil {
		return nil, err
	}
	if s.d.Disconnect != nil {
		s.d.Disconnect(node)
	}
	s.d.Nodes.Update(node, nodes.KindAgent, nodes.AuthCertificate, func(st *nodes.Status) {
		st.Revoked, st.Connection = &nodes.Revocation{At: rec.Revoked.At, Actor: rec.Revoked.Actor}, nodes.Revoked
	})
	s.d.Log.Info("agent revoked", "node", node, "actor", by.String())
	return &RevokeReply{V: Version, Node: node, RevokedAt: rec.Revoked.At}, nil
}

func (s *Server) agentList() any {
	out := AgentsReply{V: Version, Agents: []Agent{}}
	for _, r := range s.d.Store.List() {
		a := Agent{ID: r.ID, Connection: nodes.Disconnected, Serial: r.Cert.Serial, CertNotAfter: r.Cert.NotAfter}
		if st, ok := s.d.Nodes.Get(r.ID); ok {
			a.Connection, a.ProtocolVersion, a.LastDataAt = st.Connection, st.ProtocolVersion, st.LastDataAt
		}
		if r.Revoked != nil {
			a.Revoked, a.RevokedAt, a.Connection = true, r.Revoked.At, nodes.Revoked
		}
		out.Agents = append(out.Agents, a)
	}
	return out
}

// audit records a refused action; a record that cannot be written turns
// the answer into AZ-1152.
func (s *Server) audit(p Peer, cmd, target string, code errcode.Code) error {
	action := map[string]string{
		CmdTokenCreate: ActionTokenCreate, CmdAgentRevoke: ActionAgentRevoke, CmdAPITokenCreate: ActionAPITokenCreate, CmdAPITokenRevoke: ActionAPITokenRevoke, CmdAPITokenRenew: ActionAPITokenRenew, CmdAPITokenPermissions: ActionAPITokenPermissions, CmdAPITokenOwner: ActionAPITokenOwner,
		CmdDefinitionsApply: ActionDefinitionsChange, CmdDefinitionsReset: ActionDefinitionsReset, CmdStatisticsRecompute: ActionStatisticsRecompute, CmdAlertTest: ActionDestinationTest,
	}[cmd]
	action = cmp.Or(action, userActions[cmd])
	err := s.d.Audit.Write(Record{At: s.d.Clock.Now(), Actor: p.actor(), Action: action, Target: target, Result: ResultRefused, Code: code.ID()})
	if err != nil {
		s.d.Log.Error("audit record not written", "action", action, "error", err)
	}
	return err
}

func errReply(err error) ErrorReply {
	e, ok := errors.AsType[*errcode.Error](err)
	if !ok {
		e = errcode.New(errcode.CollectorAdminBadRequest, err.Error())
	}
	r := ErrorReply{V: Version, Error: e.Code.ID()}
	for _, a := range e.Args {
		switch a.(type) {
		case string, int, int64, uint32, uint64:
			r.Args = append(r.Args, a)
		default:
			r.Args = append(r.Args, fmt.Sprint(a))
		}
	}
	return r
}
