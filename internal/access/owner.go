// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// MaxTokensOfPerson is how many valid tokens one person can have.
const MaxTokensOfPerson = 20

// Why a valid token does nothing for now (008 contracts/rest-api.md). It is
// not revoked: it goes on when the reason is over, or with another owner.
const (
	OwnerDisabled    = "owner_disabled"
	OwnerSetup       = "owner_setup_pending"
	OwnerUnconfirmed = "owner_unconfirmed" // no check of its groups for sso.token_max_unchecked
	OwnerWithdrawn   = "owner_withdrawn"   // its provider does not let them in any more
	OwnerDeleted     = "owner_deleted"
	OwnerUnreadable  = "accounts_unreadable"
)

// TokenStopped is the reason of OnEnd when a token does nothing any more
// because of its owner.
const TokenStopped TokenState = "owner_stopped"

// Owner is the person to whom a token belongs, now.
type Owner struct {
	Who     *Identity  // nil when they cannot do anything
	Stopped string     // why, then
	StopsAt *time.Time // when the groups of the person have to be confirmed
}

// Person names the owner of a token in its identity.
type Person struct{ ID, Name string }

// Holder names who keeps what somebody saves: the owner of a token, or else
// the identity itself.
func (i *Identity) Holder() (who Ref, name string) {
	if i.Owner != nil {
		return Ref{KindUser, i.Owner.ID}, i.Owner.Name
	}
	return i.Ref(), i.Name
}

// Owners sets how the owner of a token is found. Until then, no token with an
// owner is valid. It is called for each request, with a lock of the tokens
// held.
func (t *Tokens) Owners(fn func(id string) Owner) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.owner = fn
}

// OnOwner registers what passes to the person who gets a token.
func (t *Tokens) OnOwner(fn func(token, owner string)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onOwner = append(t.onOwner, fn)
}

func (t *Tokens) ownerOf(r *Token) Owner {
	if t.owner == nil {
		return Owner{Stopped: OwnerUnreadable}
	}
	return t.owner(r.Owner)
}

// identity returns who a token is now: what it allows and, with an owner,
// what they can do as well (008 FR-011). Neither gets more by the other.
func (t *Tokens) identity(r *Token) (*Identity, Owner) {
	who := &Identity{Kind: KindToken, ID: r.ID, Name: r.Name, Permissions: slices.Clone(r.Permissions), Scope: r.scope, Generation: r.Generation, ExpiresAt: r.ExpiresAt}
	if r.Owner == "" {
		return who, Owner{}
	}
	o := t.ownerOf(r)
	if o.Who == nil {
		return nil, o
	}
	who.Permissions = slices.DeleteFunc(who.Permissions, func(p Permission) bool { return !o.Who.Can(p) })
	who.Scope, who.Roles, who.Owner = r.scope.And(o.Who.Scope), o.Who.Roles, &Person{o.Who.ID, o.Who.Name}
	return who, o
}

// Now tells what a token can do at this moment: nil when it is not valid, or
// when its owner stops it.
func (t *Tokens) Now(id string) (*Identity, Owner) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.all {
		if r.ID == id && r.State(t.clk.Now()) == TokenValid {
			return t.identity(r)
		}
	}
	return nil, Owner{}
}

// Get returns a token.
func (t *Tokens) Get(id string) (Token, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.all {
		if r.ID == id {
			return r.copy(), nil
		}
	}
	return Token{}, errcode.New(errcode.APITokenUnknown, id)
}

// Of returns the tokens of a person, the oldest first.
func (t *Tokens) Of(owner string) []Token {
	return slices.DeleteFunc(t.List(true), func(r Token) bool { return r.Owner != owner })
}

// fits tells whether a token can be one of the valid ones of its owner.
func (t *Tokens) fits(r *Token, now time.Time) (named string, err error) {
	n := 0
	for _, o := range t.all {
		if o.ID == r.ID || o.State(now) != TokenValid || o.Owner != r.Owner {
			continue
		}
		if n++; o.Name == r.Name {
			return o.ID, nil
		}
	}
	if r.Owner != "" && n >= MaxTokensOfPerson {
		return "", errcode.New(errcode.AccountsLimit, MaxTokensOfPerson)
	}
	return "", nil
}

// SetOwner gives a token to a person, or to nobody. Its secret, expiry and
// permissions stay; what it can do changes with the next request, and what
// goes beyond ends at once. audit runs before, with the token before and
// after; when it fails nothing changes.
func (t *Tokens) SetOwner(id, owner string, audit func(before, after Token) error) (after Token, ended map[string]int, err error) {
	t.mu.Lock()
	before, after, was, now, err := t.setOwner(id, owner, audit)
	fns, passed := slices.Clone(t.onEnd), slices.Clone(t.onOwner)
	t.mu.Unlock()
	if err != nil {
		return Token{}, nil, err
	}
	if before.Owner == after.Owner {
		return after, map[string]int{}, nil
	}
	fns = slices.DeleteFunc(fns, func(f ending) bool {
		p, ok := usedBy[f.kind]
		return !ok || was == nil || !was.Can(p) || now != nil && now.Can(p) && now.Scope.Contains(was.Scope)
	})
	ended = end(fns, id, TokenStopped)
	if after.Owner != "" {
		for _, fn := range passed {
			fn(id, after.Owner)
		}
	}
	return after, ended, nil
}

func (t *Tokens) setOwner(id, owner string, audit func(before, after Token) error) (before, after Token, was, now *Identity, err error) {
	i := slices.IndexFunc(t.all, func(r *Token) bool { return r.ID == id })
	if i < 0 {
		return before, after, nil, nil, errcode.New(errcode.APITokenUnknown, id)
	}
	before = t.all[i].copy()
	if before.Revoked != nil {
		return before, after, nil, nil, errcode.New(errcode.APITokenNoRenewal, id, errcode.Say(i18n.Key("api_token.error.revoked")))
	}
	r := t.all[i].copy()
	if r.Owner = owner; before.Owner == owner {
		return before, r, nil, nil, nil
	}
	if err := r.check(); err != nil {
		return before, after, nil, nil, badRequest(err)
	}
	at := t.clk.Now()
	if r.State(at) == TokenValid {
		switch named, err := t.fits(&r, at); {
		case err != nil:
			return before, after, nil, nil, err
		case named != "":
			return before, after, nil, nil, errcode.New(errcode.APITokenNoRenewal, id, errcode.Say(i18n.Key("api_token.error.named_by"), named))
		}
		was, _ = t.identity(&before)
	}
	if audit != nil {
		if err := audit(before, r.copy()); err != nil {
			return before, after, nil, nil, err
		}
	}
	next := slices.Clone(t.all)
	next[i] = &r
	if err := t.save(next); err != nil {
		return before, after, nil, nil, err
	}
	now, _ = t.identity(&r)
	return before, r.copy(), was, now, nil
}

// stopped returns the tokens that their owner stopped since the last call.
// The time when groups were confirmed ends without any change.
func (t *Tokens) stopped(at time.Time) (ids []string) {
	for _, r := range t.all {
		if r.Owner == "" || r.State(at) != TokenValid {
			continue
		}
		stop := t.ownerOf(r).Who == nil
		if stop && !r.stopped {
			ids = append(ids, r.ID)
		}
		r.stopped = stop
	}
	return ids
}

// RevokeOf revokes the tokens of a person whose account is deleted, and
// returns how many there were. Those that another person got before are not
// among them.
func (t *Tokens) RevokeOf(owner string, by state.Actor, audit func(Token) error) (n int, err error) {
	for _, r := range t.Of(owner) {
		if r.Revoked != nil {
			continue
		}
		if _, _, err := t.Revoke(r.ID, by, audit); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
