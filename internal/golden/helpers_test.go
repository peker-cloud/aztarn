// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// frame is one UDP datagram of a hand-built capture.
type frame struct {
	at       time.Duration
	src, dst string // ip:port
	payload  []byte
}

var captureEpoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// buildCapture returns a pcapng with one Ethernet interface and the frames.
func buildCapture(t testing.TB, frames []frame) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := pcapio.NewWriter(&buf, pcapio.WriterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ifc, _ := w.AddInterface(pcapio.Interface{LinkType: netpkt.LinkEthernet, SnapLen: 65535})
	link := []byte{0x02, 0, 0, 0, 0, 2, 0x02, 0, 0, 0, 0, 1, 0x08, 0x00}
	for i, f := range frames {
		s, d := netip.MustParseAddrPort(f.src), netip.MustParseAddrPort(f.dst)
		b, err := netpkt.Encode(&netpkt.Packet{
			LinkType: netpkt.LinkEthernet, Link: link, EtherType: netpkt.EtherIPv4,
			IP:      netpkt.IP{Version: 4, Src: s.Addr(), Dst: d.Addr(), Proto: netpkt.ProtoUDP, TTL: 64, ID: uint16(i + 1)},
			UDP:     &netpkt.UDP{SrcPort: s.Port(), DstPort: d.Port()},
			Payload: f.payload,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.WritePacket(&pcapio.Packet{Interface: ifc, Time: captureEpoch.Add(f.at), Data: b}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// writeCase creates a case directory with case.yaml, a capture and expected
// files, and returns it loaded.
func writeCase(t *testing.T, id, caseYAML string, capture []byte, expected map[string]string) *Case {
	t.Helper()
	dir := filepath.Join(t.TempDir(), id)
	if err := os.MkdirAll(filepath.Join(dir, "expected"), 0o755); err != nil {
		t.Fatal(err)
	}
	if caseYAML != "" {
		if err := os.WriteFile(filepath.Join(dir, "case.yaml"), []byte(caseYAML), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if capture != nil {
		if err := os.WriteFile(filepath.Join(dir, "capture.pcapng"), capture, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range expected {
		if err := os.WriteFile(filepath.Join(dir, "expected", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := LoadCase(dir)
	if err != nil {
		if caseYAML == "" {
			return &Case{Dir: dir}
		}
		t.Fatal(err)
	}
	return c
}

func validCaseYAML(id string) string {
	return "id: " + id + `
description: Two UDP datagrams between documentation addresses.
tags: [multi-node]
origin: synthetic
requirements: [012/FR-002]
profiles: [standard]
reviewed: true
reviewed_by: maintainer
`
}

func twoFrames(t testing.TB) []byte {
	return buildCapture(t, []frame{
		{0, "192.0.2.10:5060", "192.0.2.20:5060", []byte("OPTIONS sip:example.com SIP/2.0\r\n\r\n")},
		{1500 * time.Microsecond, "192.0.2.20:5060", "192.0.2.10:5060", []byte("SIP/2.0 200 OK\r\n\r\n")},
	})
}
