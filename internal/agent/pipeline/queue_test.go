// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// tally counts items per kind in the batches, and the queue_full drops
// they report.
type tally struct{ items, queueFull map[string]uint64 }

func count(t *testing.T, q *transport.Queue) tally {
	t.Helper()
	out := tally{items: map[string]uint64{}, queueFull: map[string]uint64{}}
	for e := q.Next(); e != nil; e = q.Next() {
		b, err := batch.Decode(e.Encoded)
		if err != nil {
			t.Fatal(err)
		}
		out.items["sip"] += uint64(len(b.SipMessages))
		out.items["flow_snapshot"] += uint64(len(b.FlowSnapshots))
		out.items["fingerprint"] += uint64(len(b.Fingerprints))
		out.items["dialog_close"] += uint64(len(b.DialogCloses))
		out.items["rtcp"] += uint64(len(b.RtcpReports))
		out.items["non_invite_row"] += uint64(len(b.NonInviteSummary))
		for _, d := range b.Drops {
			if d.Reason == "queue_full" {
				out.queueFull[d.Kind] += d.Count
			}
		}
	}
	return out
}

func feed(t *testing.T, q *transport.Queue, frames []synth.Frame, during func(p *Pipeline, i int)) {
	t.Helper()
	p, err := New(testConfig(), q, metrics.New(), frames[0].Time.UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	var pk capture.Packet
	for i, f := range frames {
		pk = capture.Packet{TS: f.Time.UnixNano(), Data: f.Data, WireLen: len(f.Data), LinkType: 1}
		p.Packet(&pk)
		p.Tick(pk.TS)
		if during != nil {
			during(p, i)
		}
	}
	end := frames[len(frames)-1].Time.Add(time.Second).UnixNano()
	p.Tick(end)
	p.Shutdown(end)
}

// With nothing acknowledged, a small queue drops its oldest batches; what
// is left plus the queue_full drop records equals everything the pipeline
// produced, per kind, including when the batches carrying earlier drop
// records are dropped in turn. Shrinking the queue on reload counts the
// same way.
//
// Requirements: 001/FR-019
func TestQueueFullDropsAreExact(t *testing.T) {
	frames, _ := synth.Generate(profile(), synth.Options{Calls: 30, CPS: 2, Start: synth.Epoch})
	all := transport.NewQueue(1 << 30)
	feed(t, all, frames, nil)
	want := count(t, all)
	if want.items["sip"] == 0 || want.items["flow_snapshot"] == 0 {
		t.Fatalf("nothing produced: %v", want.items)
	}

	for name, run := range map[string]func(q *transport.Queue){
		"push": func(q *transport.Queue) { feed(t, q, frames, nil) },
		"shrink": func(q *transport.Queue) {
			feed(t, q, frames, func(p *Pipeline, i int) {
				if i == len(frames)/2 {
					p.ResizeQueue(2 << 10)
				}
			})
		},
	} {
		size := 8 << 10
		if name == "shrink" {
			size = 1 << 30
		}
		q := transport.NewQueue(size)
		run(q)
		if q.DroppedBatches == 0 {
			t.Fatalf("%s: nothing dropped", name)
		}
		got := count(t, q)
		for kind, n := range want.items {
			if got.items[kind]+got.queueFull[kind] != n {
				t.Errorf("%s: %s kept %d + dropped %d, produced %d", name, kind, got.items[kind], got.queueFull[kind], n)
			}
		}
	}
}
