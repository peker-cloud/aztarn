// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

// Reload applies the values of cfg that may change on SIGHUP. It runs on
// the pipeline goroutine between blocks, so every packet sees either the
// old values or the new ones, never a mix. Table sizes (dialogs, flows,
// candidates, TCP streams, fragments, full-length entries) are restart
// keys and keep their values; existing dialogs and flows are kept.
func (p *Pipeline) Reload(cfg Config) {
	keep := p.cfg
	cfg.AgentID, cfg.BootID, cfg.Interfaces = keep.AgentID, keep.BootID, keep.Interfaces
	cfg.Dialogs, cfg.Flows, cfg.Candidates = keep.Dialogs, keep.Flows, keep.Candidates
	cfg.TCPStreams, cfg.FragmentTable = keep.TCPStreams, keep.FragmentTable
	cfg.FullLength, cfg.FullLengthFP = keep.FullLength, keep.FullLengthFP
	p.cfg = cfg

	p.sipPort, p.wsPort, p.rtpPort = portSet{}, portSet{}, portSet{}
	for _, x := range cfg.SIPPorts {
		p.sipPort.add(x)
	}
	for _, x := range cfg.WSPorts {
		p.wsPort.add(x)
	}
	for _, r := range cfg.RTPRanges {
		for x := uint32(r.Lo); x <= uint32(r.Hi); x++ {
			p.rtpPort.add(uint16(x))
		}
	}
	p.summary.Mode, p.summary.SampleEvery = cfg.NonInvite, uint64(max(cfg.SampleEvery, 1))
	if cfg.MaxRows > 0 {
		p.summary.Max = cfg.MaxRows
	}
	if cfg.TCPBuffer > 0 {
		p.tcp.MaxBuffer = cfg.TCPBuffer
	}
	p.flows.SilenceThresh = cfg.SilenceThreshold
	p.flows.FingerprintN = cfg.FingerprintPackets
	p.limitWindow()
	p.dialogs.Timeouts = cfg.Timeouts
	if cfg.BatchInterval > 0 {
		p.builder.Interval = cfg.BatchInterval
	}
	if cfg.BatchMaxBytes > 0 {
		p.builder.MaxBytes = cfg.BatchMaxBytes
	}
}

// Config returns the values in effect.
func (p *Pipeline) Config() Config { return p.cfg }
