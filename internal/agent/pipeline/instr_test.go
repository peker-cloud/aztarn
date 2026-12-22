// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/instr"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// An instruction for a call in progress makes its media full length,
// stores its packets, and ends with the call.
//
// Requirements: 001/FR-022, 001/FR-023
func TestInstructionOnCallInProgress(t *testing.T) {
	prof := profile()
	prof.CallMix = synth.CallMix{AnswerRatio: 1}
	prof.Duration = synth.Duration{Mu: math.Log(4), Sigma: 0.01, CapS: 5}
	prof.Noise = synth.Noise{}
	frames, _ := synth.Generate(prof, synth.Options{Calls: 1, CPS: 1, Start: synth.Epoch})
	p, err := New(testConfig(), transport.NewQueue(1<<30), metrics.New(), frames[0].Time.UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	sink := instr.NewMemorySink()
	media := transport.NewMediaQueue(1 << 20)
	var results []*agentv1.InstructionResult
	clock := frames[0].Time
	m := p.NewInstructions(instr.Config{
		Capture: instr.Limits{Enabled: true, MaxDuration: time.Hour, MaxBytes: 1 << 30, MaxActive: 16},
		Live:    instr.Limits{Enabled: true, MaxDuration: time.Hour, MaxBytes: 1 << 30, MaxActive: 4},
	}, instr.Deps{
		Sink: sink, Media: media, Now: func() time.Time { return clock },
		Send: func(f *agentv1.Frame) bool { results = append(results, f.GetInstructionResult()); return true },
	})

	feed := func(f synth.Frame) {
		clock = f.Time
		pk := capture.Packet{TS: f.Time.UnixNano(), Data: f.Data, WireLen: len(f.Data), LinkType: 1}
		p.Packet(&pk)
		p.Tick(f.Time.UnixNano())
	}
	half := len(frames) / 2
	for _, f := range frames[:half] {
		feed(f)
	}
	var callID []byte
	for _, f := range frames {
		if i := bytes.Index(f.Data, []byte("\r\nCall-ID: ")); i >= 0 {
			rest := f.Data[i+11:]
			callID = append([]byte(nil), rest[:bytes.Index(rest, []byte("\r\n"))]...)
			break
		}
	}
	if callID == nil || p.dialogs.Lookup(callID) == nil {
		t.Fatalf("no open call %q at half time", callID)
	}
	for _, in := range []*agentv1.Instruction{
		{Kind: &agentv1.Instruction_StartCapture{StartCapture: &agentv1.StartCapture{Id: "cap", Target: &agentv1.StartCapture_CallId{CallId: callID}}}},
		{Kind: &agentv1.Instruction_StartLiveForward{StartLiveForward: &agentv1.StartLiveForward{Id: "live", CallId: callID}}},
	} {
		if r := p.Instruction(in); r.GetStatus() != agentv1.InstructionStatus_INSTRUCTION_STATUS_ACCEPTED {
			t.Fatal(r)
		}
	}
	if p.full.Count(filter.PurposeCapture) == 0 || p.full.Count(filter.PurposeLive) == 0 {
		t.Fatal("no full-length entries for the call in progress")
	}
	for _, f := range frames[half:] {
		feed(f)
	}
	if m.Busy() {
		t.Fatal("instructions survived the end of the call")
	}
	if p.full.Count(filter.PurposeCapture)+p.full.Count(filter.PurposeLive) != 0 {
		t.Fatal("full-length entries left behind")
	}
	if r, ok := sink.Closed("cap"); !ok || r != instr.EndCallEnd {
		t.Fatalf("capture end: %q %v", r, ok)
	}
	pk := sink.Packets("cap")
	if len(pk) < 10 {
		t.Fatalf("captured %d packets", len(pk))
	}
	sawBye := false
	for _, x := range pk {
		if len(x.Raw) > 3 && string(x.Raw[:3]) == "BYE" {
			sawBye = true
		}
	}
	if !sawBye {
		t.Fatal("the capture misses the BYE")
	}
	chunks := 0
	for f := media.Pop(); f != nil; f = media.Pop() {
		chunks++
	}
	if chunks == 0 {
		t.Fatal("no live chunks")
	}
	ended := 0
	for _, r := range results {
		if r.GetStatus() == agentv1.InstructionStatus_INSTRUCTION_STATUS_ENDED && r.GetEndReason() == instr.EndCallEnd {
			ended++
		}
	}
	if ended != 2 {
		t.Fatalf("%d ended results", ended)
	}
}
