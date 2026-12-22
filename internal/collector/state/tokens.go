// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Token limits (data-model.md Enrollment token, R-05).
const (
	TokenIDLen      = 16
	TokenSecretLen  = 32
	MinTokenTTL     = time.Minute
	MaxTokenTTL     = 30 * 24 * time.Hour
	MaxUnusedTokens = 1000
	TokenRetention  = 30 * 24 * time.Hour // used or expired tokens are kept this long for audit
)

// Token use outcomes (contracts/collector-session.md, enrollment step 2).
var (
	ErrTokenUnknown = errors.New("enrollment token unknown or wrong secret")
	ErrTokenUsed    = errors.New("enrollment token already used")
	ErrTokenExpired = errors.New("enrollment token expired")
	ErrTokenTTL     = fmt.Errorf("token lifetime must be between %v and %v", MinTokenTTL, MaxTokenTTL)
)

// Tokens manages enrollment tokens. Only the SHA-256 of each secret is
// stored; the secret is returned once, by Create.
type Tokens struct {
	mu  sync.Mutex
	st  State
	now func() time.Time
}

// NewTokens returns the token manager of a store.
func NewTokens(st State, now func() time.Time) *Tokens { return &Tokens{st: st, now: now} }

// Create makes a single-use token for an optional intended node name. It
// returns the record and the secret. Beyond MaxUnusedTokens unused tokens
// it refuses with AZ-1112.
func (t *Tokens) Create(nodeName string, ttl time.Duration, by Actor) (TokenRecord, []byte, error) {
	return t.CreateAudited(nodeName, ttl, by, nil)
}

// CreateAudited is Create with an audit step: audit runs with the new
// record before it is saved, and when it fails the token is not created
// (research R-16: an action whose audit record cannot be written is
// refused).
func (t *Tokens) CreateAudited(nodeName string, ttl time.Duration, by Actor, audit func(TokenRecord) error) (TokenRecord, []byte, error) {
	if ttl < MinTokenTTL || ttl > MaxTokenTTL {
		return TokenRecord{}, nil, ErrTokenTTL
	}
	if nodeName != "" && !ValidNodeID(nodeName) {
		return TokenRecord{}, nil, fmt.Errorf("node name %q must be 1 to %d characters of a-z, 0-9 and -", nodeName, MaxNodeID)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	all, err := t.load()
	if err != nil {
		return TokenRecord{}, nil, err
	}
	now := t.now()
	unused := 0
	for _, r := range all {
		if r.UsedAt == nil && now.Before(r.ExpiresAt) {
			unused++
		}
	}
	if unused >= MaxUnusedTokens {
		return TokenRecord{}, nil, errcode.New(errcode.CollectorTokenLimit, MaxUnusedTokens)
	}
	id := make([]byte, TokenIDLen)
	secret := make([]byte, TokenSecretLen)
	_, _ = rand.Read(id)
	_, _ = rand.Read(secret)
	sum := sha256.Sum256(secret)
	r := TokenRecord{ID: id, SecretSHA256: sum[:], CreatedAt: now, ExpiresAt: now.Add(ttl), NodeName: nodeName, CreatedBy: by}
	if audit != nil {
		if err := audit(r); err != nil {
			return TokenRecord{}, nil, err
		}
	}
	if err := t.st.SaveTokens(append(all, r)); err != nil {
		return TokenRecord{}, nil, err
	}
	return r, secret, nil
}

// Use checks a token and, when it is valid, calls issue with it; the
// token is marked used with issue's node ID only when issue succeeds.
// Everything runs under one lock, so a token used concurrently succeeds
// once. The checks follow contracts/collector-session.md: unknown, used,
// expired, then the secret in constant time (a wrong secret is
// ErrTokenUnknown, so a guess learns nothing).
func (t *Tokens) Use(id, secret []byte, issue func(TokenRecord) (string, error)) (TokenRecord, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	all, err := t.load()
	if err != nil {
		return TokenRecord{}, err
	}
	i := slices.IndexFunc(all, func(r TokenRecord) bool { return subtle.ConstantTimeCompare(r.ID, id) == 1 })
	if i < 0 {
		return TokenRecord{}, ErrTokenUnknown
	}
	r := all[i]
	now := t.now()
	switch {
	case r.UsedAt != nil:
		return r, ErrTokenUsed
	case !now.Before(r.ExpiresAt):
		return r, ErrTokenExpired
	}
	sum := sha256.Sum256(secret)
	if subtle.ConstantTimeCompare(sum[:], r.SecretSHA256) != 1 {
		return r, ErrTokenUnknown
	}
	node, err := issue(r)
	if err != nil {
		return r, err
	}
	r.UsedAt, r.NodeID = &now, node
	all[i] = r
	if err := t.st.SaveTokens(all); err != nil {
		return r, err
	}
	return r, nil
}

// Cleanup deletes used and expired tokens older than TokenRetention and
// returns how many were removed.
func (t *Tokens) Cleanup() (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	all, err := t.load()
	if err != nil {
		return 0, err
	}
	now := t.now()
	keep := all[:0]
	for _, r := range all {
		end := r.ExpiresAt
		if r.UsedAt != nil {
			end = *r.UsedAt
		}
		if (r.UsedAt != nil || !now.Before(r.ExpiresAt)) && now.Sub(end) >= TokenRetention {
			continue
		}
		keep = append(keep, r)
	}
	n := len(all) - len(keep)
	if n == 0 {
		return 0, nil
	}
	return n, t.st.SaveTokens(keep)
}

// List returns every token record.
func (t *Tokens) List() ([]TokenRecord, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.load()
}

func (t *Tokens) load() ([]TokenRecord, error) {
	all, err := t.st.Tokens()
	if err != nil {
		return nil, err
	}
	return slices.Clone(all), nil
}
