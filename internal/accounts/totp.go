// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238, and what phone applications accept
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Second factor (R-04): TOTP of RFC 6238 with SHA-1, 6 digits and periods of
// 30 seconds, which is what phone applications accept.
const (
	factorBytes   = 20
	period        = 30 // seconds
	digits        = 6
	recoveryCodes = 10
	recoveryBytes = 10

	enrolFor  = 15 * time.Minute
	maxEnrols = 1000
)

var base32Text = base32.StdEncoding.WithPadding(base32.NoPadding)

// codeOf returns the code of a period.
func codeOf(secret []byte, step int64) string {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(step))
	h := hmac.New(sha1.New, secret)
	_, _ = h.Write(b[:])
	sum := h.Sum(nil)
	n := binary.BigEndian.Uint32(sum[sum[len(sum)-1]&0xf:]) & 0x7fffffff
	return fmt.Sprintf("%0*d", digits, n%1_000_000)
}

// accepts looks for a code in the current period, the previous and the next
// one, after the last one that was used, and returns its period.
func (f *Factor) accepts(code string, now time.Time) (step int64, ok bool) {
	at := now.Unix() / period
	for s := at - 1; s <= at+1; s++ {
		if subtle.ConstantTimeCompare([]byte(codeOf(f.Secret, s)), []byte(code)) == 1 && s > f.LastStep {
			step, ok = s, true
		}
	}
	return step, ok
}

// cleanCode takes out what people type between the digits.
func cleanCode(s string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "", "\u00a0", "").Replace(s))
}

func newRecovery() (codes []string, hashes [][]byte) {
	for range recoveryCodes {
		c := readable(recoveryBytes)
		sum := sha256.Sum256([]byte(cleanCode(c)))
		codes, hashes = append(codes, c), append(hashes, sum[:])
	}
	return codes, hashes
}

// enrolment is a second factor that is not confirmed yet.
type enrolment struct {
	secret []byte
	at     time.Time
}

// Enrolment is what a phone application needs.
type Enrolment struct {
	Key string // for whoever cannot read the QR code
	URL string // otpauth
}

// Enrolment begins the second factor of a session, or returns the one that
// it began: opening the page again must not change what the phone has.
func (s *Store) Enrolment(session, id string) (*Enrolment, error) {
	u, err := s.User(id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.o.Clock.Now()
	e, ok := s.enrol[session]
	if !ok || now.Sub(e.at) >= enrolFor {
		if len(s.enrol) >= maxEnrols {
			oldest := slices.MinFunc(slices.Collect(maps.Keys(s.enrol)), func(a, b string) int { return s.enrol[a].at.Compare(s.enrol[b].at) })
			delete(s.enrol, oldest)
		}
		e = enrolment{secret: make([]byte, factorBytes), at: now}
		_, _ = rand.Read(e.secret)
		s.enrol[session] = e
	}
	key := base32Text.EncodeToString(e.secret)
	v := url.Values{"secret": {key}, "issuer": {"Aztarn"}}
	return &Enrolment{Key: group(key), URL: "otpauth://totp/" + url.PathEscape("Aztarn:"+u.Name) + "?" + v.Encode()}, nil
}

func (s *Store) forgetEnrolments() {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.enrol, func(_ string, e enrolment) bool { return s.o.Clock.Now().Sub(e.at) >= enrolFor })
}
