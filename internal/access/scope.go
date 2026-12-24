// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"errors"
	"slices"
)

// MaxNodes is the largest number of nodes in a Scope.
const MaxNodes = 100

// Scope is the data that somebody may see: every node, or the calls that at
// least one of some nodes observed. The zero value allows nothing.
type Scope struct {
	all   bool
	nodes []string // sorted, without repetition
}

// Everything allows all data. Only commands that run on the host for its
// administrator and access decisions use it.
func Everything() Scope { return Scope{all: true} }

// ErrNodes is returned for a list of nodes that is empty or too long.
var ErrNodes = errors.New("access: a node limit has 1 to 100 names")

// Nodes allows the data of some nodes.
func Nodes(names ...string) (Scope, error) {
	n := slices.Clone(names)
	slices.Sort(n)
	n = slices.Compact(n)
	if len(n) == 0 || len(n) > MaxNodes || n[0] == "" {
		return Scope{}, ErrNodes
	}
	return Scope{nodes: n}, nil
}

// All tells whether the scope allows all data.
func (s Scope) All() bool { return s.all }

// List returns the allowed nodes, sorted; none when all or nothing is
// allowed.
func (s Scope) List() []string { return slices.Clone(s.nodes) }

// Allows tells whether a call that these nodes observed is visible.
func (s Scope) Allows(observed []string) bool {
	return s.all || slices.ContainsFunc(observed, s.AllowsNode)
}

// AllowsNode tells whether the data of one node is visible.
func (s Scope) AllowsNode(node string) bool {
	if s.all {
		return true
	}
	_, ok := slices.BinarySearch(s.nodes, node)
	return ok
}
