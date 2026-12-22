// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package instr

import (
	"bytes"
	"errors"
	"hash/fnv"
	"net/netip"
	"time"

	"github.com/peker-cloud/aztarn/internal/capture/filter"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Type is the kind of an instruction (data-model.md Instruction.type).
type Type uint8

// Types of the closed set.
const (
	Capture Type = iota + 1
	Live
)

// State is data-model.md Instruction.state.
type State uint8

// States. Refused instructions are never stored.
const (
	Active State = iota + 1
	Ended
)

// End reasons reported in InstructionResult.end_reason.
const (
	EndStop           = "stop"
	EndDuration       = "duration"
	EndBytes          = "bytes"
	EndCallEnd        = "call_end"
	EndConnectionLost = "connection_lost"
	EndShutdown       = "shutdown"
)

// Limits are the local maximums of one instruction type
// (configuration.md instructions.*).
type Limits struct {
	Enabled     bool
	MaxDuration time.Duration
	MaxBytes    uint64
	MaxActive   int
}

// Config is the local policy. Agent identity.instructions_allowed is
// Capture.Enabled and Live.Enabled: from local configuration only.
type Config struct {
	Capture Limits
	Live    Limits
}

// Full is the part of the full-length set the manager uses
// (filter.FullLengthSet satisfies it).
type Full interface {
	Add(filter.Entry) error
	RemoveOwner(p filter.Purpose, owner uint64)
}

// Deps are the manager's outputs.
type Deps struct {
	Full  Full
	Sink  CaptureSink
	Media MediaQueue
	// Send delivers an InstructionResult; false means it was not queued
	// (no connection), which is not an error: limits stay local.
	Send func(*agentv1.Frame) bool
	// Now is the monotonic clock (time.Now in production).
	Now func() time.Time
}

// Instruction is one accepted instruction (data-model.md Instruction).
type Instruction struct {
	ID                string
	Type              Type
	CallID            []byte   // the target call, or nil with criteria
	Numbers           [][]byte // criteria: normalized numbers, digits only
	Endpoints         []netip.AddrPort
	EffectiveDuration time.Duration
	EffectiveBytes    uint64
	State             State
	StartedAt         time.Time
	BytesUsed         uint64
	Packets           uint64
	EndReason         string

	owner uint64
	calls map[string]struct{} // Call-IDs matched by criteria
	live  *chunker
}

// Manager validates, clamps and enforces instructions. It is owned by the
// pipeline goroutine: the session hands instructions over a channel.
type Manager struct {
	cfg    Config
	deps   Deps
	active map[string]*Instruction
	n      [3]int // active per type
}

// NewManager returns a manager with the given policy.
func NewManager(cfg Config, deps Deps) *Manager {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Send == nil {
		deps.Send = func(*agentv1.Frame) bool { return false }
	}
	return &Manager{cfg: cfg, deps: deps, active: map[string]*Instruction{}}
}

// SetConfig applies a reloaded policy. Active instructions keep the
// limits they were accepted with.
func (m *Manager) SetConfig(cfg Config) { m.cfg = cfg }

// Busy reports whether any instruction is active: the pipeline skips
// every other call when it is false, so idle cost is one comparison.
func (m *Manager) Busy() bool { return len(m.active) > 0 }

// Active returns the number of active instructions of a type.
func (m *Manager) Active(t Type) int { return m.n[t] }

// Get returns an active instruction.
func (m *Manager) Get(id string) *Instruction { return m.active[id] }

// Handle processes one instruction from the collector and sends its
// result. Unknown types (an empty oneof) are refused with AZ-1035.
func (m *Manager) Handle(in *agentv1.Instruction) *agentv1.InstructionResult {
	var r *agentv1.InstructionResult
	switch k := in.GetKind().(type) {
	case *agentv1.Instruction_StartCapture:
		r = m.startCapture(k.StartCapture)
	case *agentv1.Instruction_StartLiveForward:
		r = m.startLive(k.StartLiveForward)
	case *agentv1.Instruction_StopCapture:
		r = m.stop(k.StopCapture.GetId(), Capture)
	case *agentv1.Instruction_StopLiveForward:
		r = m.stop(k.StopLiveForward.GetId(), Live)
	default:
		r = refused("", errcode.AgentInstrUnknownType)
	}
	m.deps.Send(&agentv1.Frame{Msg: &agentv1.Frame_InstructionResult{InstructionResult: r}})
	return r
}

func refused(id string, c errcode.Code) *agentv1.InstructionResult {
	return &agentv1.InstructionResult{Id: id, Status: agentv1.InstructionStatus_INSTRUCTION_STATUS_REFUSED, Code: c.ID()}
}

// clamp applies the smaller of the requested and local values; zero or
// negative requests get the local maximum.
func clamp(reqDur int64, reqBytes uint64, l Limits) (time.Duration, uint64) {
	d, b := l.MaxDuration, l.MaxBytes
	if reqDur > 0 && time.Duration(reqDur) < d {
		d = time.Duration(reqDur)
	}
	if reqBytes > 0 && reqBytes < b {
		b = reqBytes
	}
	return d, b
}

// admit runs the checks common to both start types.
func (m *Manager) admit(id string, t Type, l Limits) *agentv1.InstructionResult {
	switch {
	case !l.Enabled:
		return refused(id, errcode.AgentInstrDisabled)
	case id == "" || m.active[id] != nil:
		return refused(id, errcode.AgentInstrBadTarget)
	case m.n[t] >= l.MaxActive:
		return refused(id, errcode.AgentInstrTooMany)
	}
	return nil
}

func (m *Manager) startCapture(s *agentv1.StartCapture) *agentv1.InstructionResult {
	id := s.GetId()
	if r := m.admit(id, Capture, m.cfg.Capture); r != nil {
		return r
	}
	in := &Instruction{ID: id, Type: Capture}
	switch {
	case len(s.GetCallId()) > 0:
		in.CallID = bytes.Clone(s.GetCallId())
	case s.GetCriteria() != nil:
		for _, n := range s.GetCriteria().GetNumbers() {
			if d := Digits([]byte(n)); len(d) > 0 {
				in.Numbers = append(in.Numbers, d)
			}
		}
		for _, e := range s.GetCriteria().GetEndpoints() {
			a, ok := netip.AddrFromSlice(e.GetIp())
			if !ok || e.GetPort() == 0 || e.GetPort() > 0xffff {
				return refused(id, errcode.AgentInstrBadTarget)
			}
			in.Endpoints = append(in.Endpoints, netip.AddrPortFrom(a.Unmap(), uint16(e.GetPort())))
		}
		in.calls = map[string]struct{}{}
	}
	if in.CallID == nil && len(in.Numbers) == 0 && len(in.Endpoints) == 0 {
		return refused(id, errcode.AgentInstrBadTarget)
	}
	in.EffectiveDuration, in.EffectiveBytes = clamp(s.GetMaxDurationNs(), s.GetMaxBytes(), m.cfg.Capture)
	in.owner = owner(id)
	// Endpoints in the criteria are returned whole from the start.
	for _, ep := range in.Endpoints {
		if err := m.addFull(in, ep); err != nil {
			m.deps.Full.RemoveOwner(filter.PurposeCapture, in.owner)
			return refused(id, errcode.AgentInstrSetFull)
		}
	}
	return m.activate(in)
}

func (m *Manager) startLive(s *agentv1.StartLiveForward) *agentv1.InstructionResult {
	id := s.GetId()
	if r := m.admit(id, Live, m.cfg.Live); r != nil {
		return r
	}
	if len(s.GetCallId()) == 0 {
		return refused(id, errcode.AgentInstrBadTarget)
	}
	in := &Instruction{ID: id, Type: Live, CallID: bytes.Clone(s.GetCallId()), live: &chunker{}}
	in.EffectiveDuration, in.EffectiveBytes = clamp(s.GetMaxDurationNs(), s.GetMaxBytes(), m.cfg.Live)
	in.owner = owner(id)
	return m.activate(in)
}

func (m *Manager) activate(in *Instruction) *agentv1.InstructionResult {
	in.State, in.StartedAt = Active, m.deps.Now()
	m.active[in.ID] = in
	m.n[in.Type]++
	return &agentv1.InstructionResult{
		Id: in.ID, Status: agentv1.InstructionStatus_INSTRUCTION_STATUS_ACCEPTED,
		EffectiveDurationNs: int64(in.EffectiveDuration), EffectiveBytes: in.EffectiveBytes,
	}
}

// stop is idempotent: stopping an unknown or ended instruction answers
// ended with reason stop.
func (m *Manager) stop(id string, t Type) *agentv1.InstructionResult {
	if in := m.active[id]; in != nil && in.Type == t {
		return m.end(in, EndStop, false)
	}
	return &agentv1.InstructionResult{Id: id, Status: agentv1.InstructionStatus_INSTRUCTION_STATUS_ENDED, EndReason: EndStop}
}

// end finishes an instruction; send reports the result on its own (for
// ends that do not answer an instruction).
func (m *Manager) end(in *Instruction, reason string, send bool) *agentv1.InstructionResult {
	if in.live != nil {
		m.flushLive(in)
	}
	in.State, in.EndReason = Ended, reason
	delete(m.active, in.ID)
	m.n[in.Type]--
	purpose := filter.PurposeCapture
	if in.Type == Live {
		purpose = filter.PurposeLive
	}
	if m.deps.Full != nil {
		m.deps.Full.RemoveOwner(purpose, in.owner)
	}
	if in.Type == Capture && m.deps.Sink != nil {
		m.deps.Sink.Close(in.ID, reason)
	}
	r := &agentv1.InstructionResult{
		Id: in.ID, Status: agentv1.InstructionStatus_INSTRUCTION_STATUS_ENDED,
		EffectiveDurationNs: int64(in.EffectiveDuration), EffectiveBytes: in.EffectiveBytes,
		EndReason: reason, BytesUsed: in.BytesUsed,
	}
	if send {
		m.deps.Send(&agentv1.Frame{Msg: &agentv1.Frame_InstructionResult{InstructionResult: r}})
	}
	return r
}

// Tick enforces durations and flushes live chunks. The pipeline calls it
// on its timer, so limits hold while the collector is unreachable.
func (m *Manager) Tick() {
	if len(m.active) == 0 {
		return
	}
	now := m.deps.Now()
	for _, in := range m.active {
		if now.Sub(in.StartedAt) >= in.EffectiveDuration {
			m.end(in, EndDuration, true)
			continue
		}
		if in.live != nil {
			m.flushLive(in)
		}
	}
}

// ConnectionLost ends every live forward: their audio has nowhere to go.
// Captures continue to their own limits.
func (m *Manager) ConnectionLost() {
	for _, in := range m.active {
		if in.Type == Live {
			m.end(in, EndConnectionLost, true)
		}
	}
}

// Shutdown ends everything.
func (m *Manager) Shutdown() {
	for _, in := range m.active {
		m.end(in, EndShutdown, true)
	}
}

// Call describes a new or updated call for matching.
type Call struct {
	ID      []byte
	Numbers [][]byte // user parts of From and To (any form)
}

// CallStarted matches a call against active captures with criteria. It
// returns whether any active instruction now follows the call.
func (m *Manager) CallStarted(c Call) bool {
	follow := false
	for _, in := range m.active {
		if in.CallID != nil {
			if bytes.Equal(in.CallID, c.ID) {
				follow = true
			}
			continue
		}
		if in.calls == nil || len(in.Numbers) == 0 {
			continue
		}
		if matchNumbers(in.Numbers, c.Numbers) {
			in.calls[string(c.ID)] = struct{}{}
			follow = true
		}
	}
	return follow
}

// Follows reports whether an active instruction follows the call.
func (m *Manager) Follows(callID []byte) bool {
	for _, in := range m.active {
		if in.follows(callID) {
			return true
		}
	}
	return false
}

func (in *Instruction) follows(callID []byte) bool {
	if in.CallID != nil {
		return bytes.Equal(in.CallID, callID)
	}
	_, ok := in.calls[string(callID)]
	return ok
}

// Media adds the media endpoints of a followed call to the full-length
// set, so its RTP reaches user space whole. An instruction whose entries
// do not fit is ended with AZ-1033 reported as its end reason code.
func (m *Manager) Media(callID []byte, endpoints []netip.AddrPort) {
	for _, in := range m.active {
		if !in.follows(callID) {
			continue
		}
		for _, ep := range endpoints {
			if err := m.addFull(in, ep); err != nil {
				r := m.end(in, "full_length_set_full", false)
				r.Code = errcode.AgentInstrSetFull.ID()
				m.deps.Send(&agentv1.Frame{Msg: &agentv1.Frame_InstructionResult{InstructionResult: r}})
				break
			}
		}
	}
}

func (m *Manager) addFull(in *Instruction, ep netip.AddrPort) error {
	if m.deps.Full == nil {
		return nil
	}
	purpose := filter.PurposeCapture
	if in.Type == Live {
		purpose = filter.PurposeLive
	}
	err := m.deps.Full.Add(filter.Entry{
		Endpoint: filter.Endpoint{Addr: ep.Addr(), Port: ep.Port()}, Purpose: purpose, Owner: in.owner,
	})
	if errors.Is(err, filter.ErrSetFull) {
		return err
	}
	return nil
}

// Packet hands one packet to the instructions that want it: captures of
// the call (SIP, RTP, RTCP) or of an endpoint in their criteria, and live
// forwards of the call (media only: isMedia).
func (m *Manager) Packet(callID []byte, isMedia bool, ts int64, src, dst netip.AddrPort, raw []byte) {
	for _, in := range m.active {
		want := callID != nil && in.follows(callID)
		if !want && in.Type == Capture {
			for _, ep := range in.Endpoints {
				if ep == src || ep == dst {
					want = true
					break
				}
			}
		}
		if !want || in.Type == Live && !isMedia {
			continue
		}
		n := uint64(len(raw))
		if in.BytesUsed+n > in.EffectiveBytes {
			m.end(in, EndBytes, true)
			continue
		}
		in.BytesUsed += n
		in.Packets++
		if in.Type == Capture {
			if m.deps.Sink != nil {
				m.deps.Sink.Write(in.ID, ts, src, dst, raw)
			}
			continue
		}
		if in.live.add(ts, src, dst, raw) {
			m.flushLive(in)
		}
	}
}

// CallEnded ends live forwards of the call and forgets it in criteria
// captures (which continue).
func (m *Manager) CallEnded(callID []byte) {
	for _, in := range m.active {
		if in.Type == Live && bytes.Equal(in.CallID, callID) {
			m.end(in, EndCallEnd, true)
			continue
		}
		if in.calls != nil {
			delete(in.calls, string(callID))
		}
		if in.Type == Capture && in.CallID != nil && bytes.Equal(in.CallID, callID) {
			m.end(in, EndCallEnd, true)
		}
	}
}

func owner(id string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(id))
	return h.Sum64()
}

// Digits returns the digits of a number or SIP user part ("+1 (555)
// 0100" gives "15550100"). Numbers in criteria arrive normalized by the
// collector; comparing digits only makes the agent independent of the
// display form used in a SIP header.
func Digits(b []byte) []byte {
	var out []byte
	for _, c := range b {
		if c >= '0' && c <= '9' {
			out = append(out, c)
		}
	}
	return out
}

func matchNumbers(want, have [][]byte) bool {
	for _, h := range have {
		d := Digits(h)
		if len(d) == 0 {
			continue
		}
		for _, w := range want {
			if bytes.Equal(w, d) {
				return true
			}
		}
	}
	return false
}
