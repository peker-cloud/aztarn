// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nodes

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Kind is data-model.md `Node.kind`.
type Kind string

// Kinds.
const (
	KindAgent Kind = "agent"
	KindHEP   Kind = "hep"
)

// Auth is data-model.md `Node.auth`.
type Auth string

// Authentication of a node.
const (
	AuthCertificate Auth = "certificate"
	AuthHEPKey      Auth = "hep_key"
	AuthNone        Auth = "none" // HEP no_key: shown as unauthenticated
)

// Connection is data-model.md `Node.connection`.
type Connection string

// Connection states.
const (
	Connected    Connection = "connected"
	Disconnected Connection = "disconnected"
	Revoked      Connection = "revoked"
	Receiving    Connection = "receiving" // HEP
	Idle         Connection = "idle"      // HEP: no packet for HEPIdleAfter
)

// HEPIdleAfter is how long a HEP node stays receiving without a packet.
const HEPIdleAfter = 5 * time.Minute

// ParseKind accepts only the values of data-model.md.
func ParseKind(s string) (Kind, error) {
	switch k := Kind(s); k {
	case KindAgent, KindHEP:
		return k, nil
	}
	return "", fmt.Errorf("%q is not a node kind", s)
}

// ParseAuth accepts only the values of data-model.md.
func ParseAuth(s string) (Auth, error) {
	switch a := Auth(s); a {
	case AuthCertificate, AuthHEPKey, AuthNone:
		return a, nil
	}
	return "", fmt.Errorf("%q is not a node authentication", s)
}

// ParseConnection accepts only the values of data-model.md.
func ParseConnection(s string) (Connection, error) {
	switch c := Connection(s); c {
	case Connected, Disconnected, Revoked, Receiving, Idle:
		return c, nil
	}
	return "", fmt.Errorf("%q is not a connection state", s)
}

// Capabilities announced by an agent in Hello.
type Capabilities struct {
	Capture bool `json:"capture"`
	Live    bool `json:"live"`
}

// Clock is the current correction of a node (data-model.md Clock offset record).
type Clock struct {
	OffsetNS         int64   `json:"offset_ns"`
	Source           string  `json:"source"` // measured, estimated, none
	Confidence       float64 `json:"confidence"`
	EstimatedAgainst string  `json:"estimated_against,omitempty"`
}

// HostClock is the agent host's synchronization; unknown values are absent.
type HostClock struct {
	Synchronized *bool  `json:"synchronized,omitempty"`
	EstErrorNS   *int64 `json:"est_error_ns,omitempty"`
	MaxErrorNS   *int64 `json:"max_error_ns,omitempty"`
}

// MaxAgentSeries bounds the series kept from one agent metrics snapshot.
const MaxAgentSeries = 512

// AgentMetrics is the last metrics snapshot an agent sent in a batch;
// series are keyed `name{label="value",...}`. A snapshot is replaced
// whole, never changed.
type AgentMetrics struct {
	At       time.Time          `json:"at"`
	Counters map[string]float64 `json:"counters,omitempty"`
	Gauges   map[string]float64 `json:"gauges,omitempty"`
}

// Refusal is the last refused HEP packet of a node.
type Refusal struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// Cert of an agent node.
type Cert struct {
	Serial   string    `json:"serial"`
	NotAfter time.Time `json:"not_after"`
}

// Revocation of an agent node.
type Revocation struct {
	At    time.Time `json:"at"`
	Actor string    `json:"actor"`
}

// Status is data-model.md Node, as the status and the web layer see it.
type Status struct {
	ID               string            `json:"id"`
	Kind             Kind              `json:"kind"`
	Auth             Auth              `json:"auth"`
	SourceName       string            `json:"source_name,omitempty"`
	Connection       Connection        `json:"connection"`
	ProtocolVersion  uint32            `json:"protocol_version,omitempty"`
	BootID           string            `json:"boot_id,omitempty"`
	LastAppliedSeq   uint64            `json:"last_applied_seq,omitempty"`
	LastDataAt       time.Time         `json:"last_data_at,omitzero"`
	Capabilities     *Capabilities     `json:"capabilities,omitempty"`
	Clock            *Clock            `json:"clock,omitempty"`
	HostClock        *HostClock        `json:"host_clock,omitempty"`
	AgentMetrics     *AgentMetrics     `json:"agent_metrics,omitempty"`
	Drops            map[string]uint64 `json:"drops,omitempty"`
	ReplacedSessions uint64            `json:"replaced_sessions,omitempty"`
	LastRefusal      *Refusal          `json:"last_refusal,omitempty"`
	Cert             *Cert             `json:"cert,omitempty"`
	Revoked          *Revocation       `json:"revoked,omitempty"`
}

func (s *Status) clone() Status {
	c := *s
	c.Drops = maps.Clone(s.Drops)
	return c
}

// Nodes is the read-only view for the web layer (005).
type Nodes interface {
	List() []Status
	Get(id string) (Status, bool)
}

// Registry holds every node's status.
type Registry struct {
	mu sync.Mutex
	m  map[string]*Status
}

var _ Nodes = (*Registry)(nil)

// New returns an empty registry.
func New() *Registry { return &Registry{m: make(map[string]*Status)} }

// HEPName is the node ID of a HEP sender: `<source>/<capture id>` (R-06).
func HEPName(source string, captureID uint32) string {
	return source + "/" + strconv.FormatUint(uint64(captureID), 10)
}

// Update applies fn to the node, creating it with kind and auth when absent.
func (r *Registry) Update(id string, kind Kind, auth Auth, fn func(*Status)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.m[id]
	if s == nil {
		conn := Disconnected
		if kind == KindHEP {
			conn = Idle
		}
		s = &Status{ID: id, Kind: kind, Auth: auth, Connection: conn}
		r.m[id] = s
	}
	if fn != nil {
		fn(s)
	}
}

// Remove forgets a node.
func (r *Registry) Remove(id string) {
	r.mu.Lock()
	delete(r.m, id)
	r.mu.Unlock()
}

// AgentDrops adds drops reported by an agent. Agent counts are cumulative
// per boot: a new boot ID starts the counts again.
func (r *Registry) AgentDrops(id, bootID string, reason string, count uint64) {
	r.Update(id, KindAgent, AuthCertificate, func(s *Status) {
		if s.BootID != bootID {
			s.BootID, s.LastAppliedSeq, s.Drops = bootID, 0, nil
		}
		if s.Drops == nil {
			s.Drops = map[string]uint64{}
		}
		s.Drops[reason] += count
	})
}

// HEPPacket records a packet accepted from a HEP node.
func (r *Registry) HEPPacket(source string, captureID uint32, auth Auth, at time.Time) {
	r.Update(HEPName(source, captureID), KindHEP, auth, func(s *Status) {
		s.SourceName, s.Connection, s.LastDataAt = source, Receiving, at
	})
}

// HEPRefusal records the last refusal of a HEP node.
func (r *Registry) HEPRefusal(source string, captureID uint32, auth Auth, reason string, at time.Time) {
	r.Update(HEPName(source, captureID), KindHEP, auth, func(s *Status) {
		s.SourceName, s.LastRefusal = source, &Refusal{Reason: reason, At: at}
	})
}

// Sweep marks HEP nodes idle after HEPIdleAfter without a packet.
func (r *Registry) Sweep(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.m {
		if s.Kind == KindHEP && s.Connection == Receiving && now.Sub(s.LastDataAt) >= HEPIdleAfter {
			s.Connection = Idle
		}
	}
}

// List returns a copy of every node, sorted by ID.
func (r *Registry) List() []Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Status, 0, len(r.m))
	for _, s := range r.m {
		out = append(out, s.clone())
	}
	slices.SortFunc(out, func(a, b Status) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}

// Get returns a copy of one node.
func (r *Registry) Get(id string) (Status, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.m[id]; ok {
		return s.clone(), true
	}
	return Status{}, false
}

// Count returns the number of agent nodes in each connection state.
func (r *Registry) Count(kind Kind) map[Connection]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[Connection]int{}
	for _, s := range r.m {
		if s.Kind == kind {
			out[s.Connection]++
		}
	}
	return out
}
