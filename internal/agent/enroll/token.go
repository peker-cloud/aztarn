// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package enroll

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Token layout (agent-protocol.md, Enrollment token): base64url without
// padding of
//
//	version (1 byte, 1) | id length (1) | id | secret (32) | CA pin (32) | address length (1) | address
//
// The pin is the SHA-256 of the collector CA's SubjectPublicKeyInfo.
const (
	tokenVersion = 1
	SecretLen    = 32
	PinLen       = sha256.Size
	MaxTokenID   = 64
)

// Token is a decoded enrollment token. The secret is never logged:
// String hides it.
type Token struct {
	ID      []byte
	Secret  []byte
	Pin     [PinLen]byte
	Address string // host:port of the collector's enrollment endpoint; may be empty
}

// ErrToken is returned for any malformed token.
var ErrToken = errors.New("enroll: malformed token")

// DecodeToken parses the token printed by the collector.
func DecodeToken(s string) (*Token, error) {
	// The decoder skips CR and LF; a token is one canonical string, so
	// any character outside the base64url alphabet is refused.
	if strings.ContainsAny(s, "\r\n") {
		return nil, ErrToken
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		return nil, ErrToken
	}
	if len(b) < 2 || b[0] != tokenVersion {
		return nil, ErrToken
	}
	idLen := int(b[1])
	b = b[2:]
	if idLen == 0 || idLen > MaxTokenID || len(b) < idLen+SecretLen+PinLen+1 {
		return nil, ErrToken
	}
	t := &Token{ID: append([]byte(nil), b[:idLen]...)}
	b = b[idLen:]
	t.Secret = append([]byte(nil), b[:SecretLen]...)
	b = b[SecretLen:]
	copy(t.Pin[:], b[:PinLen])
	b = b[PinLen:]
	addrLen := int(b[0])
	b = b[1:]
	if len(b) != addrLen {
		return nil, ErrToken
	}
	t.Address = string(b)
	return t, nil
}

// Encode returns the token string (the collector side, and tests).
func (t *Token) Encode() string {
	b := []byte{tokenVersion, byte(len(t.ID))}
	b = append(b, t.ID...)
	b = append(b, t.Secret...)
	b = append(b, t.Pin[:]...)
	b = append(b, byte(len(t.Address)))
	b = append(b, t.Address...)
	return base64.RawURLEncoding.EncodeToString(b)
}

// String hides the secret.
func (t *Token) String() string {
	return fmt.Sprintf("token %x (secret hidden) for %s", t.ID, t.Address)
}

// Pin returns the pin of a CA certificate.
func Pin(ca *x509.Certificate) [PinLen]byte { return sha256.Sum256(ca.RawSubjectPublicKeyInfo) }
