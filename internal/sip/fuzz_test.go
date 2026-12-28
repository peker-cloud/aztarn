// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sip_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/internal/sip"
)

// goldenSeeds adds every payload of one kind from the golden captures.
func goldenSeeds(f *testing.F, kind string) {
	caps, _ := filepath.Glob(filepath.Join("..", "..", "testdata", "golden", "*", "capture.pcapng"))
	for _, c := range caps {
		seeds, err := golden.ExtractSeeds(c)
		if err != nil {
			f.Fatalf("%s: %v", c, err)
		}
		for _, s := range seeds[kind] {
			f.Add(s)
		}
	}
}

// FuzzSIP checks that sip.Parse never panics, never reads past its input and
// returns slices inside it, and that a parsed message parses again to the
// same length.
//
// Requirements: 001/FR-006
func FuzzSIP(f *testing.F) {
	goldenSeeds(f, golden.SeedSIP)
	f.Add(sip.CRLF(sip.Invite))
	f.Add(sip.CRLF("SIP/2.0 200 OK\ni: x\nCSeq: 1 BYE\nl: 0\n\n"))
	f.Add(sip.CRLF("SIP/2.0 200 OK\nf: \"a\\\"<\" <sip:a>;tag=1\ni: x\nCSeq: 1 BYE\n\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		var m sip.Message
		for _, stream := range []bool{false, true} {
			n, err := sip.Parse(b, &m, sip.Limits{}, stream)
			if err != nil {
				sip.FindCallID(b)
				continue
			}
			if n <= 0 || n > len(b) || !bytes.Equal(m.Raw, b[:n]) {
				t.Fatalf("n=%d len=%d", n, len(b))
			}
			for _, s := range [][]byte{m.CallID, m.FromURI, m.FromTag, m.ToURI, m.ToTag, m.ViaBranch, m.Body} {
				if len(s) > 0 && !within(b, s) {
					t.Fatalf("slice %q is outside the input", s)
				}
			}
			var again sip.Message
			if n2, err := sip.Parse(b[:n], &again, sip.Limits{}, stream); err != nil || n2 != n {
				t.Fatalf("reparse: n=%d err=%v, first n=%d", n2, err, n)
			}
		}
	})
}

func within(outer, inner []byte) bool {
	if len(inner) == 0 {
		return true
	}
	o0 := &outer[0]
	return &inner[0] == o0 || bytes.Contains(outer, inner)
}
