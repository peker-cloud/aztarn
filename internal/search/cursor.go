// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// A cursor is, in base64url: the format version, the range, the position,
// the size of the next step, the fingerprint of the request, and an
// HMAC-SHA-256 over all of it. Times are microseconds since 1970.
const (
	cursorVersion = 1
	cursorBody    = 1 + 8 + 8 + 8 + 1 + 16 + 8 + sha256.Size
	cursorSize    = cursorBody + sha256.Size

	// A cursor of SignOffset: version, position and fingerprint.
	offsetVersion = 2
	offsetBody    = 1 + 8 + sha256.Size
)

// Key signs cursors, so that nobody can start a search at a later page,
// where it leaves no access record (R-08).
type Key [32]byte

// LoadKey reads the key of the state directory and creates it when it is
// missing or cannot be used, which only ends the cursors in use.
func LoadKey(s state.State) (k Key, err error) {
	b, err := s.ReadSecret(state.FileCursorKey)
	if err == nil && len(b) == len(k) {
		return Key(b), nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return k, fmt.Errorf("search: %w", err)
	}
	_, _ = rand.Read(k[:])
	if err := s.WriteSecret(state.FileCursorKey, k[:]); err != nil {
		return k, fmt.Errorf("search: %w", err)
	}
	return k, nil
}

// position is where a search continues: everything from Upper to the end of
// the range was returned, and so were the calls before After.
type position struct {
	Range query.Range
	Upper time.Time       // exclusive
	After *storage.Cursor // calls that start just below Upper; nil when none was returned there
	Step  time.Duration
}

// request identifies what a cursor belongs to.
type request struct {
	endpoint string
	identity string // kind and ID
	query    string // canonical
	rng      query.RangeText
}

func (r *request) fingerprint() [sha256.Size]byte {
	return fingerprint(r.endpoint, r.identity, r.query, r.rng.From, r.rng.To, r.rng.Last, r.rng.Zone)
}

func fingerprint(parts ...string) [sha256.Size]byte {
	h := sha256.New()
	for _, s := range parts {
		_ = binary.Write(h, binary.BigEndian, uint64(len(s)))
		h.Write([]byte(s))
	}
	return [sha256.Size]byte(h.Sum(nil))
}

func (k *Key) sign(p *position, r *request) string {
	b := make([]byte, 0, cursorSize)
	b = append(b, cursorVersion)
	at := func(t time.Time) { b = binary.BigEndian.AppendUint64(b, uint64(t.UnixMicro())) }
	at(p.Range.From)
	at(p.Range.To)
	at(p.Upper)
	var id writeq.UUID
	after := byte(0)
	if p.After != nil {
		after, id = 1, p.After.UUID
	}
	b = append(append(b, after), id[:]...)
	b = binary.BigEndian.AppendUint64(b, uint64(p.Step.Microseconds()))
	fp := r.fingerprint()
	b = append(b, fp[:]...)
	return base64.RawURLEncoding.EncodeToString(k.mac(b))
}

// SignOffset makes a cursor for a list that is read by its position, such as
// the matches of a deep search. parts identify the request.
func (k *Key) SignOffset(n int64, parts ...string) string {
	b := binary.BigEndian.AppendUint64([]byte{offsetVersion}, uint64(n))
	fp := fingerprint(parts...)
	return base64.RawURLEncoding.EncodeToString(k.mac(append(b, fp[:]...)))
}

// OpenOffset reads a cursor of SignOffset with the same parts. Every other
// text is refused with AZ-1306.
//
//aztarn:parser
func (k *Key) OpenOffset(text string, parts ...string) (int64, error) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || len(b) != offsetBody+sha256.Size || !hmac.Equal(k.mac(b[:offsetBody:offsetBody]), b) || b[0] != offsetVersion {
		return 0, errcode.New(errcode.SearchCursorInvalid)
	}
	if fp := fingerprint(parts...); !hmac.Equal(fp[:], b[9:offsetBody]) {
		return 0, errcode.New(errcode.SearchCursorInvalid)
	}
	return int64(binary.BigEndian.Uint64(b[1:])), nil
}

// mac appends the signature of b.
func (k *Key) mac(b []byte) []byte {
	m := hmac.New(sha256.New, k[:])
	m.Write(b)
	return m.Sum(b)
}

// open reads a cursor of the same request. Every other text is refused with
// AZ-1306.
//
//aztarn:parser
func (k *Key) open(text string, r *request) (*position, error) {
	bad := errcode.New(errcode.SearchCursorInvalid)
	if len(text) != base64.RawURLEncoding.EncodedLen(cursorSize) {
		return nil, bad
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || !hmac.Equal(k.mac(b[:cursorBody:cursorBody]), b) || b[0] != cursorVersion {
		return nil, bad
	}
	fp := r.fingerprint()
	if !hmac.Equal(fp[:], b[cursorBody-sha256.Size:cursorBody]) {
		return nil, bad
	}
	num := func(i int) int64 { return int64(binary.BigEndian.Uint64(b[i:])) }
	at := func(i int) time.Time { return time.UnixMicro(num(i)).UTC() }
	p := &position{Range: query.Range{From: at(1), To: at(9)}, Upper: at(17), Step: time.Duration(num(42)) * time.Microsecond}
	if b[25] == 1 {
		p.After = &storage.Cursor{Start: p.Upper.Add(-time.Microsecond), UUID: writeq.UUID(b[26:42])}
	}
	return p, nil
}
