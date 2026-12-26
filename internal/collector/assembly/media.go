// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"cmp"
	"math"
	"slices"

	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// CallerTag returns the From tag of the side in the caller field of the
// call: that of the first INVITE, or of the message that created the call
// when its start was not observed.
func (c *Call) CallerTag(invites []*Hop) string {
	if len(invites) > 0 {
		return invites[0].FromTag
	}
	tag, arrival := "", uint64(math.MaxUint64)
	for _, h := range c.Hops {
		for i := range h.Observations {
			if a := h.Observations[i].Arrival; a < arrival || tag == "" {
				tag, arrival = h.FromTag, a
			}
		}
	}
	return tag
}

// offeredByCaller tells whether the caller sent the first SDP.
func (c *Call) offeredByCaller() bool {
	for _, h := range c.Hops {
		if h.sdp && !h.Retransmission {
			sender := h.FromTag
			if !h.IsRequest {
				sender = h.ToTag
			}
			return sender == c.CallerTag(c.InitialInvites())
		}
	}
	return true
}

// Totals returns the RTP counters per direction. They come from the node
// that saw the most packets of that direction: the sum of nodes would
// count the same packet twice. A flow whose direction is not known counts
// in none.
func (c *Call) Totals(offeredByCaller bool) (fromCaller, fromCallee *writeq.RTPTotals) {
	caller, callee := agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER, agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER
	if !offeredByCaller {
		caller, callee = callee, caller
	}
	return c.total(caller), c.total(callee)
}

func (c *Call) total(d agentv1.Direction) (best *writeq.RTPTotals) {
	var room [8]*agentv1.FlowSnapshot
	for _, node := range c.Nodes {
		flows := room[:0]
		for _, f := range c.Flows {
			if f.Node == node && f.Snapshot.GetDirection() == d && f.Snapshot.GetStats().GetPackets() > 0 {
				flows = append(flows, f.Snapshot)
			}
		}
		if t := nodeTotals(flows); t != nil && (best == nil || t.Packets > best.Packets) {
			best = t
		}
	}
	return best
}

// nodeTotals adds the flows of one direction on one node. Two flows of the
// same media section at the same time are one stream seen before and after
// a relay, so only the larger counts; flows that follow each other (the
// media moved) are added. The jitter is that of the flow with most packets.
func nodeTotals(flows []*agentv1.FlowSnapshot) *writeq.RTPTotals {
	if len(flows) == 0 {
		return nil
	}
	slices.SortStableFunc(flows, func(a, b *agentv1.FlowSnapshot) int {
		return cmp.Or(cmp.Compare(a.GetMediaIndex(), b.GetMediaIndex()), cmp.Compare(a.GetStats().GetFirstAtNs(), b.GetStats().GetFirstAtNs()))
	})
	kept, end := flows[:0], int64(0) // in the place of those already read
	for _, f := range flows {
		st := f.GetStats()
		if n := len(kept) - 1; n >= 0 && kept[n].GetMediaIndex() == f.GetMediaIndex() && st.GetFirstAtNs() < end {
			if st.GetPackets() > kept[n].GetStats().GetPackets() {
				kept[n] = f
			}
			end = max(end, st.GetLastAtNs())
			continue
		}
		kept, end = append(kept, f), st.GetLastAtNs()
	}
	t, largest := &writeq.RTPTotals{}, uint64(0)
	for _, f := range kept {
		st := f.GetStats()
		t.Packets += st.GetPackets()
		t.Bytes += st.GetBytes()
		t.Lost += st.GetLost()
		if st.GetPackets() > largest {
			largest, t.JitterUS = st.GetPackets(), nil
			if ms := st.JitterMs; ms != nil && *ms >= 0 && *ms < math.MaxInt32 {
				us := int64(math.Round(*ms * 1000))
				t.JitterUS = &us
			}
		}
	}
	return t
}

// liveMedia are the totals of the live row, by the rule of a stored call.
func (c *Call) liveMedia() live.Media {
	if len(c.Flows) == 0 {
		return live.Media{}
	}
	short := func(t *writeq.RTPTotals) *live.Totals {
		if t == nil {
			return nil
		}
		return &live.Totals{Packets: t.Packets, Lost: t.Lost}
	}
	a, b := c.Totals(c.offeredByCaller())
	return live.Media{FromCaller: short(a), FromCallee: short(b)}
}
