// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"time"

	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// The packets stage (expected/packets.yaml) is owned by spec 012. It counts
// packets and payload bytes per transport flow and direction, in order of
// first appearance, after IPv4 fragment reassembly. It needs no feature
// code, so every case can be checked from day one, and it is how the
// anonymizer proves that it kept the traffic intact.
func init() {
	Register(Stage{Name: "packets", Run: func(in Input) (Node, error) {
		return PacketsResult(in.Case.CapturePath())
	}})
}

type flowKey struct {
	transport string
	src, dst  netip.AddrPort
}

type flowStats struct {
	packets, bytes int64
	first, last    time.Time
}

// PacketsResult computes the packets stage for a capture file.
func PacketsResult(path string) (Node, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := pcapio.NewReader(f)
	if err != nil {
		return nil, err
	}
	reasm := netpkt.NewReassembler(64)
	var order []flowKey
	stats := map[flowKey]*flowStats{}
	var start time.Time
	undecoded := 0
	for i := 0; ; i++ {
		p, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if i == 0 {
			start = p.Time
		}
		pkt, err := netpkt.Decode(r.Interfaces()[p.Interface].LinkType, p.Data)
		if err != nil {
			undecoded++
			continue
		}
		if pkt.IP.Fragment {
			whole, err := reasm.Add(pkt)
			if err != nil {
				undecoded++
				continue
			}
			if whole == nil {
				continue
			}
			pkt = whole
		}
		k := flowKey{transport: fmt.Sprintf("ip-%d", pkt.IP.Proto)}
		switch {
		case pkt.UDP != nil:
			k = flowKey{"udp", netip.AddrPortFrom(pkt.IP.Src, pkt.UDP.SrcPort), netip.AddrPortFrom(pkt.IP.Dst, pkt.UDP.DstPort)}
		case pkt.TCP != nil:
			k = flowKey{"tcp", netip.AddrPortFrom(pkt.IP.Src, pkt.TCP.SrcPort), netip.AddrPortFrom(pkt.IP.Dst, pkt.TCP.DstPort)}
		default:
			k.src, k.dst = netip.AddrPortFrom(pkt.IP.Src, 0), netip.AddrPortFrom(pkt.IP.Dst, 0)
		}
		s, ok := stats[k]
		if !ok {
			s = &flowStats{first: p.Time}
			stats[k] = s
			order = append(order, k)
		}
		s.packets++
		s.bytes += int64(len(pkt.Payload))
		s.last = p.Time
	}
	flows := List{}
	for _, k := range order {
		s := stats[k]
		flows = append(flows, NewMap().
			Set("transport", Str(k.transport)).
			Set("src", Addr(k.src)).
			Set("dst", Addr(k.dst)).
			Set("packets", Int(s.packets)).
			Set("payload_bytes", Int(s.bytes)).
			Set("first_t_us", Micros(s.first.Sub(start))).
			Set("last_t_us", Micros(s.last.Sub(start))))
	}
	return NewMap().
		Set("flows", flows).
		Set("undecoded", Int(int64(undecoded))).
		Set("incomplete_fragments", Int(int64(reasm.Pending()))), nil
}
