// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sdp

import (
	"path/filepath"
	"testing"

	"github.com/peker-cloud/aztarn/internal/golden"
)

// FuzzSDP checks that Parse never panics and keeps its limits.
//
// Requirements: 001/FR-008
func FuzzSDP(f *testing.F) {
	caps, _ := filepath.Glob(filepath.Join("..", "..", "testdata", "golden", "*", "capture.pcapng"))
	for _, c := range caps {
		seeds, err := golden.ExtractSeeds(c)
		if err != nil {
			f.Fatal(err)
		}
		for _, s := range seeds[golden.SeedSDP] {
			f.Add(s)
		}
	}
	f.Add(crlf(offer))
	f.Fuzz(func(t *testing.T, b []byte) {
		var s Session
		if Parse(b, &s) != nil {
			return
		}
		if len(s.Media()) > MaxMedia {
			t.Fatal("media limit")
		}
		for i := range s.Media() {
			m := &s.Media()[i]
			if m.attrs > MaxAttributes || len(m.RTPMaps()) > MaxRTPMaps || len(m.SSRCs()) > MaxSSRCs {
				t.Fatal("attribute limit")
			}
			for _, pt := range m.Formats() {
				m.ClockRate(pt)
			}
		}
	})
}
