// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package status

import (
	"encoding/json"
	"testing"
)

// Requirements: 001/FR-025
func FuzzStatusRequest(f *testing.F) {
	for _, s := range []string{`{"v":1,"cmd":"status"}`, `{"v":1,"cmd":"diag"}` + "\n", `{"v":1}`, `{`, `[]`, `{"v":1e400,"cmd":"status"}`, "\x00\xff"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, line []byte) {
		r, err := ParseRequest(line)
		if err != nil {
			if r != (Request{}) {
				t.Fatalf("partial request on error: %+v", r)
			}
			return
		}
		if r.V != Version || (r.Cmd != CmdStatus && r.Cmd != CmdDiag) {
			t.Fatalf("accepted %+v", r)
		}
		// An accepted request survives a round trip.
		b, _ := json.Marshal(r)
		if r2, err := ParseRequest(b); err != nil || r2 != r {
			t.Fatalf("round trip %+v %v", r2, err)
		}
	})
}
