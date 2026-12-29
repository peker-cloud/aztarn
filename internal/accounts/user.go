// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/collector/state"
)

// Bounds of data-model.md.
const (
	MaxUsers    = 2000
	MaxRoles    = 100
	MaxMappings = 500
	MaxRolesOf  = 16  // of a person or a mapping
	MaxLimits   = 100 // of each kind

	// Of a person of a provider, whose mappings add up.
	maxRolesGiven  = MaxRoles
	maxLimitsGiven = 1000

	maxName    = 64
	maxDisplay = 100
	maxPlace   = 255 // characters of the name of a tenant, trunk or node
	maxSubject = 255
	idBytes    = 8

	// goneFor is how long the ID of a deleted account is kept, so that a
	// restored backup does not bring it back.
	goneFor = 365 * 24 * time.Hour
)

// Kind of an account.
type Kind string

// A local account has a password here. One of a provider signs in there.
const (
	Local    Kind = "local"
	Provider Kind = "provider"
)

// State of an account.
type State string

// States.
const (
	Active   State = "active"
	Disabled State = "disabled"
)

// Limits are the tenants, trunks and nodes that somebody is limited to.
// Without any, everything is visible. A name that no longer exists stays,
// and matches nothing.
type Limits struct {
	Tenants []string `json:"tenants,omitempty"`
	Trunks  []string `json:"trunks,omitempty"`
	Nodes   []string `json:"nodes,omitempty"`
}

// None tells that there is no limit.
func (l *Limits) None() bool { return len(l.Tenants)+len(l.Trunks)+len(l.Nodes) == 0 }

func (l *Limits) equal(o *Limits) bool {
	return slices.Equal(l.Tenants, o.Tenants) && slices.Equal(l.Trunks, o.Trunks) && slices.Equal(l.Nodes, o.Nodes)
}

func (l *Limits) copy() Limits {
	return Limits{slices.Clone(l.Tenants), slices.Clone(l.Trunks), slices.Clone(l.Nodes)}
}

// tidy puts names in order, each once. A list that is so already is not
// written: others can be reading it.
func tidy(list *[]string) {
	if set := slices.Compact(slices.Sorted(slices.Values(*list))); !slices.Equal(set, *list) {
		*list = set
	}
}

// check puts the names in order, each once.
func (l *Limits) check() error { return l.most(MaxLimits) }

func (l *Limits) most(n int) error {
	for _, x := range []struct {
		kind string
		list *[]string
	}{{"tenant", &l.Tenants}, {"trunk", &l.Trunks}, {"node", &l.Nodes}} {
		tidy(x.list)
		if len(*x.list) > n {
			return fmt.Errorf("at most %d limits by %s", n, x.kind)
		}
		for _, name := range *x.list {
			if !printable(name, 1, maxPlace) {
				return fmt.Errorf("%q is not the name of a %s", name, x.kind)
			}
		}
	}
	return nil
}

// Factor is a second factor (TOTP).
type Factor struct {
	Secret     []byte    `json:"secret"`
	LastStep   int64     `json:"last_step"` // the last period whose code was used
	EnrolledAt time.Time `json:"enrolled_at"`
}

// User is data-model.md User.
type User struct {
	ID          string `json:"id"` // 8 bytes in hexadecimal, never used again
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Kind        Kind   `json:"kind"`
	Provider    string `json:"provider,omitempty"`
	Subject     string `json:"subject,omitempty"` // the permanent identifier there
	State       State  `json:"state"`
	// Mappings are those whose sum gives the roles and limits of an account of
	// a provider.
	Mappings []string `json:"mappings,omitempty"`
	Roles    []string `json:"roles"`
	Limits   Limits   `json:"limits,omitzero"`

	Password      string     `json:"password,omitempty"` // argon2id with its parameters
	MustChange    bool       `json:"must_change,omitempty"`
	PasswordUntil *time.Time `json:"password_until,omitempty"` // of a one-time password
	TOTP          *Factor    `json:"totp,omitempty"`
	Recovery      [][]byte   `json:"recovery,omitempty"` // SHA-256 of the codes that are left
	// Generation is one more for each new password or removed second factor:
	// sessions of an older one end.
	Generation int `json:"generation,omitempty"`

	// GroupsCheckedAt is when the provider last confirmed the groups. Without
	// it the access is withdrawn.
	GroupsCheckedAt *time.Time `json:"groups_checked_at,omitempty"`

	Version   int          `json:"version"`
	CreatedAt time.Time    `json:"created_at"`
	CreatedBy *state.Actor `json:"created_by,omitempty"`
	ChangedAt time.Time    `json:"changed_at"`

	LastSignInAt *time.Time `json:"-"`
}

func (u *User) copy() *User {
	c := *u
	c.Mappings, c.Roles, c.Limits, c.Recovery = slices.Clone(u.Mappings), slices.Clone(u.Roles), u.Limits.copy(), slices.Clone(u.Recovery)
	if u.TOTP != nil {
		f := *u.TOTP
		c.TOTP = &f
	}
	return &c
}

func printable(s string, least, most int) bool {
	n := utf8.RuneCountInString(s)
	return n >= least && n <= most && strings.TrimSpace(s) == s && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) || r == utf8.RuneError })
}

// ValidName tells whether somebody can have a name.
func ValidName(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= maxName && !strings.ContainsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-@", r) || r == utf8.RuneError
	})
}

// key is what is unique: a person of a provider is never a local one with
// the same name.
func (u *User) key() string { return string(u.Kind) + "/" + u.Provider + "/" + fold(u.Name) }

func fold(name string) string { return strings.ToLower(name) }

func validID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == idBytes
}

// check applies the rules of one account.
func (u *User) check() error {
	switch {
	case !validID(u.ID):
		return errors.New("the ID is not valid")
	case !ValidName(u.Name):
		return errors.New("the name is not valid")
	case u.DisplayName != "" && !printable(u.DisplayName, 1, maxDisplay):
		return fmt.Errorf("the name to show has at most %d printable characters", maxDisplay)
	case u.State != Active && u.State != Disabled:
		return fmt.Errorf("unknown state %q", u.State)
	case u.Generation < 0 || u.Version < 1:
		return errors.New("the version is not valid")
	}
	roles, limits := MaxRolesOf, MaxLimits
	if u.Kind == Provider {
		roles, limits = maxRolesGiven, maxLimitsGiven
	}
	if len(u.Roles) > roles {
		return fmt.Errorf("at most %d roles", roles)
	}
	switch u.Kind {
	case Local:
		if u.Provider != "" || u.Subject != "" || u.GroupsCheckedAt != nil || len(u.Mappings) > 0 {
			return errors.New("a local account has no provider")
		}
		if _, err := parseHash(u.Password); err != nil {
			return err
		}
	case Provider:
		if u.Provider == "" || !printable(u.Subject, 1, maxSubject) {
			return errors.New("an account of a provider needs its identifier there")
		}
		if u.Password != "" || u.MustChange || u.PasswordUntil != nil || u.TOTP != nil || len(u.Recovery) > 0 {
			return errors.New("an account of a provider has no password here")
		}
	default:
		return fmt.Errorf("unknown kind %q", u.Kind)
	}
	if u.TOTP != nil && len(u.TOTP.Secret) != factorBytes {
		return errors.New("the second factor is not valid")
	}
	if len(u.Recovery) > recoveryCodes || slices.ContainsFunc(u.Recovery, func(h []byte) bool { return len(h) != sha256.Size }) {
		return errors.New("the recovery codes are not valid")
	}
	tidy(&u.Roles)
	return u.Limits.most(limits)
}

// Withdrawn tells that the provider does not let somebody in any more.
func (u *User) Withdrawn() bool { return u.Kind == Provider && u.GroupsCheckedAt == nil }
