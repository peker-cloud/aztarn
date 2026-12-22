// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package clockcorr

import (
	"fmt"
	"math"
	"net/netip"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// Source is data-model.md `Clock offset record.source`.
type Source string

// Correction sources.
const (
	Measured  Source = "measured"
	Estimated Source = "estimated"
	None      Source = "none"
)

// ParseSource accepts only the values of data-model.md.
func ParseSource(s string) (Source, error) {
	switch v := Source(s); v {
	case Measured, Estimated, None:
		return v, nil
	}
	return "", fmt.Errorf("%q is not a correction source", s)
}

// Record is data-model.md Clock offset record. Corrected = capture − OffsetNS.
type Record struct {
	NodeID           string    `json:"node_id"`
	OffsetNS         int64     `json:"offset_ns"`
	Source           Source    `json:"source"`
	EstimatedAgainst string    `json:"estimated_against,omitempty"`
	Confidence       float64   `json:"confidence"` // [0, 1]; 1 for measured
	Samples          uint32    `json:"samples"`
	At               time.Time `json:"at"`
}

// Limits of data-model.md.
const (
	MaxSegmentPoints = 64  // measured values kept per node
	MaxPairSamples   = 512 // samples per estimated pair and direction
	SampleWindow     = 5 * time.Minute
	SaturateSamples  = 32 // confidence stops growing with more samples
)

// Config holds the thresholds (contracts/configuration.md clock.*).
type Config struct {
	OffsetThreshold time.Duration
	StepThreshold   time.Duration
	MinConfidence   float64
}

// Dir is the direction of a message between a HEP node H and an agent node A.
type Dir uint8

// Directions.
const (
	DirUnknown Dir = iota
	DirAtoH        // sent past A first: d = offset + transit
	DirHtoA        // sent past H first: d = offset − transit
)

type point struct {
	atNS   int64 // collector time of the value
	offset int64
	step   bool // starts a new segment
}

type sample struct {
	atNS int64
	d    int64
}

type pair struct {
	agent   string
	samples [3][]sample // by Dir
}

type node struct {
	points  []point // measured
	pairs   []*pair // estimated (HEP nodes)
	est     *Record // current estimate
	over    bool    // |offset| above the threshold
	addrs   map[netip.Addr]uint32
	lastRec Record
}

// Corrector keeps every node's offset to the collector clock (R-10). It is
// safe for concurrent use by the shards.
type Corrector struct {
	mu     sync.RWMutex
	cfg    Config
	nodes  map[string]*node
	events func(observe.Event)
	reg    *metrics.Registry
}

// New returns a corrector. events and reg may be nil.
func New(cfg Config, events func(observe.Event), reg *metrics.Registry) *Corrector {
	return &Corrector{cfg: cfg, nodes: map[string]*node{}, events: events, reg: reg}
}

// SetConfig applies new thresholds (SIGHUP).
func (c *Corrector) SetConfig(cfg Config) {
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
}

func (c *Corrector) node(id string) *node {
	n := c.nodes[id]
	if n == nil {
		n = &node{addrs: map[netip.Addr]uint32{}}
		c.nodes[id] = n
	}
	return n
}

// Measured records an offset an agent measured against the collector
// (its ClockStatus), at collector time at.
func (c *Corrector) Measured(nodeID string, at time.Time, offsetNS int64) {
	var evs []observe.Event
	c.mu.Lock()
	n := c.node(nodeID)
	p := point{atNS: at.UnixNano(), offset: offsetNS}
	if len(n.points) > 0 {
		last := n.points[len(n.points)-1]
		if delta := abs(offsetNS - last.offset); delta > int64(c.cfg.StepThreshold) {
			p.step = true
			evs = append(evs, observe.Event{Type: observe.EventClockStep, Subject: nodeID, Value: millis(delta), Threshold: millis(int64(c.cfg.StepThreshold)), Unit: "ms", At: at})
		}
		if p.atNS <= last.atNS {
			p.atNS = last.atNS + 1 // keep the points strictly ordered
		}
	}
	n.points = append(n.points, p)
	if len(n.points) > MaxSegmentPoints {
		n.points = slices.Delete(n.points, 0, len(n.points)-MaxSegmentPoints)
		n.points[0].step = true
	}
	rec := Record{NodeID: nodeID, OffsetNS: offsetNS, Source: Measured, Confidence: 1, Samples: uint32(len(n.points)), At: at}
	evs = append(evs, c.threshold(n, rec)...)
	n.lastRec = rec
	c.mu.Unlock()
	c.publish(rec, evs)
}

// threshold returns a clock_offset event when |offset| crosses above the
// threshold. Called with the lock held.
func (c *Corrector) threshold(n *node, rec Record) []observe.Event {
	over := abs(rec.OffsetNS) > int64(c.cfg.OffsetThreshold)
	defer func() { n.over = over }()
	if over && !n.over {
		return []observe.Event{{Type: observe.EventClockOffset, Subject: rec.NodeID, Value: millis(rec.OffsetNS), Threshold: millis(int64(c.cfg.OffsetThreshold)), Unit: "ms", At: rec.At}}
	}
	return nil
}

func (c *Corrector) publish(rec Record, evs []observe.Event) {
	if c.reg != nil {
		c.reg.Gauge("collector_node_clock_offset_seconds", rec.NodeID, string(rec.Source)).Set(float64(rec.OffsetNS) / 1e9)
		if rec.Source == Estimated {
			c.reg.Gauge("collector_node_clock_confidence", rec.NodeID).Set(rec.Confidence)
		}
	}
	if c.events != nil {
		for _, e := range evs {
			c.events(e)
		}
	}
}

// Correct returns the corrected time of a capture on nodeID and the
// correction used. Without a usable offset the capture time is returned
// with Source None: the hop is uncorrected.
func (c *Corrector) Correct(nodeID string, captureNS int64) (int64, Record) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	n := c.nodes[nodeID]
	switch {
	case n == nil:
	case len(n.points) > 0:
		off := interpolate(n.points, captureNS)
		return captureNS - off, Record{NodeID: nodeID, OffsetNS: off, Source: Measured, Confidence: 1, Samples: uint32(len(n.points)), At: n.lastRec.At}
	case n.est != nil && n.est.Confidence >= c.cfg.MinConfidence:
		return captureNS - n.est.OffsetNS, *n.est
	}
	return captureNS, Record{NodeID: nodeID, Source: None}
}

// interpolate returns the offset at capture time c (node clock): linear
// between two values of one segment, constant outside them. A step starts
// a new segment, so no value is interpolated across it.
func interpolate(pts []point, c int64) int64 {
	// The collector time of the capture is close to c − offset; the
	// latest offset is precise enough to pick the segment.
	t := c - pts[len(pts)-1].offset
	i := sort.Search(len(pts), func(i int) bool { return pts[i].atNS > t })
	switch {
	case i == 0:
		return pts[0].offset
	case i == len(pts):
		return pts[len(pts)-1].offset
	}
	a, b := pts[i-1], pts[i]
	if b.step {
		return a.offset // the step happened after a: keep a's segment
	}
	f := float64(t-a.atNS) / float64(b.atNS-a.atNS)
	return a.offset + int64(math.Round(f*float64(b.offset-a.offset)))
}

// HasMeasured reports whether a node has measured offsets.
func (c *Corrector) HasMeasured(nodeID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	n := c.nodes[nodeID]
	return n != nil && len(n.points) > 0
}

// LearnAddrs counts the addresses an agent node captures; the most frequent
// is the node's own (every packet it captures has it as source or
// destination), which tells the direction of a message.
func (c *Corrector) LearnAddrs(nodeID string, src, dst netip.Addr) {
	c.mu.Lock()
	n := c.node(nodeID)
	for _, a := range [2]netip.Addr{src, dst} {
		if _, ok := n.addrs[a]; ok || len(n.addrs) < 64 {
			n.addrs[a]++
		}
	}
	c.mu.Unlock()
}

// Direction tells whether a message from src to dst passed agent node A
// before or after the other node.
func (c *Corrector) Direction(agentNode string, src, dst netip.Addr) Dir {
	c.mu.RLock()
	defer c.mu.RUnlock()
	n := c.nodes[agentNode]
	if n == nil {
		return DirUnknown
	}
	var own netip.Addr
	var best uint32
	for a, k := range n.addrs {
		if k > best || (k == best && a.Less(own)) {
			own, best = a, k
		}
	}
	switch own {
	case src:
		return DirAtoH
	case dst:
		return DirHtoA
	}
	return DirUnknown
}

// Sample adds d = t_H − t_A(corrected) for one message seen on HEP node h
// and agent node a, and updates h's estimate (R-10).
func (c *Corrector) Sample(h, a string, dir Dir, d int64, at time.Time) {
	var evs []observe.Event
	var rec *Record
	c.mu.Lock()
	n := c.node(h)
	var p *pair
	for _, x := range n.pairs {
		if x.agent == a {
			p = x
		}
	}
	if p == nil {
		p = &pair{agent: a}
		n.pairs = append(n.pairs, p)
	}
	now := at.UnixNano()
	s := append(p.samples[dir], sample{atNS: now, d: d})
	cut := 0
	for cut < len(s) && (now-s[cut].atNS > int64(SampleWindow) || len(s)-cut > MaxPairSamples) {
		cut++
	}
	p.samples[dir] = slices.Delete(s, 0, cut)
	if best := c.best(h, n, now); best != nil {
		if n.est != nil && abs(best.OffsetNS-n.est.OffsetNS) > int64(c.cfg.StepThreshold) {
			evs = append(evs, observe.Event{Type: observe.EventClockStep, Subject: h, Value: millis(abs(best.OffsetNS - n.est.OffsetNS)), Threshold: millis(int64(c.cfg.StepThreshold)), Unit: "ms", At: at})
		}
		best.At = at
		n.est = best
		if best.Confidence >= c.cfg.MinConfidence {
			evs = append(evs, c.threshold(n, *best)...)
		}
		rec = best
	}
	c.mu.Unlock()
	if rec != nil {
		c.publish(*rec, evs)
	}
}

// best returns the most confident estimate over the node's pairs.
func (c *Corrector) best(h string, n *node, now int64) *Record {
	var out *Record
	for _, p := range n.pairs {
		r := estimate(p, now)
		if r != nil && (out == nil || r.Confidence > out.Confidence) {
			r.NodeID = h
			out = r
		}
	}
	return out
}

// estimate is the minimum-transit estimate of one pair. A→H samples are
// offset + transit, so their minimum is the closest to the offset; H→A
// samples are offset − transit, so their maximum is. With both directions
// the transit cancels; with one direction it is assumed to be zero and
// the confidence is halved.
func estimate(p *pair, now int64) *Record {
	ah, ha, un := p.samples[DirAtoH], p.samples[DirHtoA], p.samples[DirUnknown]
	var off, spread float64
	n := 0
	oneDir := true
	switch {
	case len(ah) > 0 && len(ha) > 0:
		lo, s1 := low(ah)
		hi, s2 := high(ha)
		off, spread, n, oneDir = (lo+hi)/2, (s1+s2)/2, len(ah)+len(ha), false
	case len(ah) > 0:
		off, spread = low(ah)
		n = len(ah)
	case len(ha) > 0:
		off, spread = high(ha)
		n = len(ha)
	case len(un) > 0:
		// Without direction: the midpoint of the extremes, still one-sided.
		lo, s1 := low(un)
		hi, s2 := high(un)
		off, spread, n = (lo+hi)/2, (s1+s2)/2, len(un)
	default:
		return nil
	}
	conf := math.Min(float64(n), SaturateSamples) / SaturateSamples
	conf /= 1 + spread/float64(time.Millisecond)
	if oneDir {
		conf /= 2
	}
	return &Record{OffsetNS: int64(math.Round(off)), Source: Estimated, EstimatedAgainst: p.agent, Confidence: conf, Samples: uint32(n), At: time.Unix(0, now)}
}

// low returns the minimum and its distance to the 10th percentile.
func low(s []sample) (float64, float64) {
	d := sortedD(s)
	return float64(d[0]), float64(d[len(d)/10] - d[0])
}

// high returns the maximum and its distance to the 90th percentile.
func high(s []sample) (float64, float64) {
	d := sortedD(s)
	top := d[len(d)-1]
	return float64(top), float64(top - d[len(d)-1-len(d)/10])
}

func sortedD(s []sample) []int64 {
	d := make([]int64, len(s))
	for i, x := range s {
		d[i] = x.d
	}
	slices.Sort(d)
	return d
}

// Get returns the current record of a node.
func (c *Corrector) Get(nodeID string) (Record, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	n := c.nodes[nodeID]
	switch {
	case n == nil:
		return Record{}, false
	case len(n.points) > 0:
		return n.lastRec, true
	case n.est != nil:
		r := *n.est
		if r.Confidence < c.cfg.MinConfidence {
			r.Source = None
		}
		return r, true
	}
	return Record{NodeID: nodeID, Source: None}, true
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

func millis(ns int64) float64 { return float64(ns) / 1e6 }
