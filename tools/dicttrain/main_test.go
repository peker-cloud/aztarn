// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"os"
	"testing"
)

// Requirements: 003/FR-003
func TestUnlinkAddresses(t *testing.T) {
	b, err := os.ReadFile("../../internal/calldetail/dict/0001.zdict")
	if err != nil {
		t.Fatal(err)
	}
	joined := "x@198" + ".ua y@sip.example.com"
	n := len(b) - 100
	copy(b[n:], "\x00"+joined+"\x00")
	size := len(b)
	if err := unlinkAddresses(b); err != nil {
		t.Fatal(err)
	}
	if want := "\x00x 198.ua y@sip.example.com\x00"; len(b) != size || !bytes.HasPrefix(b[n:], []byte(want)) {
		t.Errorf("%q, want %q", b[n:n+len(want)], want)
	}
	if unlinkAddresses([]byte("not a dictionary")) == nil {
		t.Error("accepted without tables")
	}
}
