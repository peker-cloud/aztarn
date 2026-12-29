// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"slices"
	"time"
)

// Kind is how somebody was identified.
type Kind string

// Kinds of identity.
const (
	KindToken Kind = "token" // an API token
	KindUser  Kind = "user"  // a person with an account (008)
)

// Ref names an identity, for what belongs to it or was left running by it.
type Ref struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id"`
}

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
	// ListenAudio is for the audio of calls, which 010 brings; until then it
	// shows the media keys of the messages (008 FR-010).
	ListenAudio Permission = "audio.listen"
	// ManageUsers is for people, roles, tenants, tokens of others and who
	// signs in; ViewAudit, for reading what everybody did.
	ManageUsers Permission = "users.manage"
	ViewAudit   Permission = "audit.view"
	// ManageAlerts is for alert rules and destinations; SilenceAlerts, for
	// stopping their notifications for a time, also with a limit (009).
	ManageAlerts  Permission = "alerts.manage"
	SilenceAlerts Permission = "alerts.silence"
)

// Permissions lists them all.
var Permissions = []Permission{
	ViewCalls, ViewRaw, DeepSearch, ManageNodes, ManageSettings, ManageRules, Acknowledge, ManageCorrelation, SendPairs,
	ListenAudio, ManageUsers, ViewAudit, ManageAlerts, SilenceAlerts,
}

// Ordered returns the permissions of a set in the order of Permissions, each
// once. What is not a permission is left out.
func Ordered(set []Permission) []Permission {
	out := make([]Permission, 0, len(set))
	for _, p := range Permissions {
		if slices.Contains(set, p) {
			out = append(out, p)
		}
	}
	return out
}

// OfInstallation tells whether a permission acts on the whole installation,
// so that it cannot be given together with a limit (008 FR-022).
func OfInstallation(p Permission) bool {
	switch p {
	case ManageNodes, ManageSettings, ManageRules, SendPairs, ManageUsers, ViewAudit, ManageAlerts:
		return true
	}
	return false
}

// Identity is who asks (data-model.md Identity). The zero value has no
// permission and no data.
type Identity struct {
	Kind        Kind
	ID          string
	Name        string
	Permissions []Permission
	Scope       Scope
	// Roles are the IDs of those of a person. What they allow is already in
	// Permissions: they only tell which saved searches reach them.
	Roles []string
	// Owner is the person to whom a token belongs, nil without one. What the
	// token can do is already limited to what they can.
	Owner *Person
	// Generation tells the secrets of a token apart: each renewal has the
	// next one.
	Generation int
	ExpiresAt  time.Time
}

// Ref names the identity.
func (i *Identity) Ref() Ref { return Ref{i.Kind, i.ID} }

// Can tells whether the identity has a permission.
func (i *Identity) Can(p Permission) bool { return i != nil && slices.Contains(i.Permissions, p) }
