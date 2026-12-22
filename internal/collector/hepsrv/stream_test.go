// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/peker-cloud/aztarn/internal/hep"
)

// Requirements: 002/FR-002
func TestStreamReader(t *testing.T) {
	one, two := encode(t, sipPacket()), encode(t, sipPacket())
	r := NewStreamReader(bytes.NewReader(append(append([]byte(nil), one...), two...)))
	for i, want := range [][]byte{one, two} {
		got, err := r.Next()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	if _, err := r.Next(); err != io.EOF {
		t.Fatalf("end: %v", err)
	}

	v2 := sipPacket()
	v2.Version = 2
	for name, in := range map[string][]byte{
		"HEP v2 over TCP": encode(t, v2),
		"wrong magic":     append([]byte("HEP2"), one[4:]...),
		"length below 6":  []byte("HEP3\x00\x05"),
		"short header":    []byte("HEP3\x00"),
		"short packet":    one[:len(one)-1],
		"garbage":         []byte("GET / HTTP/1.1\r\n\r\n"),
	} {
		if _, err := NewStreamReader(bytes.NewReader(in)).Next(); !errors.Is(err, ErrStream) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The 16-bit length bounds every packet at 64 KiB.
	big := append([]byte("HEP3\xff\xff"), make([]byte, 0xffff-6)...)
	if b, err := NewStreamReader(bytes.NewReader(big)).Next(); err != nil || len(b) != hep.MaxSize {
		t.Errorf("largest packet: %d %v", len(b), err)
	}
}

func FuzzHEPStream(f *testing.F) {
	f.Add(encode(f, sipPacket()))
	f.Add([]byte("HEP3\x00\x06HEP3\x00\x07x"))
	f.Add([]byte("HEP3\xff\xff"))
	srcs := mustSources(f)
	f.Fuzz(func(t *testing.T, in []byte) {
		r := NewStreamReader(bytes.NewReader(in))
		total := 0
		for {
			b, err := r.Next()
			if err != nil {
				if err != io.EOF && !errors.Is(err, ErrStream) {
					t.Fatalf("unexpected error %v", err)
				}
				break
			}
			if len(b) < headerLen || len(b) > hep.MaxSize || string(b[:4]) != "HEP3" {
				t.Fatalf("bad packet of %d bytes", len(b))
			}
			total += len(b)
			if p, src, reason := Check(b, keyedAddr, srcs); reason == "" {
				Normalize(p, src)
			}
		}
		if total > len(in) {
			t.Fatal("more bytes out than in")
		}
	})
}
