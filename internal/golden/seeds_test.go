// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/hep"
)

// Requirements: 012/FR-004
func TestExtractSeedsFromBasicCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.pcapng")
	if err := os.WriteFile(path, buildCapture(t, basicCallFrames()), 0o644); err != nil {
		t.Fatal(err)
	}
	seeds, err := ExtractSeeds(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(seeds[SeedSIP]) != 7 {
		t.Errorf("sip seeds: %d", len(seeds[SeedSIP]))
	}
	if len(seeds[SeedSDP]) == 0 || !bytes.HasPrefix(seeds[SeedSDP][0], []byte("v=0")) {
		t.Errorf("sdp seeds: %q", seeds[SeedSDP])
	}
	if len(seeds[SeedRTCP]) != 0 || len(seeds[SeedHEP]) != 0 {
		t.Errorf("RTP must not be taken as RTCP or HEP: %d %d", len(seeds[SeedRTCP]), len(seeds[SeedHEP]))
	}
}

// Requirements: 012/FR-004
func TestClassifyPayload(t *testing.T) {
	rtcpSR := []byte{0x80, 200, 0, 6, 1, 2, 3, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if k := ClassifyPayload(rtcpSR); k[SeedRTCP] == nil {
		t.Error("RTCP SR not classified")
	}
	h, err := hep.Encode(&hep.Packet{
		Version: 3, Family: 2, Proto: 17,
		Src: netip.MustParseAddr("192.0.2.1"), Dst: netip.MustParseAddr("198.51.100.2"), SrcPort: 5060, DstPort: 5060, Time: time.Unix(1_700_000_000, 0), Payload: []byte("OPTIONS sip:example.com SIP/2.0\r\n\r\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if k := ClassifyPayload(h); k[SeedHEP] == nil {
		t.Error("HEP3 not classified")
	}
	if k := ClassifyPayload([]byte("hello")); len(k) != 0 {
		t.Errorf("unknown payload classified: %v", k)
	}
}

func TestWriteCorpusFileIsGoFuzzFormat(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testdata", "fuzz", "FuzzX")
	p1, err := WriteCorpusFile(dir, []byte("INVITE sip:a@example.com SIP/2.0\r\n\x00\xff"))
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := WriteCorpusFile(dir, []byte("INVITE sip:a@example.com SIP/2.0\r\n\x00\xff"))
	if p1 != p2 {
		t.Error("same content gave two files")
	}
	b, _ := os.ReadFile(p1)
	if !strings.HasPrefix(string(b), "go test fuzz v1\n[]byte(\"INVITE") || !strings.Contains(string(b), `\x00\xff`) {
		t.Errorf("corpus file:\n%s", b)
	}
}
