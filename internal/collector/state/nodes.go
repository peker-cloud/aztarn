// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// NodeStore keeps the persisted agent nodes (data-model.md Node: id, kind,
// cert, revoked, boot_id, last_applied_seq) in memory and saves them to
// the state store. Batch progress is saved by Flush, every 60 s and on a
// graceful stop (R-03); enrollment, renewal and revocation are saved at
// once.
type NodeStore struct {
	mu    sync.RWMutex
	st    State
	m     map[string]*NodeRecord
	dirty bool
}

// OpenNodes loads the nodes of a store.
func OpenNodes(st State) (*NodeStore, error) {
	recs, err := st.Nodes()
	if err != nil {
		return nil, err
	}
	n := &NodeStore{st: st, m: make(map[string]*NodeRecord, len(recs))}
	for i := range recs {
		r := recs[i]
		n.m[r.ID] = &r
	}
	return n, nil
}

// ChooseID picks the node ID of an enrollment (R-06): the token's
// intended name when given, else the host name lower-cased and limited to
// [a-z0-9-], with -2, -3… added when taken.
func (n *NodeStore) ChooseID(intended, hostname string) string {
	if intended != "" {
		return intended
	}
	base := SanitizeNodeID(hostname)
	n.mu.RLock()
	defer n.mu.RUnlock()
	id := base
	for i := 2; ; i++ {
		if _, taken := n.m[id]; !taken {
			return id
		}
		suffix := "-" + strconv.Itoa(i)
		id = strings.TrimRight(base[:min(len(base), MaxNodeID-len(suffix))], "-") + suffix
	}
}

// SanitizeNodeID turns a host name into a node ID: lower case, characters
// outside [a-z0-9-] replaced by '-', at most MaxNodeID characters; an
// empty result is "agent".
func SanitizeNodeID(host string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(host) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
		if b.Len() >= MaxNodeID {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > MaxNodeID {
		s = strings.TrimRight(s[:MaxNodeID], "-")
	}
	if s == "" {
		return "agent"
	}
	return s
}

// Enroll records a node enrolled with a certificate. Enrolling an existing
// node (a token issued with its name) replaces its certificate and clears
// its revocation and progress: an administrator chose to re-enroll it.
func (n *NodeStore) Enroll(id string, cert Cert, at time.Time) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	r := n.m[id]
	if r == nil {
		r = &NodeRecord{ID: id, Kind: "agent", FirstEnrolled: at}
		n.m[id] = r
	}
	r.Cert, r.Revoked, r.BootID, r.LastAppliedSeq = cert, nil, "", 0
	return n.saveLocked()
}

// Renewed records a renewed certificate.
func (n *NodeStore) Renewed(id string, cert Cert) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	r := n.m[id]
	if r == nil {
		return errcode.New(errcode.CollectorNodeUnknown, id)
	}
	r.Cert = cert
	return n.saveLocked()
}

// Revoke marks a node revoked (AZ-1111 for an unknown node). Revoking a
// revoked node keeps the first revocation.
func (n *NodeStore) Revoke(id, actor string, at time.Time) (NodeRecord, error) {
	return n.RevokeAudited(id, actor, at, nil)
}

// RevokeAudited is Revoke with an audit step that runs before the
// revocation is saved; when it fails the node is not revoked (R-16).
func (n *NodeStore) RevokeAudited(id, actor string, at time.Time, audit func(NodeRecord) error) (NodeRecord, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	r := n.m[id]
	if r == nil {
		return NodeRecord{}, errcode.New(errcode.CollectorNodeUnknown, id)
	}
	if r.Revoked == nil {
		if audit != nil {
			if err := audit(*r); err != nil {
				return NodeRecord{}, err
			}
		}
		r.Revoked = &Revocation{At: at, Actor: actor}
		if err := n.saveLocked(); err != nil {
			r.Revoked = nil
			return NodeRecord{}, err
		}
	}
	return *r, nil
}

// Revoked reports whether a node is revoked. Unknown nodes are not: their
// certificates were still issued by this CA (for example before a state
// store restore), and Hello checks the node again.
func (n *NodeStore) Revoked(id string) bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	r := n.m[id]
	return r != nil && r.Revoked != nil
}

// Get returns a node.
func (n *NodeStore) Get(id string) (NodeRecord, bool) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if r := n.m[id]; r != nil {
		return *r, true
	}
	return NodeRecord{}, false
}

// List returns every node sorted by ID.
func (n *NodeStore) List() []NodeRecord {
	n.mu.RLock()
	defer n.mu.RUnlock()
	out := make([]NodeRecord, 0, len(n.m))
	for _, r := range n.m {
		out = append(out, *r)
	}
	slices.SortFunc(out, func(a, b NodeRecord) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Resume returns the sequence a session of a boot resumes from (R-03):
// last applied + 1 for the same boot, 0 for a new boot, which also resets
// the stored progress.
func (n *NodeStore) Resume(id, boot string) uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	r := n.m[id]
	if r == nil {
		return 0
	}
	if r.BootID == boot {
		return r.LastAppliedSeq + 1
	}
	r.BootID, r.LastAppliedSeq, n.dirty = boot, 0, true
	return 0
}

// LastApplied returns the last applied sequence of a node's boot.
func (n *NodeStore) LastApplied(id, boot string) uint64 {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if r := n.m[id]; r != nil && r.BootID == boot {
		return r.LastAppliedSeq
	}
	return 0
}

// Applied records a batch applied for a node's boot (saved by Flush).
func (n *NodeStore) Applied(id, boot string, seq uint64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if r := n.m[id]; r != nil {
		if r.BootID != boot {
			r.BootID, r.LastAppliedSeq = boot, 0
		}
		if seq > r.LastAppliedSeq {
			r.LastAppliedSeq, n.dirty = seq, true
		}
	}
}

// Flush saves the batch progress when it changed.
func (n *NodeStore) Flush() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.dirty {
		return nil
	}
	return n.saveLocked()
}

func (n *NodeStore) saveLocked() error {
	recs := make([]NodeRecord, 0, len(n.m))
	for _, r := range n.m {
		recs = append(recs, *r)
	}
	slices.SortFunc(recs, func(a, b NodeRecord) int { return strings.Compare(a.ID, b.ID) })
	if err := n.st.SaveNodes(recs); err != nil {
		return err
	}
	n.dirty = false
	return nil
}
