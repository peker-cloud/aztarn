// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package batch

import (
	"bytes"
	"net/netip"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/flow"
	"github.com/peker-cloud/aztarn/internal/agent/summary"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/rtp"
)

const t0 = int64(1_797_847_200_000_000_000)

func newBuilder(t *testing.T, maxBytes int) *Builder {
	t.Helper()
	b, err := NewBuilder("agent-1", "boot-1", time.Second, maxBytes, t0)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func roundTrip(t *testing.T, e *Encoded) *agentv1.Batch {
	t.Helper()
	got, err := Decode(e.Envelope)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Requirements: 001/FR-013
func TestIntervalAndSizeTriggers(t *testing.T) {
	b := newBuilder(t, 4000) // each message is about 1,011 bytes encoded
	if b.Due(t0+int64(999*time.Millisecond)) || !b.Due(t0+int64(time.Second)) {
		t.Error("interval trigger")
	}
	raw := bytes.Repeat([]byte("x"), 1000)
	var full bool
	n := 0
	for !full {
		full = b.AddSIP(&agentv1.SipMessage{Raw: b.Copy(raw), TsNs: t0})
		n++
	}
	if n != 4 {
		t.Errorf("size trigger after %d messages", n)
	}
	e, err := b.Flush(t0 + int64(300*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	got := roundTrip(t, e)
	if got.Seq != 1 || got.AgentId != "agent-1" || got.BootId != "boot-1" || len(got.SipMessages) != 4 ||
		got.WindowStartNs != t0 || got.WindowEndNs != t0+int64(300*time.Millisecond) || !bytes.Equal(got.SipMessages[0].Raw, raw) {
		t.Errorf("batch %d %s %d", got.Seq, got.AgentId, len(got.SipMessages))
	}
	if e.Counts.SIP != 4 || e.Uncompressed <= len(e.Envelope) {
		t.Errorf("counts %+v, %d bytes from %d", e.Counts, len(e.Envelope), e.Uncompressed)
	}
	// The next window starts where this one ended, with the next sequence.
	e2, _ := b.Flush(t0 + int64(1300*time.Millisecond))
	got2 := roundTrip(t, e2)
	if got2.Seq != 2 || got2.WindowStartNs != got.WindowEndNs || len(got2.SipMessages) != 0 {
		t.Errorf("second batch %+v", got2)
	}
}

func testFlow(t *testing.T) *flow.Flow {
	tb := flow.NewTable(10, 10)
	d := &dialog.Dialog{Ref: dialog.Ref{Index: 1, Gen: 1}}
	d.Media = []dialog.ExpectedMedia{{
		Offer: netip.MustParseAddrPort("192.0.2.10:10000"), Answer: netip.MustParseAddrPort("203.0.113.5:20000"),
	}}
	tb.Expect(d, 0, nil)
	f, err := tb.Match(flow.Key{Src: netip.MustParseAddrPort("192.0.2.10:10000"), Dst: netip.MustParseAddrPort("10.0.0.5:20000")}, t0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Requirements: 001/FR-011, 001/FR-013
func TestSnapshotsClosesAndUnknownValues(t *testing.T) {
	f := testFlow(t)
	// Payload type 96 without a clock rate: jitter is unknown, not 0.
	for i := range 10 {
		f.Stats.Update(t0+int64(i)*20e6, &rtp.Header{Seq: uint16(100 + i), Timestamp: uint32(i * 160), SSRC: 7, PayloadType: 96}, 200, 0)
	}
	snap := FlowSnapshot(f, []byte("call-1@example.com"))
	if snap.Stats.JitterTs != nil || snap.Stats.JitterMs != nil || snap.Stats.ClockRate != 0 {
		t.Error("unknown jitter sent as a value")
	}
	if snap.SdpAddressMismatch == nil || !bytes.Equal(snap.SdpAddressMismatch.Observed.Ip, []byte{10, 0, 0, 5}) {
		t.Errorf("mismatch %+v", snap.SdpAddressMismatch)
	}
	// With a clock rate, jitter is present; snapshots are cumulative.
	g := testFlow(t)
	for i := range 10 {
		g.Stats.Update(t0+int64(i)*20e6, &rtp.Header{Seq: uint16(i), Timestamp: uint32(i * 160), SSRC: 7}, 200, 8000)
	}
	b := newBuilder(t, 0)
	b.AddFlow(FlowSnapshot(g, []byte("call-1@example.com")))
	g.Stats.Update(t0+10*20e6, &rtp.Header{Seq: 10, Timestamp: 1600, SSRC: 7}, 200, 8000)
	b.AddFlow(FlowSnapshot(g, []byte("call-1@example.com")))
	d := &dialog.Dialog{State: dialog.Closed, CloseReason: dialog.ReasonCancel, CreatedAt: t0, ClosedAt: t0 + 5e9}
	b.AddClose(DialogClose(d, nil))
	d.AnsweredAt = t0 + 1e9
	d.CloseReason = dialog.ReasonBye
	b.AddClose(DialogClose(d, []*agentv1.FlowSnapshot{FlowSnapshot(g, nil)}))
	b.Drop("table_full", "flow", 3)
	b.Drop("table_full", "flow", 2)
	b.Drop("ring_full", "packet", 0)
	b.Drop("candidate_expired", "candidate", 1)
	tbl := summary.NewTable(summary.ModeSummary, 0, 0)
	b.SetNonInvite(NonInvite(tbl.Flush()))
	e, err := b.Flush(t0 + 1e9)
	if err != nil {
		t.Fatal(err)
	}
	got := roundTrip(t, e)
	if len(got.FlowSnapshots) != 2 || got.FlowSnapshots[0].Stats.Packets != 10 || got.FlowSnapshots[1].Stats.Packets != 11 ||
		got.FlowSnapshots[0].Stats.JitterTs == nil {
		t.Errorf("snapshots %+v", got.FlowSnapshots)
	}
	if len(got.DialogCloses) != 2 || got.DialogCloses[0].AnsweredAtNs != nil || got.DialogCloses[0].CloseReason != agentv1.CloseReason_CLOSE_REASON_CANCEL ||
		got.DialogCloses[1].GetAnsweredAtNs() != t0+1e9 || len(got.DialogCloses[1].Flows) != 1 {
		t.Errorf("closes %+v", got.DialogCloses)
	}
	if len(got.Drops) != 2 || got.Drops[0].Count != 5 || got.Drops[0].Reason != "table_full" || got.Drops[1].Kind != "candidate" ||
		got.Drops[0].WindowStartNs != t0 || got.Drops[0].WindowEndNs != t0+1e9 {
		t.Errorf("drops %+v", got.Drops)
	}
	if got.Clock != nil || got.Metrics != nil {
		t.Error("absent clock or metrics sent")
	}
	// Drops reset with the window.
	e, _ = b.Flush(t0 + 2e9)
	if got := roundTrip(t, e); len(got.Drops) != 0 || len(got.FlowSnapshots) != 0 {
		t.Error("window not reset")
	}
}

// Requirements: 001/FR-013
func TestArena(t *testing.T) {
	b := newBuilder(t, 0)
	src := []byte("INVITE sip:bob@example.com SIP/2.0")
	c := b.Copy(src)
	src[0] = 'X'
	if c[0] != 'I' {
		t.Error("copy shares the source")
	}
	// Appending to a copy must not overwrite the next one.
	d := b.Copy([]byte("second"))
	_ = append(c, '!')
	if string(d) != "second" {
		t.Errorf("arena overlap: %q", d)
	}
	if b.Copy(nil) != nil {
		t.Error("empty copy")
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	if _, err := Decode([]byte{0x22, 0x03, 1, 2, 3}); err == nil {
		t.Error("garbage decoded")
	}
}
