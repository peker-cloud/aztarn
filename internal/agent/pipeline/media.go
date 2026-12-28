// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"errors"
	"net/netip"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/flow"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
	"github.com/peker-cloud/aztarn/internal/hep"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/rtcp"
	"github.com/peker-cloud/aztarn/internal/rtp"
	"github.com/peker-cloud/aztarn/internal/sdp"
)

// media handles a UDP packet in the RTP port ranges.
func (p *Pipeline) media(wireLen int) {
	d := &p.pkt
	key := flow.Key{Src: netip.AddrPortFrom(d.src, d.sport), Dst: netip.AddrPortFrom(d.dst, d.dport)}
	if rtp.LooksLikeRTCP(d.payload) {
		p.m.packet(p.iface, typeRTCP)
		p.rtcp(key)
		return
	}
	h := &p.hdr
	if err := rtp.ParseHeader(d.payload, h); err != nil {
		p.drop("not_rtp", "packet", 1)
		return
	}
	p.m.packet(p.iface, typeRTP)
	f, err := p.flows.Match(key, p.at)
	switch {
	case errors.Is(err, flow.ErrNoExpected):
		if p.busy() {
			p.instr.Packet(nil, true, p.at, key.Src, key.Dst, d.payload)
		}
		c, ok := p.flows.Candidate(key, p.at)
		if ok {
			rate, _ := sdp.StaticClockRate(h.PayloadType)
			c.Stats.Update(p.at, h, wireLen, rate)
		}
		return
	case err != nil:
		return // counted by the table: drops{reason="table_full", kind="flow"}
	}
	var rate uint32
	dl := p.dialogs.Get(f.Dialog)
	if dl != nil {
		dl.MediaSeen(p.at)
		if f.MediaIndex < len(dl.Media) {
			rate = dl.Media[f.MediaIndex].ClockRate(h.PayloadType)
		}
	} else if r, ok := sdp.StaticClockRate(h.PayloadType); ok {
		rate = r
	}
	isNew := f.Stats.Packets == 0
	f.Stats.Update(p.at, h, wireLen, rate)
	if p.busy() {
		var id []byte
		if dl != nil {
			id = dl.CallID()
			if isNew && p.instr.Follows(id) {
				// The observed destination, which NAT may make differ from
				// the announced one.
				p.instr.Media(id, []netip.AddrPort{key.Dst})
			}
		}
		p.instr.Packet(id, true, p.at, key.Src, key.Dst, d.payload)
	}
	p.fingerprint(f, h, isNew)
}

func flowOwner(f *flow.Flow) uint64 {
	r := f.Ref()
	return uint64(r.Index)<<32 | uint64(r.Gen)
}

// fingerprint hashes payloads while the flow's destination is in the
// full-length set (R-03).
func (p *Pipeline) fingerprint(f *flow.Flow, h *rtp.Header, isNew bool) {
	whole := !h.HeaderCut && h.HeaderLen < len(p.pkt.payload) // else cut by the kernel
	if whole {
		p.window.Hear(f, p.pkt.payload[h.HeaderLen:], p.at)
	}
	fp := &f.Fingerprint
	if !fp.Active() {
		return
	}
	ep := filter.Endpoint{Addr: f.Key.Dst.Addr(), Port: f.Key.Dst.Port()}
	if isNew {
		err := p.full.Add(filter.Entry{
			Endpoint: ep, Purpose: filter.PurposeFingerprint, Owner: flowOwner(f),
			ExpiresAt: time.Unix(0, p.at).Add(filter.FingerprintTTL),
		})
		if err != nil {
			fp.Reported = true // no room: no fingerprint for this flow
			p.m.fingerprint("refused")
			return
		}
		p.window.Open(f, p.at)
	}
	if whole && fp.Add(h, p.pkt.payload[h.HeaderLen:], p.at) {
		p.reportFingerprint(f, "complete")
	}
}

func (p *Pipeline) reportFingerprint(f *flow.Flow, result string) {
	f.Fingerprint.Reported = true
	p.full.RemoveOwner(filter.PurposeFingerprint, flowOwner(f))
	if len(f.Fingerprint.Hashes()) > 0 {
		p.builder.AddFingerprint(batch.FingerprintOf(f))
	}
	p.m.fingerprint(result)
}

// fingerprintTimeouts reports partial fingerprints whose full-length
// entry expired before N packets.
func (p *Pipeline) fingerprintTimeouts(now int64) {
	p.flows.Each(func(f *flow.Flow) {
		if f.Fingerprint.Active() && time.Duration(now-f.Stats.FirstAt) >= filter.FingerprintTTL {
			p.reportFingerprint(f, "partial")
		}
	})
}

// promoted is called when a candidate becomes a flow.
func (p *Pipeline) promoted(f *flow.Flow) {
	// The candidate's first packets were cut by the filter; the
	// fingerprint starts now.
	if f.Fingerprint.Active() {
		err := p.full.Add(filter.Entry{
			Endpoint: filter.Endpoint{Addr: f.Key.Dst.Addr(), Port: f.Key.Dst.Port()},
			Purpose:  filter.PurposeFingerprint, Owner: flowOwner(f),
			ExpiresAt: time.Unix(0, p.at).Add(filter.FingerprintTTL),
		})
		if err != nil {
			f.Fingerprint.Reported = true
			p.m.fingerprint("refused")
			return
		}
		p.window.Open(f, p.at)
	}
}

// dialogClosed adds the final record with the dialog's flows and frees
// them. The dialog's slot is reused afterwards: everything is copied.
func (p *Pipeline) dialogClosed(d *dialog.Dialog) {
	snaps := p.closeSnap[:0]
	callID := p.builder.Copy(d.CallID())
	p.flows.CloseDialog(d.Ref, func(f *flow.Flow) {
		p.window.End(f, p.at)
		if f.Fingerprint.Active() {
			p.reportFingerprint(f, "partial")
		}
		snaps = append(snaps, batch.FlowSnapshot(f, callID))
	})
	p.builder.AddClose(batch.DialogClose(d, append([]*agentv1.FlowSnapshot(nil), snaps...)))
	if p.busy() {
		p.instr.CallEnded(d.CallID())
	}
	p.closeSnap = snaps[:0]
	p.m.closed(d.CloseReason)
}

// rtcp handles an RTCP compound packet.
func (p *Pipeline) rtcp(key flow.Key) {
	exp, matched := p.flows.ExpectedFor(key)
	var dl *dialog.Dialog
	encrypted := false
	if matched {
		dl = p.dialogs.Get(exp.Dialog)
		if dl != nil && exp.MediaIndex < len(dl.Media) {
			encrypted = dl.Media[exp.MediaIndex].Secure != dialog.SecureNone
		}
	}
	c := &p.rtcpBuf
	if err := rtcp.Parse(p.pkt.payload, c, encrypted); err != nil {
		p.m.rtcpError(rtcp.Reason(err))
		return
	}
	pool := &p.rtcpPool
	rep := pool.reports.get()
	rep.TsNs, rep.Src, rep.Dst = p.at, p.endpoint(key.Src), p.endpoint(key.Dst)
	rep.Raw, rep.Encrypted = p.builder.Copy(c.Raw), c.Encrypted
	if dl != nil {
		rep.CallId = p.builder.Copy(dl.CallID())
	}
	// The RTP flow of this RTCP: the same 5-tuple with rtcp-mux, else
	// both ports minus one.
	var f *flow.Flow
	if f = p.flows.Lookup(key); f == nil && key.Src.Port() > 0 && key.Dst.Port() > 0 {
		f = p.flows.Lookup(flow.Key{
			Src: netip.AddrPortFrom(key.Src.Addr(), key.Src.Port()-1),
			Dst: netip.AddrPortFrom(key.Dst.Addr(), key.Dst.Port()-1),
		})
	}
	if f != nil {
		rep.Flow = p.flowKey(f.Key.Src, f.Key.Dst)
		countRTCP(f, c)
	}
	rep.Packets = p.rtcpPackets(c)
	var corr []byte
	if dl != nil {
		corr = dl.CallID()
	}
	p.offerHEP(hep.TypeRTCP, 17, key.Src, key.Dst, corr, p.pkt.payload)
	if p.busy() {
		var id []byte
		if dl != nil {
			id = dl.CallID()
		}
		p.instr.Packet(id, false, p.at, key.Src, key.Dst, p.pkt.payload)
	}
	if p.builder.AddRTCP(rep) {
		p.Flush(p.wall())
	}
}

func countRTCP(f *flow.Flow, c *rtcp.Compound) {
	if c.Encrypted {
		f.RTCP[flow.RTCPEncrypted]++
		return
	}
	f.RTCP[flow.RTCPSR] += uint64(len(c.Senders()))
	if len(c.Reports()) > 0 && len(c.Senders()) == 0 {
		f.RTCP[flow.RTCPRR]++
	}
	if len(c.CNAMEs()) > 0 {
		f.RTCP[flow.RTCPSDES]++
	}
	if len(c.Byes()) > 0 {
		f.RTCP[flow.RTCPBYE]++
	}
	if len(c.VoIP()) > 0 {
		f.RTCP[flow.RTCPXR]++
	}
}

// rtcpPackets converts a parsed compound packet: one SR per sender, one RR
// per other reporter, SDES, BYE and XR. Every message comes from the
// window's pools.
func (p *Pipeline) rtcpPackets(c *rtcp.Compound) []*agentv1.RtcpPacket {
	pool := &p.rtcpPool
	if c.Encrypted {
		out := pool.pktPtrs.take(1)
		pk := pool.packets.get()
		pk.Type, pk.Ssrc = uint32(c.FirstType), c.SSRC
		return append(out, pk)
	}
	senders, reports := c.Senders(), c.Reports()
	// Upper bound of packets: senders + reporters + CNAMEs + BYE + XR.
	out := pool.pktPtrs.take(len(senders) + len(reports) + len(c.CNAMEs()) + 2)
	block := func(b *rtcp.ReportBlock) *agentv1.RtcpReportBlock {
		x := pool.blocks.get()
		x.Ssrc, x.FractionLost, x.CumulativeLost = b.SSRC, uint32(b.FractionLost), b.CumLost
		x.HighestSeq, x.Jitter, x.Lsr, x.Dlsr = b.HighestSeq, b.Jitter, b.LSR, b.DLSR
		return x
	}
	isSender := func(ssrc uint32) bool {
		for i := range senders {
			if senders[i].SSRC == ssrc {
				return true
			}
		}
		return false
	}
	countFor := func(reporter uint32) int {
		n := 0
		for i := range reports {
			if reports[i].Reporter == reporter {
				n++
			}
		}
		return n
	}
	addReports := func(pk *agentv1.RtcpPacket, reporter uint32) {
		pk.Reports = pool.blkPtrs.take(countFor(reporter))
		for i := range reports {
			if reports[i].Reporter == reporter {
				pk.Reports = append(pk.Reports, block(&reports[i]))
			}
		}
	}
	for i := range senders {
		s := &senders[i]
		pk := pool.packets.get()
		pk.Type, pk.Ssrc = 200, s.SSRC
		si := pool.senders.get()
		si.NtpTimestamp, si.RtpTimestamp, si.PacketCount, si.OctetCount = s.NTP, s.RTPTime, s.PacketCount, s.OctetCount
		pk.Sender = si
		addReports(pk, s.SSRC)
		out = append(out, pk)
	}
	for i := range reports {
		r := reports[i].Reporter
		if isSender(r) {
			continue
		}
		seen := false
		for j := range i {
			if reports[j].Reporter == r {
				seen = true
				break
			}
		}
		if seen {
			continue
		}
		pk := pool.packets.get()
		pk.Type, pk.Ssrc = 201, r
		addReports(pk, r)
		out = append(out, pk)
	}
	for _, n := range c.CNAMEs() {
		pk := pool.packets.get()
		cn := pool.strs.get()
		*cn = p.builder.String(n.CNAME)
		pk.Type, pk.Ssrc, pk.Cname = 202, n.SSRC, cn
		out = append(out, pk)
	}
	if byes := c.Byes(); len(byes) > 0 {
		pk := pool.packets.get()
		pk.Type, pk.ByeSsrcs = 203, p.u32s(byes)
		out = append(out, pk)
	}
	if v := c.VoIP(); len(v) > 0 {
		pk := pool.packets.get()
		pk.Type, pk.Ssrc = 207, v[0].Reporter
		pk.VoipMetrics = pool.voipPtrs.take(len(v))
		for i := range v {
			m := &v[i]
			x := pool.voip.get()
			x.Ssrc, x.LossRate, x.DiscardRate = m.SSRC, uint32(m.LossRate), uint32(m.DiscardRate)
			x.BurstDensity, x.GapDensity = uint32(m.BurstDensity), uint32(m.GapDensity)
			x.BurstDuration, x.GapDuration = uint32(m.BurstDuration), uint32(m.GapDuration)
			x.RoundTripDelay, x.EndSystemDelay = uint32(m.RoundTripDelay), uint32(m.EndSystemDelay)
			x.SignalLevel, x.NoiseLevel = uint32(uint8(m.SignalLevel)), uint32(uint8(m.NoiseLevel))
			x.Rerl, x.Gmin, x.RFactor, x.ExtRFactor = uint32(m.RERL), uint32(m.Gmin), uint32(m.RFactor), uint32(m.ExtRFactor)
			x.MosLq, x.MosCq, x.RxConfig = uint32(m.MOSLQ), uint32(m.MOSCQ), uint32(m.RXConfig)
			x.JbNominal, x.JbMaximum, x.JbAbsMax = uint32(m.JBNominal), uint32(m.JBMaximum), uint32(m.JBAbsMax)
			pk.VoipMetrics = append(pk.VoipMetrics, x)
		}
		out = append(out, pk)
	}
	return out
}
