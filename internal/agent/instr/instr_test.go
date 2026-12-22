// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package instr

import (
	"net/netip"
	"os"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time                      { return c.t }
func (c *fakeClock) add(d time.Duration)                 { c.t = c.t.Add(d) }
func newClock() *fakeClock                               { return &fakeClock{t: time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)} }
func (h *harness) results() []*agentv1.InstructionResult { return h.sent }

type harness struct {
	m     *Manager
	clock *fakeClock
	sink  *MemorySink
	full  *filter.FullLengthSet
	media *transport.MediaQueue
	sent  []*agentv1.InstructionResult
	conn  bool
}

func enabled() Config {
	return Config{
		Capture: Limits{Enabled: true, MaxDuration: time.Hour, MaxBytes: 100 << 20, MaxActive: 16},
		Live:    Limits{Enabled: true, MaxDuration: 30 * time.Minute, MaxBytes: 50 << 20, MaxActive: 4},
	}
}

func newHarness(cfg Config) *harness {
	h := &harness{
		clock: newClock(), sink: NewMemorySink(), full: filter.NewFullLengthSet(512, 64),
		media: transport.NewMediaQueue(1 << 20), conn: true,
	}
	h.m = NewManager(cfg, Deps{
		Full: h.full, Sink: h.sink, Media: h.media, Now: h.clock.now,
		Send: func(f *agentv1.Frame) bool {
			if !h.conn {
				return false
			}
			h.sent = append(h.sent, f.GetInstructionResult())
			return true
		},
	})
	return h
}

func capture(id string, callID string, dur time.Duration, bytes uint64) *agentv1.Instruction {
	return &agentv1.Instruction{Kind: &agentv1.Instruction_StartCapture{StartCapture: &agentv1.StartCapture{
		Id: id, Target: &agentv1.StartCapture_CallId{CallId: []byte(callID)}, MaxDurationNs: int64(dur), MaxBytes: bytes,
	}}}
}

func live(id, callID string, dur time.Duration, bytes uint64) *agentv1.Instruction {
	return &agentv1.Instruction{Kind: &agentv1.Instruction_StartLiveForward{StartLiveForward: &agentv1.StartLiveForward{
		Id: id, CallId: []byte(callID), MaxDurationNs: int64(dur), MaxBytes: bytes,
	}}}
}

var (
	epA = netip.MustParseAddrPort("192.0.2.10:10000")
	epB = netip.MustParseAddrPort("198.51.100.20:20000")
)

// TestClosedSet checks the generated oneof against the table of
// contracts/agent-protocol.md: there are exactly four instruction types.
//
// Requirements: 001/FR-022, 001/FR-024
func TestClosedSet(t *testing.T) {
	b, err := os.ReadFile("../../../specs/001-capture-agent/contracts/agent-protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	sec := string(b)
	sec = sec[regexp.MustCompile(`## Instructions`).FindStringIndex(sec)[0]:]
	sec = sec[:regexp.MustCompile(`\n## `).FindStringIndex(sec[3:])[0]+3]
	var want []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([A-Za-z]+)` \\|").FindAllStringSubmatch(sec, -1) {
		want = append(want, m[1])
	}
	var got []string
	od := (&agentv1.Instruction{}).ProtoReflect().Descriptor().Oneofs().ByName("kind")
	fields := od.Fields()
	for i := range fields.Len() {
		got = append(got, string(fields.Get(i).Message().Name()))
	}
	slices.Sort(want)
	slices.Sort(got)
	if len(want) != 4 || !slices.Equal(want, got) {
		t.Fatalf("instruction types %v, contract table %v", got, want)
	}
	// The instruction message has nothing besides the oneof.
	if n := (&agentv1.Instruction{}).ProtoReflect().Descriptor().Fields().Len(); n != 4 {
		t.Fatalf("Instruction has %d fields", n)
	}
	var _ protoreflect.FieldDescriptor = fields.Get(0)
}

// Requirements: 001/FR-022, 001/FR-023
func TestDisabledByDefault(t *testing.T) {
	h := newHarness(FromConfig(config.Defaults()))
	for _, in := range []*agentv1.Instruction{capture("c1", "x@example.com", 0, 0), live("l1", "x@example.com", 0, 0)} {
		if r := h.m.Handle(in); r.GetStatus() != agentv1.InstructionStatus_INSTRUCTION_STATUS_REFUSED || r.GetCode() != errcode.AgentInstrDisabled.ID() {
			t.Fatalf("default policy: %v", r)
		}
	}
	if h.m.Busy() {
		t.Fatal("refused instructions are active")
	}
	// Enabled by the operator: accepted.
	cfg := config.Defaults()
	cfg.Instructions.Capture.Enabled = true
	h.m.SetConfig(FromConfig(cfg))
	if r := h.m.Handle(capture("c2", "x@example.com", 0, 0)); r.GetStatus() != agentv1.InstructionStatus_INSTRUCTION_STATUS_ACCEPTED {
		t.Fatalf("enabled: %v", r)
	}
	if len(h.results()) != 3 {
		t.Fatalf("results sent: %d", len(h.results()))
	}
}

// Requirements: 001/FR-023
func TestClamping(t *testing.T) {
	h := newHarness(enabled())
	cases := []struct {
		in       *agentv1.Instruction
		dur      time.Duration
		maxBytes uint64
	}{
		{capture("a", "x@example.com", 5*time.Hour, 1<<40), time.Hour, 100 << 20},
		{capture("b", "x@example.com", time.Minute, 1000), time.Minute, 1000},
		{capture("c", "x@example.com", 0, 0), time.Hour, 100 << 20},
		{live("d", "x@example.com", 2*time.Hour, 1<<30), 30 * time.Minute, 50 << 20},
	}
	for _, c := range cases {
		r := h.m.Handle(c.in)
		if time.Duration(r.GetEffectiveDurationNs()) != c.dur || r.GetEffectiveBytes() != c.maxBytes {
			t.Errorf("%s: effective %v %d, want %v %d", r.GetId(), time.Duration(r.GetEffectiveDurationNs()), r.GetEffectiveBytes(), c.dur, c.maxBytes)
		}
	}
}

// Requirements: 001/FR-022
func TestRefusalCodes(t *testing.T) {
	cfg := enabled()
	cfg.Live.MaxActive = 1
	h := newHarness(cfg)
	h.full = nil
	small := filter.NewFullLengthSet(1, 1)
	h.m.deps.Full = small
	check := func(in *agentv1.Instruction, code errcode.Code) {
		t.Helper()
		r := h.m.Handle(in)
		if r.GetStatus() != agentv1.InstructionStatus_INSTRUCTION_STATUS_REFUSED || r.GetCode() != code.ID() {
			t.Errorf("want refused %s, got %v", code.ID(), r)
		}
	}
	check(&agentv1.Instruction{}, errcode.AgentInstrUnknownType)
	check(&agentv1.Instruction{Kind: &agentv1.Instruction_StartCapture{StartCapture: &agentv1.StartCapture{Id: "e"}}}, errcode.AgentInstrBadTarget)
	check(live("", "x@example.com", 0, 0), errcode.AgentInstrBadTarget)
	check(live("f", "", 0, 0), errcode.AgentInstrBadTarget)
	if r := h.m.Handle(live("g", "x@example.com", 0, 0)); r.GetStatus() != agentv1.InstructionStatus_INSTRUCTION_STATUS_ACCEPTED {
		t.Fatal(r)
	}
	check(live("g", "y@example.com", 0, 0), errcode.AgentInstrBadTarget) // duplicate ID
	check(live("h", "y@example.com", 0, 0), errcode.AgentInstrTooMany)
	two := &agentv1.Instruction{Kind: &agentv1.Instruction_StartCapture{StartCapture: &agentv1.StartCapture{
		Id: "i", Target: &agentv1.StartCapture_Criteria{Criteria: &agentv1.CaptureCriteria{Endpoints: []*agentv1.Endpoint{
			{Ip: epA.Addr().AsSlice(), Port: 10000}, {Ip: epB.Addr().AsSlice(), Port: 20000},
		}}},
	}}}
	check(two, errcode.AgentInstrSetFull)
	if small.Len() != 0 {
		t.Fatalf("refused capture left %d entries", small.Len())
	}
}

// Limits are enforced with the agent's own clock and counters while the
// collector is unreachable.
//
// Requirements: 001/FR-023
func TestLimitsWithoutCollector(t *testing.T) {
	h := newHarness(enabled())
	h.m.Handle(capture("dur", "a@example.com", time.Minute, 0))
	h.m.Handle(capture("bytes", "b@example.com", 0, 1000))
	h.conn = false
	h.m.CallStarted(Call{ID: []byte("a@example.com")})
	h.m.CallStarted(Call{ID: []byte("b@example.com")})
	for range 5 {
		h.m.Packet([]byte("b@example.com"), true, 1, epA, epB, make([]byte, 300))
	}
	if r, ok := h.sink.Closed("bytes"); !ok || r != EndBytes {
		t.Fatalf("bytes capture: %q %v", r, ok)
	}
	if got := len(h.sink.Packets("bytes")); got != 3 {
		t.Fatalf("stored %d packets within 1000 bytes", got)
	}
	h.clock.add(59 * time.Second)
	h.m.Tick()
	if h.m.Get("dur") == nil {
		t.Fatal("ended early")
	}
	h.clock.add(time.Second)
	h.m.Tick()
	if r, ok := h.sink.Closed("dur"); !ok || r != EndDuration || h.m.Busy() {
		t.Fatalf("duration capture: %q %v", r, ok)
	}
}

// Requirements: 001/FR-022, 001/FR-023
func TestLiveForward(t *testing.T) {
	h := newHarness(enabled())
	h.m.Handle(live("l", "c@example.com", 0, 0))
	h.m.CallStarted(Call{ID: []byte("c@example.com")})
	h.m.Media([]byte("c@example.com"), []netip.AddrPort{epA, epB})
	if h.full.Count(filter.PurposeLive) != 2 {
		t.Fatalf("full-length entries: %d", h.full.Count(filter.PurposeLive))
	}
	h.m.Packet([]byte("c@example.com"), false, 1, epA, epB, []byte("INVITE"))
	for range 10 {
		h.m.Packet([]byte("c@example.com"), true, 1, epA, epB, make([]byte, 172))
	}
	h.m.Tick()
	f := h.media.Pop()
	if f == nil || len(f.GetMediaChunk().GetPackets()) != 10 {
		t.Fatalf("chunk: %v", f)
	}
	// A large burst is split into chunks below 64 KiB.
	for range 1000 {
		h.m.Packet([]byte("c@example.com"), true, 1, epA, epB, make([]byte, 172))
	}
	h.m.Tick()
	for f := h.media.Pop(); f != nil; f = h.media.Pop() {
		n := 0
		for _, p := range f.GetMediaChunk().GetPackets() {
			n += len(p.GetRaw())
		}
		if n > MaxChunk {
			t.Fatalf("chunk of %d bytes", n)
		}
	}
	h.m.ConnectionLost()
	if h.m.Busy() || h.full.Count(filter.PurposeLive) != 0 {
		t.Fatal("live forward survived the connection")
	}
	last := h.results()[len(h.results())-1]
	if last.GetEndReason() != EndConnectionLost {
		t.Fatalf("end reason %q", last.GetEndReason())
	}
	// Call end also ends a live forward; stop is idempotent.
	h.m.Handle(live("l2", "d@example.com", 0, 0))
	h.m.CallEnded([]byte("d@example.com"))
	if h.m.Busy() {
		t.Fatal("live forward survived the call")
	}
	for range 2 {
		r := h.m.Handle(&agentv1.Instruction{Kind: &agentv1.Instruction_StopLiveForward{StopLiveForward: &agentv1.StopLiveForward{Id: "l2"}}})
		if r.GetStatus() != agentv1.InstructionStatus_INSTRUCTION_STATUS_ENDED {
			t.Fatal(r)
		}
	}
}

// Requirements: 001/FR-022
func TestLiveBufferDropsOnOverflow(t *testing.T) {
	h := newHarness(enabled())
	h.media = transport.NewMediaQueue(MaxChunk)
	h.m.deps.Media = h.media
	h.m.Handle(live("l", "c@example.com", 0, 0))
	for range 2000 {
		h.m.Packet([]byte("c@example.com"), true, 1, epA, epB, make([]byte, 172))
	}
	if in := h.m.Get("l"); in.DroppedChunks() == 0 || h.media.Bytes() > MaxChunk {
		t.Fatalf("dropped %d, queued %d", in.DroppedChunks(), h.media.Bytes())
	}
}

// Requirements: 001/FR-022
func TestCaptureCriteria(t *testing.T) {
	h := newHarness(enabled())
	h.m.Handle(&agentv1.Instruction{Kind: &agentv1.Instruction_StartCapture{StartCapture: &agentv1.StartCapture{
		Id: "n", Target: &agentv1.StartCapture_Criteria{Criteria: &agentv1.CaptureCriteria{Numbers: []string{"+15550100"}}},
	}}})
	if h.m.CallStarted(Call{ID: []byte("other@example.com"), Numbers: [][]byte{[]byte("15550199")}}) {
		t.Fatal("matched another number")
	}
	if !h.m.CallStarted(Call{ID: []byte("m@example.com"), Numbers: [][]byte{[]byte("alice"), []byte("15550100")}}) {
		t.Fatal("number not matched")
	}
	h.m.Packet([]byte("m@example.com"), false, 1, epA, epB, []byte("INVITE"))
	h.m.Packet([]byte("other@example.com"), false, 1, epA, epB, []byte("INVITE"))
	if n := len(h.sink.Packets("n")); n != 1 {
		t.Fatalf("captured %d packets", n)
	}
	h.m.CallEnded([]byte("m@example.com"))
	if !h.m.Busy() {
		t.Fatal("criteria capture ended with one call")
	}
}
