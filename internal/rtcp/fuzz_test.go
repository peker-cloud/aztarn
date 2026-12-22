// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcp

import (
	"path/filepath"
	"testing"

	"github.com/peker-cloud/aztarn/internal/golden"
)

// FuzzRTCP checks that Parse never panics and keeps its bounds.
//
// Requirements: 001/FR-013
func FuzzRTCP(f *testing.F) {
	caps, _ := filepath.Glob(filepath.Join("..", "..", "testdata", "golden", "*", "capture.pcapng"))
	for _, c := range caps {
		seeds, err := golden.ExtractSeeds(c)
		if err != nil {
			f.Fatal(err)
		}
		for _, s := range seeds[golden.SeedRTCP] {
			f.Add(s)
		}
	}
	f.Add(compound())
	f.Fuzz(func(t *testing.T, b []byte) {
		var c Compound
		for _, enc := range []bool{false, true} {
			Parse(b, &c, enc)
			if len(c.Raw) > MaxRawBytes || len(c.Reports()) > MaxReports || len(c.VoIP()) > MaxVoIP {
				t.Fatal("bounds")
			}
		}
	})
}
