// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package batch

import (
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/flow"
	"github.com/peker-cloud/aztarn/internal/agent/summary"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/rtp"
)

// Endpoint converts an address and port; IPv4 is sent as 4 bytes.
func Endpoint(ap netip.AddrPort) *agentv1.Endpoint {
	if !ap.IsValid() {
		return nil
	}
	return &agentv1.Endpoint{Ip: ap.Addr().Unmap().AsSlice(), Port: uint32(ap.Port())}
}

// FlowKey converts a flow 5-tuple.
func FlowKey(k flow.Key) *agentv1.FlowKey {
	return &agentv1.FlowKey{Src: Endpoint(k.Src), Dst: Endpoint(k.Dst)}
}

var originMap = [...]agentv1.SdpOrigin{
	dialog.OriginOffer:             agentv1.SdpOrigin_SDP_ORIGIN_OFFER,
	dialog.OriginAnswer:            agentv1.SdpOrigin_SDP_ORIGIN_ANSWER,
	dialog.OriginReinvite:          agentv1.SdpOrigin_SDP_ORIGIN_REINVITE,
	dialog.OriginUpdate:            agentv1.SdpOrigin_SDP_ORIGIN_UPDATE,
	dialog.OriginCandidatePromoted: agentv1.SdpOrigin_SDP_ORIGIN_CANDIDATE_PROMOTED,
}

var closeMap = [...]agentv1.CloseReason{
	dialog.ReasonBye:                 agentv1.CloseReason_CLOSE_REASON_BYE,
	dialog.ReasonCancel:              agentv1.CloseReason_CLOSE_REASON_CANCEL,
	dialog.ReasonRejected:            agentv1.CloseReason_CLOSE_REASON_REJECTED,
	dialog.ReasonTimeoutNoMedia:      agentv1.CloseReason_CLOSE_REASON_TIMEOUT_NO_MEDIA,
	dialog.ReasonTimeoutSessionTimer: agentv1.CloseReason_CLOSE_REASON_TIMEOUT_SESSION_TIMER,
	dialog.ReasonTimeoutMaxDuration:  agentv1.CloseReason_CLOSE_REASON_TIMEOUT_MAX_DURATION,
	dialog.ReasonTimeoutUnanswered:   agentv1.CloseReason_CLOSE_REASON_TIMEOUT_UNANSWERED,
	dialog.ReasonEvicted:             agentv1.CloseReason_CLOSE_REASON_EVICTED,
	dialog.ReasonShutdown:            agentv1.CloseReason_CLOSE_REASON_SHUTDOWN,
}

// Stats converts cumulative RTP statistics. Jitter is absent when the
// clock rate is unknown: never 0 for unknown.
func Stats(s *rtp.Stats) *agentv1.RtpStats {
	out := &agentv1.RtpStats{
		Packets: s.Packets, Bytes: s.Bytes, FirstAtNs: s.FirstAt, LastAtNs: s.LastAt,
		Ssrc: s.SSRC, PayloadType: uint32(s.PayloadType), PayloadTypeChanges: uint32(s.PTChanges),
		ExtHighestSeq: uint64(s.ExtHighestSeq()), BaseSeq: uint64(s.BaseSeq()),
		Expected: s.Expected(), Received: s.Received(), Lost: s.Lost(),
		Duplicates: s.Duplicates, OutOfOrder: s.OutOfOrder, MaxBurstLoss: uint64(s.MaxBurstLoss()),
		ClockRate:        s.ClockRate(),
		SilenceCount:     uint64(s.SilenceCount),
		SilenceTotalNs:   int64(s.SilenceTotal),
		SilenceLongestNs: int64(s.SilenceLongest),
	}
	if units, ms, ok := s.Jitter(); ok {
		u := uint32(units)
		out.JitterTs, out.JitterMs = &u, &ms
	}
	var buf [rtp.RecentSilences]rtp.Silence
	for _, p := range s.RecentSilences(buf[:0]) {
		out.SilenceRecent = append(out.SilenceRecent, &agentv1.SilencePeriod{StartNs: p.Start, LengthNs: int64(p.Length)})
	}
	return out
}

// FlowSnapshot converts a flow's cumulative state.
func FlowSnapshot(f *flow.Flow, callID []byte) *agentv1.FlowSnapshot {
	dir := agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER
	if f.Direction == flow.AnswererToOfferer {
		dir = agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER
	}
	out := &agentv1.FlowSnapshot{
		Key: FlowKey(f.Key), CallId: callID, MediaIndex: uint32(f.MediaIndex),
		Direction: dir, SdpOrigin: originMap[f.Origin], Stats: Stats(&f.Stats),
		SsrcHistoryOverflow: uint64(f.Stats.SSRCOverflow),
		Rtcp: &agentv1.RtcpCounters{
			Sr: f.RTCP[flow.RTCPSR], Rr: f.RTCP[flow.RTCPRR], Sdes: f.RTCP[flow.RTCPSDES],
			Bye: f.RTCP[flow.RTCPBYE], Xr: f.RTCP[flow.RTCPXR],
		},
	}
	if f.Mismatch {
		out.SdpAddressMismatch = &agentv1.AddressMismatch{Announced: Endpoint(f.Announced), Observed: Endpoint(f.Observed)}
	}
	for _, h := range f.Stats.History() {
		out.SsrcHistory = append(out.SsrcHistory, &agentv1.SsrcEntry{Ssrc: h.SSRC, FirstSeenNs: h.FirstAt, Packets: h.Packets})
	}
	return out
}

// FingerprintOf converts a flow's fingerprint.
func FingerprintOf(f *flow.Flow) *agentv1.Fingerprint {
	return &agentv1.Fingerprint{
		Key: FlowKey(f.Key), FirstSeq: uint32(f.Fingerprint.FirstSeq), FirstTimestamp: f.Fingerprint.FirstTimestamp,
		Hashes: append([]uint64(nil), f.Fingerprint.Hashes()...), Complete: f.Fingerprint.Complete, FirstNs: f.Fingerprint.FirstAt,
		NotLookedAt: f.Fingerprint.NotLookedAt,
	}
}

// InProgressOf converts what was heard of a flow that had already started.
func InProgressOf(f *flow.Flow, hashes []uint64, first int64) *agentv1.Fingerprint {
	return &agentv1.Fingerprint{Key: FlowKey(f.Key), Hashes: append([]uint64(nil), hashes...), InProgress: true, FirstNs: first}
}

// DialogClose converts a closed dialog. The byte fields are copied: the
// dialog's slot is reused after onClose returns. answered_at is absent for
// a call that was never answered.
func DialogClose(d *dialog.Dialog, flows []*agentv1.FlowSnapshot) *agentv1.DialogClose {
	out := &agentv1.DialogClose{
		CallId:      append([]byte(nil), d.CallID()...),
		FromTag:     append([]byte(nil), d.FromTag()...),
		ToTag:       append([]byte(nil), d.ToTag()...),
		CloseReason: closeMap[d.CloseReason], ClosedAtNs: d.ClosedAt, CreatedAtNs: d.CreatedAt,
		Flows: flows,
	}
	if d.AnsweredAt != 0 {
		a := d.AnsweredAt
		out.AnsweredAtNs = &a
	}
	return out
}

var transportMap = [...]agentv1.Transport{
	summary.UDP: agentv1.Transport_TRANSPORT_UDP,
	summary.TCP: agentv1.Transport_TRANSPORT_TCP,
	summary.WS:  agentv1.Transport_TRANSPORT_WS,
}

// Transport converts a transport.
func Transport(t summary.Transport) agentv1.Transport { return transportMap[t] }

// NonInvite converts summary rows.
func NonInvite(rows []summary.Row) []*agentv1.NonInviteRow {
	out := make([]*agentv1.NonInviteRow, 0, len(rows))
	for _, r := range rows {
		var ip []byte
		if r.SourceIP.IsValid() {
			ip = r.SourceIP.Unmap().AsSlice()
		}
		out = append(out, &agentv1.NonInviteRow{
			SourceIp: ip, MethodOrClass: r.MethodOrClass, Transport: transportMap[r.Transport],
			Count: r.Count, FirstAtNs: r.FirstAt, LastAtNs: r.LastAt,
		})
	}
	return out
}
