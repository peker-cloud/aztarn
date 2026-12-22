// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"bytes"
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/flow"
	"github.com/peker-cloud/aztarn/internal/agent/instr"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// NewInstructions creates the instruction manager of this pipeline, using
// its full-length set. Call it once, before packets flow.
func (p *Pipeline) NewInstructions(cfg instr.Config, deps instr.Deps) *instr.Manager {
	deps.Full = p.full
	p.instr = instr.NewManager(cfg, deps)
	return p.instr
}

// Instructions returns the manager, or nil.
func (p *Pipeline) Instructions() *instr.Manager { return p.instr }

// busy reports whether an instruction is active: one nil check and one
// length check on the packet path otherwise.
func (p *Pipeline) busy() bool { return p.instr != nil && p.instr.Busy() }

// Instruction handles an instruction from the collector on the pipeline
// goroutine. A start for a call already in progress makes its media
// endpoints full length at once.
func (p *Pipeline) Instruction(in *agentv1.Instruction) *agentv1.InstructionResult {
	if p.instr == nil {
		return nil
	}
	r := p.instr.Handle(in)
	if r.GetStatus() != agentv1.InstructionStatus_INSTRUCTION_STATUS_ACCEPTED {
		return r
	}
	var callID []byte
	switch k := in.GetKind().(type) {
	case *agentv1.Instruction_StartCapture:
		callID = k.StartCapture.GetCallId()
	case *agentv1.Instruction_StartLiveForward:
		callID = k.StartLiveForward.GetCallId()
	}
	if len(callID) == 0 {
		return r
	}
	if d := p.dialogs.Lookup(callID); d != nil {
		eps := mediaEndpoints(d)
		p.flows.FlowsOf(d.Ref, func(f *flow.Flow) { eps = append(eps, f.Key.Dst) })
		p.instr.Media(callID, eps)
	}
	return r
}

// ConnectionLost ends live forwards (the session ended).
func (p *Pipeline) ConnectionLost() {
	if p.instr != nil {
		p.instr.ConnectionLost()
	}
}

// mediaEndpoints returns the announced media endpoints of a dialog.
func mediaEndpoints(d *dialog.Dialog) []netip.AddrPort {
	var out []netip.AddrPort
	for i := range d.Media {
		m := &d.Media[i]
		if m.Closed {
			continue
		}
		for _, ep := range []netip.AddrPort{m.Offer, m.Answer, m.OfferRTCP, m.AnswerRTCP} {
			if ep.IsValid() && ep.Port() != 0 {
				out = append(out, ep)
			}
		}
	}
	return out
}

// uriUser returns the user part of a SIP or tel URI ("sip:alice@host",
// "<sips:+15550100@host;user=phone>", "tel:+15550100").
func uriUser(uri []byte) []byte {
	uri = bytes.TrimPrefix(bytes.TrimSpace(uri), []byte("<"))
	if i := bytes.IndexByte(uri, ':'); i >= 0 {
		uri = uri[i+1:]
	}
	if i := bytes.IndexAny(uri, "@;>"); i >= 0 {
		uri = uri[:i]
	}
	return uri
}
