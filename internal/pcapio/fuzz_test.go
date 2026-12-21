// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pcapio

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// Requirements: 012/FR-004
func FuzzPcapng(f *testing.F) {
	f.Add(pcapFile(binary.LittleEndian, false, 1, []byte{1, 2, 3}))
	f.Add(pcapFile(binary.BigEndian, true, 113, []byte{9}))
	ng := append(ngSHB(binary.BigEndian, "c"), ngIDB(binary.BigEndian, 1, 6, "eth0")...)
	ng = append(ng, ngEPB(binary.BigEndian, 0, 1, []byte{1, 2}, "x")...)
	f.Add(ng)
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := NewReader(bytes.NewReader(data))
		if err != nil {
			return
		}
		for range 10000 {
			p, err := r.Next()
			if err != nil {
				return
			}
			if p.Interface < 0 || p.Interface >= len(r.Interfaces()) || len(p.Data) > MaxBlockSize {
				t.Fatalf("inconsistent packet %+v", p)
			}
		}
	})
}
