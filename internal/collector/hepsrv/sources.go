// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
)

// Source is one allowed HEP sender (contracts/hep-input.md "Sources").
// Only a hash of its key is kept.
type Source struct {
	Name     string
	Prefixes []netip.Prefix
	NodeIDs  map[uint32]struct{} // nil: any capture ID
	NoKey    bool
	keySum   [sha256.Size]byte
}

// Auth is the node authentication of the source's packets.
func (s *Source) Auth() nodes.Auth {
	if s.NoKey {
		return nodes.AuthNone
	}
	return nodes.AuthHEPKey
}

// KeyMatches compares key with the source key in constant time. Both are
// hashed first, so the comparison does not reveal the key length either.
func (s *Source) KeyMatches(key string) bool {
	sum := sha256.Sum256([]byte(key))
	return subtle.ConstantTimeCompare(sum[:], s.keySum[:]) == 1
}

// NodeAllowed reports whether a capture ID may send for the source.
func (s *Source) NodeAllowed(id uint32) bool {
	if s.NodeIDs == nil {
		return true
	}
	_, ok := s.NodeIDs[id]
	return ok
}

// Sources is an immutable set of sources; a reload builds a new one.
type Sources struct{ list []Source }

// NewSources builds the sources of a validated configuration whose keys
// were resolved by config.ResolveKeys.
func NewSources(cfg []config.HEPSource) (*Sources, error) {
	out := &Sources{list: make([]Source, 0, len(cfg))}
	for _, c := range cfg {
		s := Source{Name: c.Name, NoKey: c.NoKey}
		for _, a := range c.Addresses {
			p, err := netip.ParsePrefix(a)
			if err != nil {
				return nil, fmt.Errorf("hep source %q: %w", c.Name, err)
			}
			s.Prefixes = append(s.Prefixes, p.Masked())
		}
		if len(c.NodeIDs) > 0 {
			s.NodeIDs = make(map[uint32]struct{}, len(c.NodeIDs))
			for _, id := range c.NodeIDs {
				s.NodeIDs[id] = struct{}{}
			}
		}
		if !c.NoKey {
			if len(c.Key) == 0 {
				return nil, fmt.Errorf("hep source %q: key not resolved", c.Name)
			}
			s.keySum = sha256.Sum256(c.Key)
		}
		out.list = append(out.list, s)
	}
	return out, nil
}

// Len is the number of sources.
func (s *Sources) Len() int {
	if s == nil {
		return 0
	}
	return len(s.list)
}

// Lookup returns the source whose CIDRs hold a, or nil. CIDRs of
// different sources never overlap (validated).
func (s *Sources) Lookup(a netip.Addr) *Source {
	if s == nil {
		return nil
	}
	a = a.Unmap()
	for i := range s.list {
		for _, p := range s.list[i].Prefixes {
			if p.Contains(a) {
				return &s.list[i]
			}
		}
	}
	return nil
}
