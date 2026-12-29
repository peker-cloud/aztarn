// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Limits of data-model.md API token.
const (
	MinTokenTTL     = time.Hour
	MaxTokenTTL     = 365 * 24 * time.Hour
	DefaultTokenTTL = 90 * 24 * time.Hour
	// TokenRetention is how long a token is listed after its end.
	TokenRetention  = 90 * 24 * time.Hour
	MaxTokenRecords = 1000
	// TokenNotice is how long before its end a token is pointed out.
	TokenNotice  = 14 * 24 * time.Hour
	maxTokenName = 64
	maxNodeName  = 255

	tokenPrefix = "aztapi_"
	idBytes     = 8
	secretBytes = 32
	tokenLength = len(tokenPrefix) + 2*idBytes + 1 + 2*secretBytes

	sweepEvery = time.Second     // so that an expiry ends streams within FR-036
	useEvery   = 5 * time.Minute // how often the times of use are written
)

// TokenState is a state of data-model.md API token.
type TokenState string

// Token states.
const (
	TokenValid   TokenState = "valid"
	TokenExpired TokenState = "expired"
	TokenRevoked TokenState = "revoked"
)

// Reasons of OnEnd that are not states: the secret or the permissions were
// replaced and the token goes on, or an expired token is no longer listed.
const (
	TokenRenewed   TokenState = "renewed"
	TokenChanged   TokenState = "permissions_changed" // and what is left running needs one that is gone
	TokenForgotten TokenState = "forgotten"
)

// Reasons for which something of a person ends (008 R-16). They are told
// through the same functions as those of a token.
const (
	UserDisabled TokenState = "disabled"
	UserDeleted  TokenState = "deleted"
	UserSecret   TokenState = "credentials_changed" // another password, or a second factor removed
	UserLimits   TokenState = "limits_changed"
	// UserWithdrawn: their provider does not let them in any more.
	UserWithdrawn TokenState = "withdrawn"
)

// Forever tells that what belongs only to the identity is of nobody.
func (s TokenState) Forever() bool {
	return s == TokenRevoked || s == TokenForgotten || s == UserDeleted
}

// Token is an API token. Its secret is not kept anywhere.
type Token struct {
	ID           string            `json:"id"` // 8 bytes in hexadecimal
	SecretSHA256 []byte            `json:"secret_sha256"`
	Name         string            `json:"name"`
	Owner        string            `json:"owner,omitempty"` // ID of an account (008); none for a program
	Permissions  []Permission      `json:"permissions"`
	Tenants      []string          `json:"tenants,omitempty"` // with trunks and nodes, what it is limited to (008); without any, nothing
	Trunks       []string          `json:"trunks,omitempty"`
	Nodes        []string          `json:"nodes,omitempty"`
	CreatedAt    time.Time         `json:"created_at"`
	CreatedBy    state.Actor       `json:"created_by"`
	ExpiresAt    time.Time         `json:"expires_at"`
	Revoked      *state.Revocation `json:"revoked,omitempty"`
	Generation   int               `json:"generation,omitempty"` // one more for each renewal
	RenewedAt    *time.Time        `json:"renewed_at,omitempty"`
	RenewedBy    *state.Actor      `json:"renewed_by,omitempty"`
	// RightsGeneration is one more for each change of the permissions, which
	// is not one of the secret.
	RightsGeneration int `json:"rights_generation,omitempty"`

	LastUsedAt *time.Time `json:"-"`

	scope Scope
	ended bool // the functions of OnEnd were called
	// stopped tells that they were called because of the owner.
	stopped bool
}

// State tells whether the token can be used at a time.
func (t *Token) State(now time.Time) TokenState {
	switch {
	case t.Revoked != nil:
		return TokenRevoked
	case !now.Before(t.ExpiresAt):
		return TokenExpired
	}
	return TokenValid
}

// check applies the rules of data-model.md and completes the token.
func (t *Token) check() error {
	if b, err := hex.DecodeString(t.ID); err != nil || len(b) != idBytes || len(t.SecretSHA256) != sha256.Size {
		return errors.New("the ID or the hash of a token is not valid")
	}
	if b, err := hex.DecodeString(t.Owner); err != nil || t.Owner != "" && len(b) != idBytes {
		return errors.New("the owner of a token is not valid")
	}
	if t.Generation < 0 || t.RightsGeneration < 0 {
		return errors.New("the generation of a token is not valid")
	}
	if n := utf8.RuneCountInString(t.Name); n < 1 || n > maxTokenName || strings.TrimSpace(t.Name) != t.Name || strings.ContainsFunc(t.Name, func(r rune) bool { return !unicode.IsPrint(r) || r == utf8.RuneError }) {
		return refused(i18n.Key("api_token.error.name"), maxTokenName)
	}
	if len(t.Permissions) == 0 {
		return refused(i18n.Key("api_token.error.no_permission"))
	}
	for _, p := range t.Permissions {
		if !slices.Contains(Permissions, p) {
			return refused(i18n.Key("api_token.error.permission"), strconv.Quote(string(p)))
		}
		if m := Missing(t.Permissions, p); len(m) > 0 {
			return refused(i18n.Key("api_token.error.needs"), string(p), string(m[0]))
		}
	}
	t.Permissions, t.scope = Ordered(t.Permissions), Everything()
	if len(t.Tenants)+len(t.Trunks)+len(t.Nodes) > 0 {
		var err error
		if t.scope, err = Limit(t.Tenants, t.Trunks, t.Nodes); err != nil {
			return refused(i18n.Key("api_token.error.limits"), MaxNames)
		}
		l := t.scope.Limits()[0]
		t.Tenants, t.Trunks, t.Nodes = l.Tenants, l.Trunks, l.Nodes
		for _, names := range [][]string{l.Tenants, l.Trunks, l.Nodes} {
			for _, n := range names {
				if len(n) > maxNodeName || strings.ContainsFunc(n, func(r rune) bool { return !unicode.IsPrint(r) || r == utf8.RuneError }) {
					return refused(i18n.Key("api_token.error.limit_name"), strconv.Quote(n))
				}
			}
		}
	}
	return nil
}

func (t *Token) copy() Token {
	c := *t
	c.Permissions, c.Tenants, c.Trunks, c.Nodes = slices.Clone(t.Permissions), slices.Clone(t.Tenants), slices.Clone(t.Trunks), slices.Clone(t.Nodes)
	return c
}

// Tokens holds the API tokens of a collector (research R-18). They are read
// once; every change is saved before it takes effect.
type Tokens struct {
	st  state.State
	clk clock.Clock
	reg *metrics.Registry
	max func() int

	mu    sync.Mutex
	all   []*Token // in the order of their creation
	used  bool     // a time of use is not written yet
	gone  []string // no longer listed, and OnEnd does not know yet
	onEnd []ending
	// owner finds the person of a token, and onOwner passes on to them what
	// it kept.
	owner   func(id string) Owner
	onOwner []func(token, owner string)
}

type ending struct {
	kind string
	fn   func(id string, why TokenState) int
}

// OpenTokens reads the tokens of a state directory. max is api.max_tokens.
func OpenTokens(st state.State, max func() int, clk clock.Clock, reg *metrics.Registry) (*Tokens, error) {
	t := &Tokens{st: st, clk: clk, reg: reg, max: max}
	b, err := st.ReadSecret(state.FileAPITokens)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if t.all, err = parseTokens(b); err != nil {
			return nil, err
		}
	}
	for _, r := range t.all {
		r.ended = r.State(clk.Now()) != TokenValid
	}
	// The times of use only inform: without the file they are unknown.
	use := map[string]time.Time{}
	if b, err := st.ReadSecret(state.FileAPITokenUse); err == nil && json.Unmarshal(b, &use) == nil {
		for _, r := range t.all {
			if at, ok := use[r.ID]; ok {
				r.LastUsedAt = &at
			}
		}
	}
	t.count()
	return t, nil
}

// parseTokens reads the content of the token file.
func parseTokens(b []byte) (all []*Token, err error) {
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, fmt.Errorf("%s: %w", state.FileAPITokens, err)
	}
	seen := map[string]bool{}
	for i, r := range all {
		if r == nil {
			return nil, fmt.Errorf("%s: record %d is empty", state.FileAPITokens, i+1)
		}
		if err := r.check(); err != nil {
			return nil, fmt.Errorf("%s: record %d: %w", state.FileAPITokens, i+1, err)
		}
		if seen[r.ID] {
			return nil, fmt.Errorf("%s: record %d: the ID is repeated", state.FileAPITokens, i+1)
		}
		seen[r.ID] = true
	}
	return all, nil
}

func formatTokens(all []*Token) ([]byte, error) {
	b, err := json.MarshalIndent(all, "", "  ")
	return append(b, '\n'), err
}

// Restored is the token file after a restore.
type Restored struct {
	File         []byte  // nil when there are no records
	Valid        []Token // of the backup, which can be used from now on
	StillRevoked []Token // valid in the backup and revoked here since
	KeptNewer    []Token // renewed here since: the secret of the backup is not valid
	Expired      []Token // valid in the backup, and expired because this server did not know them
}

// MergeRestored joins the token file of a backup with the one of the
// installation that it replaces; nil is a file that does not exist. What was
// revoked here stays revoked, also what the backup does not know: a later
// restore of another one could bring it back otherwise (research R-18).
//
// A backup never makes a secret valid: of a token that both know, the record
// of this server stays, unless the backup has a later generation. That one,
// and a token that only the backup knows, come back expired, because nobody
// can tell whether they were renewed or revoked since (005 R-06).
func MergeRestored(here, backup []byte, now time.Time) (*Restored, error) {
	var known, all []*Token
	var err error
	if here != nil {
		if known, err = parseTokens(here); err != nil {
			return nil, fmt.Errorf("of this host: %w", err)
		}
	}
	if backup != nil {
		if all, err = parseTokens(backup); err != nil {
			return nil, fmt.Errorf("of the backup: %w", err)
		}
	}
	r := &Restored{}
	for i, b := range all {
		j := slices.IndexFunc(known, func(t *Token) bool { return t.ID == b.ID })
		if j >= 0 && known[j].Generation >= b.Generation {
			k := known[j]
			switch {
			case k.Revoked != nil && b.State(now) == TokenValid:
				r.StillRevoked = append(r.StillRevoked, k.copy())
			case k.Generation > b.Generation && b.Revoked == nil:
				r.KeptNewer = append(r.KeptNewer, k.copy())
			}
			if k.Revoked == nil {
				k.Revoked = b.Revoked // which is final
			}
			all[i] = k
			continue
		}
		if j >= 0 && known[j].Revoked != nil && b.State(now) == TokenValid {
			b.Revoked = known[j].Revoked
			r.StillRevoked = append(r.StillRevoked, b.copy())
		}
		if b.State(now) == TokenValid {
			b.ExpiresAt = now.UTC().Truncate(time.Second)
			r.Expired = append(r.Expired, b.copy())
		}
	}
	for _, k := range known {
		if k.Revoked != nil && !slices.ContainsFunc(all, func(t *Token) bool { return t.ID == k.ID }) {
			all = append(all, k)
		}
	}
	all = keep(all, now, MaxTokenRecords)
	slices.SortStableFunc(all, func(a, b *Token) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, t := range all {
		if t.State(now) == TokenValid {
			r.Valid = append(r.Valid, t.copy())
		}
	}
	if len(all) > 0 {
		r.File, err = formatTokens(all)
	}
	return r, err
}

// Kinds of what a token leaves running.
const (
	EndedStreams      = "streams"
	EndedDeepSearches = "deep_searches"
	EndedSessions     = "sessions"       // of the web interface
	EndedSaved        = "saved_searches" // the private ones, which are deleted
	EndedPreferences  = "preferences"    // likewise
)

// OnEnd registers what a token leaves running: fn ends it and returns how
// many there were. It runs when a token is revoked, expires, is renewed, is
// no longer listed, or loses the permission that it needs. kind names them.
func (t *Tokens) OnEnd(kind string, fn func(id string, why TokenState) int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onEnd = append(t.onEnd, ending{kind, fn})
}

// NewToken is what a token is created with.
type NewToken struct {
	Name        string
	Permissions []Permission // calls.view when empty
	Tenants     []string
	Trunks      []string
	Nodes       []string
	Owner       string        // ID of the account to which it belongs; none when empty
	TTL         time.Duration // DefaultTokenTTL when 0
	By          state.Actor
}

// Create makes a token and returns its text, which is not kept. audit runs
// before the token is saved; when it fails there is no token. What is not
// valid is refused with AZ-1153, and too many with AZ-1351.
func (t *Tokens) Create(n NewToken, audit func(Token) error) (Token, string, error) {
	refuse := func(err error) (Token, string, error) { return Token{}, "", badRequest(err) }
	ttl, err := lifetime(n.TTL)
	if err != nil {
		return Token{}, "", err
	}
	var random [idBytes]byte
	_, _ = rand.Read(random[:])
	id := hex.EncodeToString(random[:])
	text, hash := newSecret(id)

	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.clk.Now().UTC().Truncate(time.Second)
	r := &Token{
		ID: id, SecretSHA256: hash, Name: n.Name, Owner: n.Owner, Permissions: slices.Clone(n.Permissions),
		Tenants: slices.Clone(n.Tenants), Trunks: slices.Clone(n.Trunks), Nodes: slices.Clone(n.Nodes),
		CreatedAt: now, CreatedBy: n.By, ExpiresAt: now.Add(ttl),
	}
	if len(r.Permissions) == 0 {
		r.Permissions = []Permission{ViewCalls}
	}
	if err := r.check(); err != nil {
		return refuse(err)
	}
	switch named, err := t.fits(r, now); {
	case err != nil:
		return Token{}, "", err
	case named != "":
		return refuse(refused(i18n.Key("api_token.error.same_name")))
	}
	if limit := t.max(); t.valid(now) >= limit {
		return Token{}, "", errcode.New(errcode.APITokenLimit, limit)
	}
	if audit != nil {
		if err := audit(r.copy()); err != nil {
			return Token{}, "", err
		}
	}
	kept, gone := t.keep(now, MaxTokenRecords-1)
	if err := t.save(append(kept, r)); err != nil {
		return Token{}, "", err
	}
	t.gone = append(t.gone, gone...)
	return r.copy(), text, nil
}

// valid is how many tokens can be used.
func (t *Tokens) valid(now time.Time) (n int) {
	for _, r := range t.all {
		if r.State(now) == TokenValid {
			n++
		}
	}
	return n
}

// refusal is why a token cannot be as it was asked for, in a text that is
// translated.
type refusal struct{ errcode.Text }

func (r refusal) Error() string { return r.String() }

func refused(key string, args ...any) error { return refusal{errcode.Say(key, args...)} }

func badRequest(err error) error {
	if r, ok := errors.AsType[refusal](err); ok {
		return errcode.New(errcode.CollectorAdminBadRequest, r.Text)
	}
	return errcode.Wrap(errcode.CollectorAdminBadRequest, err, err.Error())
}

func lifetime(ttl time.Duration) (time.Duration, error) {
	ttl = cmp.Or(ttl, DefaultTokenTTL)
	if ttl < MinTokenTTL || ttl > MaxTokenTTL {
		return 0, badRequest(refused(i18n.Key("api_token.error.lifetime")))
	}
	return ttl, nil
}

// newSecret returns the text of a token with a new secret, and its hash.
func newSecret(id string) (text string, hash []byte) {
	var secret [secretBytes]byte
	_, _ = rand.Read(secret[:])
	sum := sha256.Sum256(secret[:])
	return tokenPrefix + id + "_" + hex.EncodeToString(secret[:]), sum[:]
}

// Renew gives a token another secret and expiry, and returns its text. The
// identity stays, and the previous secret ends at once with what it left
// running. An expired token can be renewed, a revoked one cannot (AZ-1404).
// audit runs before; when it fails nothing changes.
func (t *Tokens) Renew(id string, ttl time.Duration, by state.Actor, audit func(Token) error) (tok Token, text string, ended map[string]int, err error) {
	if ttl, err = lifetime(ttl); err != nil {
		return Token{}, "", nil, err
	}
	fns, r, text, err := t.renew(id, ttl, by, audit)
	if err != nil {
		return Token{}, "", nil, err
	}
	return r, text, end(fns, id, TokenRenewed), nil
}

// usedBy is the permission without which something cannot go on.
var usedBy = map[string]Permission{EndedStreams: ViewCalls, EndedDeepSearches: DeepSearch}

// SetPermissions gives a token another list of permissions, which takes
// effect with the next request. Its secret, expiry, nodes and sessions stay;
// what needed a permission that is gone ends at once. audit runs before, with
// the token before and after; when it fails nothing changes. A revoked token
// is AZ-1404, and a list that is not valid AZ-1153.
func (t *Tokens) SetPermissions(id string, list []Permission, audit func(before, after Token) error) (before, after Token, ended map[string]int, err error) {
	t.mu.Lock()
	fns, before, after, err := t.setPermissions(id, list, audit)
	t.mu.Unlock()
	if err != nil {
		return Token{}, Token{}, nil, err
	}
	fns = slices.DeleteFunc(fns, func(f ending) bool {
		p, ok := usedBy[f.kind]
		return !ok || !slices.Contains(before.Permissions, p) || slices.Contains(after.Permissions, p)
	})
	return before, after, end(fns, id, TokenChanged), nil
}

func (t *Tokens) setPermissions(id string, list []Permission, audit func(before, after Token) error) (fns []ending, before, after Token, err error) {
	i := slices.IndexFunc(t.all, func(r *Token) bool { return r.ID == id })
	if i < 0 {
		return nil, before, after, errcode.New(errcode.APITokenUnknown, id)
	}
	if t.all[i].Revoked != nil {
		return nil, before, after, errcode.New(errcode.APITokenNoRenewal, id, errcode.Say(i18n.Key("api_token.error.revoked")))
	}
	before = t.all[i].copy()
	r := t.all[i].copy()
	r.Permissions = slices.Clone(list)
	if err := r.check(); err != nil {
		return nil, before, after, badRequest(err)
	}
	if slices.Equal(r.Permissions, before.Permissions) {
		return nil, before, before, nil
	}
	r.RightsGeneration++
	if audit != nil {
		if err := audit(before, r.copy()); err != nil {
			return nil, before, after, err
		}
	}
	next := slices.Clone(t.all)
	next[i] = &r
	if err := t.save(next); err != nil {
		return nil, before, after, err
	}
	return slices.Clone(t.onEnd), before, r.copy(), nil
}

func (t *Tokens) renew(id string, ttl time.Duration, by state.Actor, audit func(Token) error) ([]ending, Token, string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.clk.Now().UTC().Truncate(time.Second)
	i := slices.IndexFunc(t.all, func(r *Token) bool { return r.ID == id })
	if i < 0 {
		return nil, Token{}, "", errcode.New(errcode.APITokenUnknown, id)
	}
	r := t.all[i].copy()
	if r.Revoked != nil {
		return nil, Token{}, "", errcode.New(errcode.APITokenNoRenewal, id, errcode.Say(i18n.Key("api_token.error.revoked")))
	}
	switch named, err := t.fits(&r, now); {
	case err != nil:
		return nil, Token{}, "", err
	case named != "":
		return nil, Token{}, "", errcode.New(errcode.APITokenNoRenewal, id, errcode.Say(i18n.Key("api_token.error.named"), named))
	}
	if limit := t.max(); r.State(now) != TokenValid && t.valid(now) >= limit {
		return nil, Token{}, "", errcode.New(errcode.APITokenLimit, limit)
	}
	text, hash := newSecret(id)
	r.SecretSHA256, r.ExpiresAt, r.RenewedAt, r.RenewedBy, r.ended = hash, now.Add(ttl), &now, &by, false
	r.Generation++
	if audit != nil {
		if err := audit(r.copy()); err != nil {
			return nil, Token{}, "", err
		}
	}
	next := slices.Clone(t.all)
	next[i] = &r
	if err := t.save(next); err != nil {
		return nil, Token{}, "", err
	}
	return slices.Clone(t.onEnd), r.copy(), text, nil
}

// keep returns the records that stay listed, and the IDs of the others whose
// end OnEnd has to know: those that were not revoked.
func (t *Tokens) keep(now time.Time, limit int) (kept []*Token, gone []string) {
	kept = keep(t.all, now, limit)
	for _, r := range t.all {
		if r.Revoked == nil && !slices.Contains(kept, r) {
			gone = append(gone, r.ID)
		}
	}
	return kept, gone
}

// unlisted tells whether a record ended TokenRetention ago. One that was
// revoked stays until it would have expired: a restored backup could bring
// it back valid otherwise.
func (t *Token) unlisted(now time.Time) bool {
	end := t.ExpiresAt
	if t.Revoked != nil && t.Revoked.At.Before(end) {
		end = t.Revoked.At
	}
	return !now.Before(t.ExpiresAt) && now.Sub(end) >= TokenRetention
}

// keep returns the records that are listed, at most limit.
func keep(all []*Token, now time.Time, limit int) []*Token {
	out := slices.DeleteFunc(slices.Clone(all), func(t *Token) bool { return t.unlisted(now) })
	over := len(out) - limit
	for _, s := range []TokenState{TokenExpired, TokenRevoked} { // the oldest first
		out = slices.DeleteFunc(out, func(t *Token) bool {
			if over <= 0 || t.State(now) != s {
				return false
			}
			over--
			return true
		})
	}
	return out
}

// Revoke ends a token now. audit runs before; when it fails the token stays
// valid. ended says how many streams and jobs it left. A token that was
// revoked already is returned as it is. An unknown one is AZ-1350.
func (t *Tokens) Revoke(id string, by state.Actor, audit func(Token) error) (tok Token, ended map[string]int, err error) {
	t.mu.Lock()
	i := slices.IndexFunc(t.all, func(r *Token) bool { return r.ID == id })
	if i < 0 {
		t.mu.Unlock()
		return Token{}, nil, errcode.New(errcode.APITokenUnknown, id)
	}
	if t.all[i].Revoked != nil {
		defer t.mu.Unlock()
		return t.all[i].copy(), nil, nil
	}
	r := t.all[i].copy()
	r.Revoked, r.ended = &state.Revocation{At: t.clk.Now().UTC().Truncate(time.Second), Actor: by.User}, true
	if audit != nil {
		err = audit(r.copy())
	}
	if err == nil {
		next := slices.Clone(t.all)
		next[i] = &r
		err = t.save(next)
	}
	fns := slices.Clone(t.onEnd)
	t.mu.Unlock()
	if err != nil {
		return Token{}, nil, err
	}
	return r.copy(), end(fns, id, TokenRevoked), nil
}

func end(fns []ending, id string, why TokenState) map[string]int {
	out := map[string]int{}
	for _, f := range fns {
		out[f.kind] += f.fn(id, why)
	}
	return out
}

// save writes the records and uses them from then on.
func (t *Tokens) save(all []*Token) error {
	b, err := formatTokens(all)
	if err == nil {
		err = t.st.WriteSecret(state.FileAPITokens, b)
	}
	if err != nil {
		return err
	}
	t.all = all
	t.count()
	return nil
}

// List returns the valid tokens, or every record, the oldest first.
func (t *Tokens) List(all bool) []Token {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := []Token{}
	for _, r := range t.all {
		if all || r.State(t.clk.Now()) == TokenValid {
			out = append(out, r.copy())
		}
	}
	return out
}

// Authenticate returns who a presented token is. Every reason for which it
// is not valid gives the same answer after the same work.
func (t *Tokens) Authenticate(text string) (*Identity, bool) {
	var secret [secretBytes]byte
	id, known := "", false
	if len(text) == tokenLength && strings.HasPrefix(text, tokenPrefix) && text[len(tokenPrefix)+2*idBytes] == '_' {
		id = text[len(tokenPrefix) : len(tokenPrefix)+2*idBytes]
		n, err := hex.Decode(secret[:], []byte(text[tokenLength-2*secretBytes:]))
		known = err == nil && n == secretBytes
	}
	sum := sha256.Sum256(secret[:])
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.clk.Now()
	var found *Token
	want := make([]byte, sha256.Size)
	for _, r := range t.all {
		if r.ID == id {
			found, want = r, r.SecretSHA256
		}
	}
	if subtle.ConstantTimeCompare(sum[:], want) != 1 || !known || found == nil || found.State(now) != TokenValid {
		return nil, false
	}
	who, _ := t.identity(found)
	if who == nil {
		return nil, false
	}
	found.LastUsedAt, t.used = &now, true
	return who, true
}

// Identity returns who a token is now, for what goes on without a new
// request: false once it is not valid.
func (t *Tokens) Identity(id string) (*Identity, bool) {
	who, _ := t.Now(id)
	return who, who != nil
}

// Used is Identity for a request that does not bring the token itself but a
// session that began with it. It counts as a use of the token.
func (t *Tokens) Used(id string) (*Identity, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.clk.Now()
	for _, r := range t.all {
		if r.ID == id && r.State(now) == TokenValid {
			who, _ := t.identity(r)
			if who != nil {
				r.LastUsedAt, t.used = &now, true
			}
			return who, who != nil
		}
	}
	return nil, false
}

// Gone tells whether what belongs only to a token is of nobody: it was
// revoked, or is no longer listed. An expired one can be renewed.
func (t *Tokens) Gone(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !slices.ContainsFunc(t.all, func(r *Token) bool { return r.ID == id && r.Revoked == nil })
}

// Run ends what expired tokens left running, and writes the times of use,
// until ctx ends.
func (t *Tokens) Run(ctx context.Context) {
	sweep, use := t.clk.NewTicker(sweepEvery), t.clk.NewTicker(useEvery)
	defer sweep.Stop()
	defer use.Stop()
	for {
		select {
		case <-ctx.Done():
			t.writeUse()
			return
		case <-sweep.C():
			t.sweep()
		case <-use.C():
			t.writeUse()
		}
	}
}

func (t *Tokens) sweep() {
	t.mu.Lock()
	var ids []string
	for _, r := range t.all {
		if !r.ended && r.State(t.clk.Now()) != TokenValid {
			r.ended = true
			ids = append(ids, r.ID)
		}
	}
	now := t.clk.Now()
	stopped := t.stopped(now)
	if slices.ContainsFunc(t.all, func(r *Token) bool { return r.unlisted(now) }) {
		if kept, gone := t.keep(now, MaxTokenRecords); t.save(kept) == nil {
			t.gone = append(t.gone, gone...)
		}
	}
	if len(ids) > 0 {
		t.count()
	}
	gone := t.gone
	t.gone = nil
	fns := slices.Clone(t.onEnd)
	t.mu.Unlock()
	for _, id := range ids {
		end(fns, id, TokenExpired)
	}
	for _, id := range stopped {
		end(fns, id, TokenStopped)
	}
	for _, id := range gone {
		end(fns, id, TokenForgotten)
	}
}

// writeUse writes the times of use to a file of their own, so that reading
// calls never rewrites the one with the hashes. A failure loses only them.
func (t *Tokens) writeUse() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.used {
		return
	}
	use := map[string]time.Time{}
	for _, r := range t.all {
		if r.LastUsedAt != nil {
			use[r.ID] = r.LastUsedAt.UTC().Truncate(time.Second)
		}
	}
	b, err := json.Marshal(use)
	if err == nil {
		err = t.st.WriteSecret(state.FileAPITokenUse, append(b, '\n'))
	}
	t.used = err != nil
}

func (t *Tokens) count() {
	n := map[TokenState]int{}
	for _, r := range t.all {
		n[r.State(t.clk.Now())]++
	}
	for _, s := range []TokenState{TokenValid, TokenExpired, TokenRevoked} {
		t.reg.Gauge("collector_api_tokens", string(s)).Set(float64(n[s]))
	}
}
