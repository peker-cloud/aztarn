// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"slices"
	"time"
)

// Kind is how somebody was identified.
type Kind string

// KindToken is an API token. 008 adds users.
const KindToken Kind = "token"

// Permission is one right. No permission includes another.
type Permission string

// Permissions that this version uses, with the names of 008 FR-007.
const (
	ViewCalls      Permission = "calls.view"
	ViewRaw        Permission = "calls.view_raw"
	DeepSearch     Permission = "deep_search"
	ManageNodes    Permission = "nodes.manage"
	ManageSettings Permission = "settings.manage"
	ManageRules    Permission = "rules.manage"
	Acknowledge    Permission = "findings.acknowledge"
	// ManageCorrelation is for the settings of 007 and the review of links;
	// SendPairs, for programs that say which calls belong together.
	ManageCorrelation Permission = "correlation.manage"
	SendPairs         Permission = "correlation.send"
)

// Permissions lists them all.
var Permissions = []Permission{ViewCalls, ViewRaw, DeepSearch, ManageNodes, ManageSettings, ManageRules, Acknowledge, ManageCorrelation, SendPairs}

// Identity is who asks (data-model.md Identity). The zero value has no
// permission and no data.
type Identity struct {
	Kind        Kind
	ID          string
	Name        string
	Permissions []Permission
	Scope       Scope
	// Generation tells the secrets of a token apart: each renewal has the
	// next one.
	Generation int
	ExpiresAt  time.Time
}

// Can tells whether the identity has a permission.
func (i *Identity) Can(p Permission) bool { return i != nil && slices.Contains(i.Permissions, p) }
