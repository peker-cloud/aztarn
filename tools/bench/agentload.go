// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"io"
	"math"
	"time"

	"github.com/peker-cloud/aztarn/internal/replay"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// agentLoad is the traffic of the agent benchmark: calls through a B2BUA
// that sends the audio on. Each one is two calls for the agent, with four
// streams of 50 packets per second.
type agentLoad struct {
	Calls int // simultaneous, as the agent counts them
	CPS   int // new ones per second
	For   time.Duration
}

// length is how long each call lasts, so that Calls go on at any time.
func (l agentLoad) length() time.Duration {
	return time.Duration(l.Calls) * time.Second / time.Duration(max(l.CPS, 1))
}

// open is a pass over the traffic. It has a part of it in memory.
func (l agentLoad) open() (replay.Source, io.Closer, error) {
	return &loadSource{agentLoad: l}, io.NopCloser(nil), nil
}

type loadSource struct {
	agentLoad
	part    int // the next one
	pending []synth.Frame
}

// until is when the next part begins: what comes later has to wait for it.
func (s *loadSource) until() time.Time { return synth.Epoch.Add(time.Duration(s.part) * s.length()) }

func (s *loadSource) Next() (*replay.Frame, error) {
	for len(s.pending) == 0 || !s.pending[0].Time.Before(s.until()) {
		if s.until().Sub(synth.Epoch) >= s.For {
			break
		}
		s.more()
	}
	if len(s.pending) == 0 || s.pending[0].Time.Sub(synth.Epoch) >= s.For {
		return nil, io.EOF
	}
	f := &s.pending[0]
	s.pending = s.pending[1:]
	return &replay.Frame{Time: f.Time, LinkType: 1, Data: f.Data}, nil
}

// more generates the calls that start during the next part.
func (s *loadSource) more() {
	seconds := s.length().Seconds()
	n := s.Calls / 2
	p := &synth.Profile{
		Seed: uint64(s.part + 1), CallMix: synth.CallMix{AnswerRatio: 1},
		Duration: synth.Duration{Mu: math.Log(seconds), Sigma: 0.01, CapS: seconds + 1},
		Codecs:   []synth.Codec{{Name: "PCMU", PayloadType: 0, Bytes: 160, Weight: 1}},
		Topology: synth.Topology{B2BUALegs: 2, RelayMedia: true},
	}
	next, _ := synth.Generate(p, synth.Options{Calls: n, First: s.part * n, CPS: float64(n) / seconds, Start: s.until()})
	s.part++
	old := s.pending
	s.pending = make([]synth.Frame, 0, len(old)+len(next))
	for len(old) > 0 && len(next) > 0 {
		if next[0].Time.Before(old[0].Time) {
			s.pending, next = append(s.pending, next[0]), next[1:]
		} else {
			s.pending, old = append(s.pending, old[0]), old[1:]
		}
	}
	s.pending = append(append(s.pending, old...), next...)
}
