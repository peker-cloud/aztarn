// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hep

import (
	"bytes"
	"testing"
)

// Requirements: 012/FR-004
func FuzzHEPDecode(f *testing.F) {
	v3, _ := Encode(full("192.0.2.1", "192.0.2.2"))
	v6, _ := Encode(full("2001:db8::1", "2001:db8::2"))
	v2, _ := EncodeV2(full("192.0.2.1", "192.0.2.2"))
	f.Add(v3)
	f.Add(v6)
	f.Add(v2)
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := Decode(data)
		if err != nil || p.Version != 3 {
			return
		}
		b, err := Encode(p)
		if err != nil {
			return // a decoded packet with an over-long field set
		}
		q, err := Decode(b)
		if err != nil {
			t.Fatalf("re-encoded packet does not decode: %v", err)
		}
		if q.Src != p.Src || q.Dst != p.Dst || q.SrcPort != p.SrcPort || !q.Time.Equal(p.Time) || !bytes.Equal(q.Payload, p.Payload) {
			t.Fatalf("round trip changed the packet:\n%+v\n%+v", p, q)
		}
	})
}
