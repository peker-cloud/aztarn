// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package flow

import (
	"hash/fnv"
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/rtp"
)

// Requirements: 001/FR-012
func TestFingerprint(t *testing.T) {
	f := Fingerprint{Want: 3}
	payload := []byte("audio frame 1")
	// Packets without payload (cut by the kernel) do not count.
	if f.Add(&rtp.Header{Seq: 1, Timestamp: 160}, nil, 5) {
		t.Fatal("empty payload counted")
	}
	f.Add(&rtp.Header{Seq: 7, Timestamp: 1120}, payload, 5)
	f.Add(&rtp.Header{Seq: 8, Timestamp: 1280}, []byte("audio frame 2"), 5)
	if f.Complete {
		t.Fatal("complete too early")
	}
	if !f.Add(&rtp.Header{Seq: 9, Timestamp: 1440}, []byte("audio frame 3"), 5) || !f.Complete || f.Active() {
		t.Fatal("not complete after 3")
	}
	if f.Add(&rtp.Header{Seq: 10}, payload, 5) || len(f.Hashes()) != 3 {
		t.Error("hashed after completion")
	}
	if f.FirstSeq != 7 || f.FirstTimestamp != 1120 {
		t.Errorf("first %d %d", f.FirstSeq, f.FirstTimestamp)
	}
	// Stable values: the standard library's FNV-1a 64.
	h := fnv.New64a()
	h.Write(payload)
	if f.Hashes()[0] != h.Sum64() {
		t.Errorf("hash %x, hash/fnv %x", f.Hashes()[0], h.Sum64())
	}
	// The payload is not kept: changing it does not change the hash.
	payload[0] = 'X'
	if f.Hashes()[0] != h.Sum64() {
		t.Error("hash follows the payload buffer")
	}
	// A partial fingerprint when the entry expires.
	p := Fingerprint{Want: 20}
	p.Add(&rtp.Header{Seq: 1}, payload, 5)
	p.Reported = true
	if p.Complete || p.Active() || len(p.Hashes()) != 1 {
		t.Error("partial fingerprint")
	}
	if n := testing.AllocsPerRun(100, func() { FNV1a64(payload) }); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

// Requirements: 007/FR-015, 007/FR-029
func TestFingerprintWithoutRepeats(t *testing.T) {
	f := Fingerprint{Want: 4}
	silence, a, b := []byte{0xff, 0xff}, []byte("a"), []byte("b")
	for i, x := range [][]byte{silence, silence, silence, a, a, b, silence} {
		if done := f.Add(&rtp.Header{Seq: uint16(i)}, x, int64(1000+i)); done != (i == 6) {
			t.Fatalf("payload %d: complete %t", i, done)
		}
	}
	if want := []uint64{FNV1a64(silence), FNV1a64(a), FNV1a64(b), FNV1a64(silence)}; !slices.Equal(f.Hashes(), want) || f.FirstAt != 1000 || f.FirstSeq != 0 {
		t.Errorf("%x at %d, from %d", f.Hashes(), f.FirstAt, f.FirstSeq)
	}
	f, h := Fingerprint{Want: 64}, rtp.Header{}
	payload := make([]byte, 160)
	if n := testing.AllocsPerRun(1000, func() { h.Seq++; payload[h.Seq%160]++; f.Add(&h, payload, 1) }); n != 0 {
		t.Errorf("%v allocations", n)
	}
}
