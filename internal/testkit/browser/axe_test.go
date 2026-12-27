// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package browser

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// Requirements: 005/FR-006
func TestVendoredAxe(t *testing.T) {
	if d := sha256.Sum256([]byte(axe)); hex.EncodeToString(d[:]) != axeSHA256 {
		t.Fatal("vendor/axe.min.js is not the file that vendor/README.md names")
	}
}
