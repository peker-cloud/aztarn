// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package capture

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// Requirements: 001/FR-001, 001/FR-015
func TestFileSourceKeepsTimestampsAndLinkType(t *testing.T) {
	var buf bytes.Buffer
	w, err := pcapio.NewWriter(&buf, pcapio.WriterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	eth, _ := w.AddInterface(pcapio.Interface{LinkType: netpkt.LinkEthernet, Name: "eth0"})
	raw, _ := w.AddInterface(pcapio.Interface{LinkType: netpkt.LinkRaw, Name: "tun0"})
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 123456789, time.UTC)
	pkts := []pcapio.Packet{
		{Interface: eth, Time: t0, Data: []byte{1, 2, 3}, OrigLen: 1400},
		{Interface: raw, Time: t0.Add(987 * time.Nanosecond), Data: []byte{4, 5}},
	}
	for i := range pkts {
		if err := w.WritePacket(&pkts[i]); err != nil {
			t.Fatal(err)
		}
	}
	w.Flush()

	s, err := NewFileSource("case.pcapng", &buf)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var got []Packet
	for {
		b, err := s.Wait(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var p Packet
		for b.Next(&p) {
			p.Data = bytes.Clone(p.Data)
			got = append(got, p)
		}
		b.Release()
	}
	if len(got) != 2 {
		t.Fatalf("%d packets", len(got))
	}
	if got[0].TS != t0.UnixNano() || got[1].TS != t0.UnixNano()+987 {
		t.Errorf("timestamps %d %d, want nanosecond precision", got[0].TS, got[1].TS)
	}
	if got[0].LinkType != netpkt.LinkEthernet || got[1].LinkType != netpkt.LinkRaw || got[1].Iface != 1 {
		t.Errorf("link types %+v", got)
	}
	if got[0].WireLen != 1400 || got[1].WireLen != 2 || !bytes.Equal(got[0].Data, []byte{1, 2, 3}) {
		t.Errorf("lengths %+v", got)
	}
	if s.LinkType() != netpkt.LinkEthernet || s.Stats().Packets != 2 || s.Name() != "case.pcapng" {
		t.Errorf("source %q %d %+v", s.Name(), s.LinkType(), s.Stats())
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Wait(cctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	var _ Source = s
}
