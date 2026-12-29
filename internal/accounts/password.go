// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed" // the list of common passwords
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Parameters of argon2id (R-03), written with each hash so that they can
// grow.
const (
	hashTime    = 2
	hashMemory  = 19 << 10 // KiB
	hashThreads = 1
	saltBytes   = 16
	sumBytes    = 32

	// MinPassword is the only rule of composition.
	MinPassword = 12
	maxPassword = 1024 // bytes

	hashesAtOnce = 2 // 38 MiB at most
	hashesInLine = 100
	hashWait     = 5 * time.Second
)

// passwordHash is a hash with what it was made with.
type passwordHash struct {
	time, memory uint32
	threads      uint8
	salt, sum    []byte
}

func (h *passwordHash) String() string {
	e := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, h.memory, h.time, h.threads, e.EncodeToString(h.salt), e.EncodeToString(h.sum))
}

var errHash = errors.New("the hash of the password is not valid")

// parseHash reads a hash. What it asks for is bounded: a file must not be
// able to take the memory of the server.
func parseHash(s string) (*passwordHash, error) {
	f := strings.Split(s, "$")
	if len(f) != 6 || f[0] != "" || f[1] != "argon2id" || f[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return nil, errHash
	}
	h := &passwordHash{}
	if n, err := fmt.Sscanf(f[3], "m=%d,t=%d,p=%d", &h.memory, &h.time, &h.threads); err != nil || n != 3 ||
		h.memory < 8 || h.memory > 256<<10 || h.time < 1 || h.time > 16 || h.threads < 1 || h.threads > 16 {
		return nil, errHash
	}
	var err, err2 error
	h.salt, err = base64.RawStdEncoding.DecodeString(f[4])
	h.sum, err2 = base64.RawStdEncoding.DecodeString(f[5])
	if err != nil || err2 != nil || len(h.salt) < 8 || len(h.salt) > 64 || len(h.sum) != sumBytes {
		return nil, errHash
	}
	return h, nil
}

// old tells that the parameters grew since.
func (h *passwordHash) old() bool {
	return h.memory < hashMemory || h.time < hashTime || h.threads != hashThreads
}

// decoy is what a password is compared with when there is no account: the
// same work, and never a match.
var decoy = &passwordHash{time: hashTime, memory: hashMemory, threads: hashThreads, salt: make([]byte, saltBytes), sum: make([]byte, sumBytes)}

// hasher bounds the work of passwords, so that many sign-ins at once do not
// take resources from the calls that arrive.
type hasher struct {
	clk     clock.Clock
	slots   chan struct{}
	waiting atomic.Int64
	work    func(password, salt []byte, time, memory uint32, threads uint8, keyLen uint32) []byte
}

func newHasher(clk clock.Clock) *hasher {
	return &hasher{clk: clk, slots: make(chan struct{}, hashesAtOnce), work: argon2.IDKey}
}

// enter waits for a place. AZ-1702 tells that there was none.
func (h *hasher) enter(ctx context.Context) error {
	select {
	case h.slots <- struct{}{}:
		return nil
	default:
	}
	if h.waiting.Add(1) > hashesInLine {
		h.waiting.Add(-1)
		return errcode.New(errcode.SignInBusy)
	}
	defer h.waiting.Add(-1)
	t := h.clk.NewTimer(hashWait)
	defer t.Stop()
	select {
	case h.slots <- struct{}{}:
		return nil
	case <-t.C():
		return errcode.New(errcode.SignInBusy)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// matches tells whether a password is that of a hash.
func (h *hasher) matches(ctx context.Context, password string, p *passwordHash) (bool, error) {
	if err := h.enter(ctx); err != nil {
		return false, err
	}
	defer func() { <-h.slots }()
	if len(password) > maxPassword {
		password = password[:maxPassword] // which is no password: see CheckPassword
	}
	sum := h.work([]byte(password), p.salt, p.time, p.memory, p.threads, sumBytes)
	return subtle.ConstantTimeCompare(sum, p.sum) == 1 && p != decoy, nil
}

// make returns the hash of a new password.
func (h *hasher) make(ctx context.Context, password string) (string, error) {
	if err := h.enter(ctx); err != nil {
		return "", err
	}
	defer func() { <-h.slots }()
	p := &passwordHash{time: hashTime, memory: hashMemory, threads: hashThreads, salt: make([]byte, saltBytes)}
	_, _ = rand.Read(p.salt)
	p.sum = h.work([]byte(password), p.salt, p.time, p.memory, p.threads, sumBytes)
	return p.String(), nil
}

//go:embed common.txt.gz
var common []byte

// isCommon looks for a password in the list, which is read for each question
// and not kept: a new password is rare.
func isCommon(password string) bool {
	z, err := gzip.NewReader(bytes.NewReader(common))
	if err != nil {
		return false
	}
	want := strings.ToLower(password)
	for l := bufio.NewScanner(z); l.Scan(); {
		if l.Text() == want {
			return true
		}
	}
	return false
}

func notAccepted(key string, args ...any) error {
	return errcode.New(errcode.PasswordNotAccepted, errcode.Say(key, args...))
}

// CheckPassword tells why somebody cannot have a password: AZ-1703 with the
// reason, or nil.
func CheckPassword(name, password string) error {
	low, n := strings.ToLower(password), utf8.RuneCountInString(password)
	switch {
	case !utf8.ValidString(password):
		return notAccepted(i18n.Key("accounts.password.text"))
	case n < MinPassword:
		return notAccepted(i18n.Key("accounts.password.short"), MinPassword)
	case len(password) > maxPassword:
		return notAccepted(i18n.Key("accounts.password.long"), maxPassword)
	case utf8.RuneCountInString(strings.ReplaceAll(low, fold(name), "")) < MinPassword/2:
		return notAccepted(i18n.Key("accounts.password.name"))
	case repeats(low):
		return notAccepted(i18n.Key("accounts.password.repeats"))
	case isCommon(password):
		return notAccepted(i18n.Key("accounts.password.common"))
	}
	return nil
}

// repeats tells whether a text is a sequence of up to 4 characters, again
// and again.
func repeats(s string) bool {
	r := []rune(s)
	for unit := 1; unit <= 4 && unit*3 <= len(r); unit++ {
		same := true
		for i := unit; i < len(r) && same; i++ {
			same = r[i] == r[i-unit]
		}
		if same {
			return true
		}
	}
	return false
}

// readable writes random bytes as groups that a person can copy.
func readable(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return group(strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)))
}

func group(s string) string {
	var out []string
	for ; len(s) > 4; s = s[4:] {
		out = append(out, s[:4])
	}
	return strings.Join(append(out, s), "-")
}

// oneTime returns a one-time password: 100 random bits.
func oneTime() string { return readable(13)[:24] }
