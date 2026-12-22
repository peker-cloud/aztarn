// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package enroll

import (
	"bytes"
	"testing"
)

// FuzzToken checks that the decoder never panics and that every accepted
// token encodes back to the same string.
//
// Requirements: 001/FR-017
func FuzzToken(f *testing.F) {
	t := &Token{ID: []byte("id"), Secret: bytes.Repeat([]byte{1}, SecretLen), Address: "collector.example.com:9060"}
	f.Add(t.Encode())
	f.Add("")
	f.Add("AQ")
	f.Fuzz(func(_ *testing.T, s string) {
		tok, err := DecodeToken(s)
		if err != nil {
			return
		}
		if tok.Encode() != s {
			panic("token does not round-trip")
		}
	})
}
