// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis_test

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// rtpSource counts one SSRC between two addresses straight from the packets,
// by the text of RFC 3550 and without the code of the agent.
type rtpSource struct {
	seen           map[int64]bool
	first, highest int64
	jitter         float64
	transit        float64
	at             time.Time
}

type rtpPath struct {
	node     string
	src, dst netip.AddrPort
}

// countPackets reads the RTP of a capture. rates gives the clock of a path.
func countPackets(t *testing.T, path string, rates map[rtpPath]float64) map[rtpPath]map[uint32]*rtpSource {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rd, err := pcapio.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	out := map[rtpPath]map[uint32]*rtpSource{}
	for {
		p, err := rd.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		ifs := rd.Interfaces()
		pkt, err := netpkt.Decode(ifs[p.Interface].LinkType, p.Data)
		if err != nil || pkt.UDP == nil || len(pkt.Payload) < 12 || pkt.Payload[0]>>6 != 2 || pkt.Payload[1] >= 192 && pkt.Payload[1] <= 223 {
			continue
		}
		name := ifs[p.Interface].Name
		if len(ifs) == 1 && (name == "" || name == "synth0") {
			name = "node-a"
		}
		k := rtpPath{name, netip.AddrPortFrom(pkt.IP.Src.Unmap(), pkt.UDP.SrcPort), netip.AddrPortFrom(pkt.IP.Dst.Unmap(), pkt.UDP.DstPort)}
		rate, ok := rates[k]
		if !ok {
			continue
		}
		b := pkt.Payload
		seq, stamp, ssrc := int64(binary.BigEndian.Uint16(b[2:])), binary.BigEndian.Uint32(b[4:]), binary.BigEndian.Uint32(b[8:])
		if out[k] == nil {
			out[k] = map[uint32]*rtpSource{}
		}
		s := out[k][ssrc]
		if s == nil {
			s = &rtpSource{seen: map[int64]bool{}, first: seq, highest: seq}
			out[k][ssrc] = s
		} else {
			// The cycle that puts it nearest to the highest one.
			seq += (s.highest - seq + 1<<15) >> 16 << 16
		}
		if s.seen[seq] {
			continue
		}
		s.seen[seq] = true
		s.first, s.highest = min(s.first, seq), max(s.highest, seq)
		if rate > 0 {
			transit := float64(p.Time.UnixNano())/1e9*rate - float64(stamp)
			if !s.at.IsZero() {
				d := math.Abs(math.Remainder(transit-s.transit, 1<<32))
				s.jitter += (d - s.jitter) / 16
			}
			s.transit, s.at = transit, p.Time
		}
	}
}

// Loss and jitter equal those counted from the packets, within 0.1 points
// and 1 ms, in every golden case.
//
// Requirements: 006/FR-001
func TestMeasurementsEqualThePackets(t *testing.T) {
	cases, errs := golden.LoadCorpus(filepath.Join("..", "..", "testdata", "golden"))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	set := definitions.Compile(&definitions.Document{Format: 1})
	cl, err := closer.New(func(writeq.Record) {}, nil, metrics.New())
	if err != nil {
		t.Fatal(err)
	}
	compared, withLoss, withJitter := 0, 0, 0
	for _, c := range cases {
		replay, err := goldenstage.Load(c)
		if err != nil {
			t.Fatalf("%s: %v", c.ID, err)
		}
		calls, _ := goldenstage.Assemble(replay)
		var streams []analysis.Stream
		rates := map[rtpPath]float64{}
		for _, x := range calls {
			rec, d := cl.View(x)
			for _, s := range analysis.Analyze(rec, d, set, analysis.Options{}).Streams {
				streams = append(streams, s)
				rates[rtpPath{s.Node, s.Src, s.Dst}] = float64(d.Flows[s.Index].Snapshot.Stats.ClockRate)
			}
		}
		if len(streams) == 0 {
			continue
		}
		counted := countPackets(t, c.CapturePath(), rates)
		for _, s := range streams {
			sources := counted[rtpPath{s.Node, s.Src, s.Dst}]
			var packets, lost int
			for _, x := range sources {
				packets += len(x.seen)
				lost += int(x.highest-x.first) + 1 - len(x.seen)
			}
			if packets == 0 {
				t.Errorf("%s: no packets of %s from %s to %s", c.ID, s.Node, s.Src, s.Dst)
				continue
			}
			compared++
			want := 100 * float64(lost) / float64(packets+lost)
			if lost > 0 {
				withLoss++
			}
			if s.Total.LossPct == nil || math.Abs(*s.Total.LossPct-want) > 0.1 {
				t.Errorf("%s: %s from %s: loss %v, in the packets %.3f", c.ID, s.Node, s.Src, deref(s.Total.LossPct), want)
			}
			now := sources[s.SSRC]
			rate := rates[rtpPath{s.Node, s.Src, s.Dst}]
			if now == nil || rate == 0 || s.Total.JitterMS == nil {
				continue
			}
			j := 1000 * now.jitter / rate
			if j > 1 {
				withJitter++
			}
			if math.Abs(*s.Total.JitterMS-j) > 1 {
				t.Errorf("%s: %s from %s: jitter %.3f ms, in the packets %.3f", c.ID, s.Node, s.Src, *s.Total.JitterMS, j)
			}
		}
	}
	t.Logf("%d streams, %d with loss, %d with jitter", compared, withLoss, withJitter)
	if compared < 60 || withLoss < 4 || withJitter < 1 {
		t.Errorf("only %d streams were compared, %d with loss, %d with jitter", compared, withLoss, withJitter)
	}
}

func deref(v *float64) float64 {
	if v == nil {
		return math.NaN()
	}
	return *v
}
