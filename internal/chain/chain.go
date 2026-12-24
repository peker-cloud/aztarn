// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package chain links the lines of append-only files: each record holds the
// SHA-256 of the line before it, so that one that was removed or edited
// shows. The audit of administrative actions (spec 002 R-16) and the access
// record (spec 004 R-21) use it.
package chain

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
)

// Link is the SHA-256 of a line without its end. The first record of all
// holds the zero value.
type Link [sha256.Size]byte

// Of returns the link to a line.
func Of(line []byte) Link { return sha256.Sum256(line) }

// String is the form that a record holds.
func (l Link) String() string { return hex.EncodeToString(l[:]) }

// Last returns the link to the last line of a file; ok is false when it has
// none.
func Last(b []byte) (l Link, ok bool) {
	b = bytes.TrimRight(b, "\n")
	if len(b) == 0 {
		return l, false
	}
	return Of(b[bytes.LastIndexByte(b, '\n')+1:]), true
}

// Verify checks that every line of a file, named name, decodes and holds the
// link to the one before it, and moves prev and records on. decode returns
// the link that a line holds. The result says where the first break is;
// empty when there is none.
func Verify(r io.Reader, name string, longest int, decode func(line []byte) (prev string, err error), prev *Link, records *int) string {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), longest)
	for n := 1; sc.Scan(); n++ {
		held, err := decode(sc.Bytes())
		if err != nil {
			return fmt.Sprintf("%s:%d: record does not decode", name, n)
		}
		if held != prev.String() {
			return fmt.Sprintf("%s:%d: chain broken (a record was removed or edited)", name, n)
		}
		*prev = Of(sc.Bytes())
		*records++
	}
	if err := sc.Err(); err != nil {
		return fmt.Sprintf("%s: %v", name, err)
	}
	return ""
}
