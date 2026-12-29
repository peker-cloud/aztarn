// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"bytes"
	"context"
	"maps"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/order"
	"github.com/peker-cloud/aztarn/internal/correlation"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/sdp"
)

// TickEvery is the live emission tick; EmitEvery the coalescing period
// per call (research R-12).
const (
	TickEvery = 100 * time.Millisecond
	EmitEvery = time.Second
)

// Config is what a shard needs from collector.yaml.
type Config struct {
	DedupWindow time.Duration
	Limits      Limits
	Timeouts    Timeouts // close rules; zero values take the defaults
	// SeriesStep is the first step of the series of a stream that begins; 0
	// takes the default.
	SeriesStep time.Duration
}

func (c Config) withDefaults() Config {
	c.Timeouts = c.Timeouts.withDefaults()
	if c.SeriesStep <= 0 {
		c.SeriesStep = DefaultSeriesStep
	}
	return c
}

// Late takes messages for calls that already closed (research R-14):
// one late index per shard, used only by the shard goroutine.
type Late interface {
	// Closed indexes a call that just closed.
	Closed(c *Call, now time.Time)
	// Message reports whether a SIP item belongs to an indexed closed
	// call; it is then a late addition or counted late_dropped, never a
	// new call. correctedNS and corr are the item's clock correction.
	Message(it *ingest.Item, correctedNS int64, corr clockcorr.Record, now time.Time) bool
}

// Deps are the shared parts a shard works with.
type Deps struct {
	Clock      clock.Clock
	Corrector  *clockcorr.Corrector
	Flows      *ingest.FlowIndex
	Index      *live.Index
	Hub        *live.Hub
	Correlator Correlator
	Metrics    *metrics.Registry
	// NonInvite receives items that belong to no call: non-INVITE rows
	// and non-INVITE messages outside a dialog (FR-013). May be nil.
	NonInvite func(ingest.Item)
	// Closed receives each call the shard closed. May be nil.
	Closed func(*Call)
	// Evicted receives each trying call evicted at the active-call cap:
	// counted in the aggregates, never stored. May be nil.
	Evicted func(*Call)
	// Dropped receives each initial INVITE dropped at the active-call cap
	// because no call could be evicted. May be nil.
	Dropped func(*ingest.Item)
	// Events receives collector events (cap_reached). May be nil.
	Events func(observe.Event)
	// Late indexes closed calls and takes their late messages. May be nil.
	Late Late
	// Series bounds the memory of the series, and Coverage knows what each
	// node sees; the shards share both. Nil has its own with the defaults.
	Series   *SeriesBudget
	Coverage *Coverage
	// Drops returns when a node lost data between two times. May be nil.
	Drops func(node string, from, to int64) []nodes.Drop
	// Heard returns up to when what a node saw has arrived, and false for one
	// of which that is not known. May be nil.
	Heard func(node string) (int64, bool)
	// Looks evaluates the calls in progress. May be nil.
	Looks Looker
	// Names gives the calls their trunks and numbers. May be nil.
	Names *Names
	// Moved is told when a call in progress begins (before is nil), ends
	// (after is nil) or counts elsewhere. May be nil.
	Moved func(before, after *Presence)
}

// Presence says where a call in progress counts (006 R-16).
type Presence struct {
	Node              string // that observed it first
	TrunkIn, TrunkOut string
	Tenant, TenantOut string // the second one only when it is another one
	Finding           bool   // it has a finding so far that lasts and is not suppressed
	Destination       string // group of the called number
	Partial           bool   // its beginning was not observed
}

// present tells where a call in progress counts now, when that is new.
func (s *Shard) present(c *Call) {
	if s.d.Moved == nil {
		return
	}
	n := c.Named()
	now := Presence{TrunkIn: n.TrunkIn, TrunkOut: n.TrunkOut, Tenant: n.Tenant, TenantOut: n.TenantOut, Destination: n.Destination, Partial: c.Partial, Finding: slices.ContainsFunc(c.look.found, live.Provisional.Active)}
	if len(c.Hops) > 0 {
		now.Node = c.Hops[0].First().Node
	}
	switch {
	case c.presence == nil:
		s.d.Moved(nil, &now)
	case *c.presence != now:
		s.d.Moved(c.presence, &now)
	default:
		return
	}
	c.presence = &now
}

// Shard owns the calls of one shard. Only its goroutine touches them.
type Shard struct {
	id     int
	cfg    Config
	d      Deps
	part   *live.Part
	calls  map[string]*Call
	peak   int // most active calls since s.calls was last rebuilt
	dpeak  int // most dirty calls since s.dirty was last rebuilt
	media  map[netip.AddrPort]*Call
	dirty  map[*Call]struct{}
	cfgCh  chan Config
	copies chan copyRequest
	// stopped is closed when Run returns.
	stopped chan struct{}
	stop    sync.Once
	drops   map[string]*metrics.Counter
	active  *metrics.Gauge
	timers  *timers
	looks   *timers
	evict   evictor

	capEvent time.Time // last cap_reached event
}

// NewShard returns shard id.
func NewShard(id int, cfg Config, d Deps) *Shard {
	if d.Correlator == nil {
		d.Correlator = NopCorrelator{}
	}
	if d.Metrics == nil {
		d.Metrics = metrics.New()
	}
	if d.Series == nil {
		d.Series = NewSeriesBudget(DefaultSeriesBytes, d.Metrics)
	}
	if d.Coverage == nil {
		d.Coverage = NewCoverage(CoverageEntries, d.Metrics)
	}
	s := &Shard{
		id: id, cfg: cfg, d: d, part: d.Index.Part(id),
		calls: map[string]*Call{}, media: map[netip.AddrPort]*Call{}, dirty: map[*Call]struct{}{},
		cfgCh: make(chan Config, 1), copies: make(chan copyRequest, maxCopies), stopped: make(chan struct{}), drops: map[string]*metrics.Counter{},
		active: d.Metrics.Gauge("collector_active_calls"), timers: newTimers(timerClose), looks: newTimers(timerLook),
	}
	s.cfg = s.cfg.withDefaults()
	return s
}

// SetConfig hands a new configuration to the shard's goroutine (SIGHUP).
func (s *Shard) SetConfig(c Config) {
	select {
	case <-s.cfgCh:
	default:
	}
	s.cfgCh <- c
}

// Len returns the number of active calls (shard goroutine only).
func (s *Shard) Len() int { return len(s.calls) }

// Call returns an active call by Call-ID (shard goroutine only).
func (s *Shard) Call(callID string) *Call { return s.calls[callID] }

// Calls returns every active call (shard goroutine only).
func (s *Shard) Calls() []*Call {
	out := make([]*Call, 0, len(s.calls))
	for _, c := range s.calls {
		out = append(out, c)
	}
	return out
}

func (s *Shard) drop(reason string) {
	c := s.drops[reason]
	if c == nil {
		c = s.d.Metrics.Counter("collector_drops_total", reason)
		s.drops[reason] = c
	}
	c.Inc()
}

// Run processes the inbox until it closes, emitting live events every tick
// and as soon as the inbox is drained (a batch fully applied), so changes
// whose call may emit are not held until the next tick.
func (s *Shard) Run(ctx context.Context, inbox <-chan ingest.Item) {
	t := s.d.Clock.NewTicker(TickEvery)
	defer t.Stop()
	defer s.stop.Do(func() { close(s.stopped) })
	done := ctx.Done()
	for {
		select {
		case it, ok := <-inbox:
			if !ok {
				// The router closed: the collector stops (FR-030).
				s.CloseAll(CloseShutdown, s.d.Clock.Now())
				return
			}
			s.Handle(it)
			if len(inbox) == 0 && len(s.dirty) > 0 {
				s.Tick(s.d.Clock.Now())
			}
		case now := <-t.C():
			s.Tick(now)
		case c := <-s.cfgCh:
			s.apply(c)
		case r := <-s.copies:
			s.copyCall(r)
		case <-done:
			// Keep draining until the router closes the inbox on stop.
			done = nil
		}
	}
}

// apply puts a new configuration in effect: a lowered active-call cap
// evicts, and open calls get the deadlines of the new timeouts.
func (s *Shard) apply(c Config) {
	c = c.withDefaults()
	changed := c.Timeouts != s.cfg.Timeouts
	s.cfg = c
	s.shrink(s.d.Clock.Now())
	if changed {
		for _, call := range s.calls {
			s.schedule(call)
		}
	}
}

// Handle applies one item.
func (s *Shard) Handle(it ingest.Item) {
	s.d.Metrics.Counter("collector_ingest_items_total", it.Kind.String(), it.Source.String()).Inc()
	switch {
	case it.Kind == ingest.KindSIP && it.SIP == nil, it.Kind == ingest.KindRTCP && it.RTCP == nil,
		it.Kind == ingest.KindDialogClose && it.Close == nil, it.Kind == ingest.KindFingerprint && it.Fingerprint == nil:
		return // the constructors always set the payload; a bare item carries nothing to assemble
	}
	switch it.Kind {
	case ingest.KindSIP:
		s.sip(&it)
	case ingest.KindFlow:
		s.flow(&it)
	case ingest.KindRTCP:
		s.rtcp(&it)
	case ingest.KindDialogClose:
		s.dialogClose(&it)
	case ingest.KindFingerprint:
		s.fingerprint(&it)
	case ingest.KindNonInvite:
		if s.d.NonInvite != nil {
			s.d.NonInvite(it)
		}
	}
}

func (s *Shard) sip(it *ingest.Item) {
	m := it.SIP
	callID := string(it.CallID)
	c := s.calls[callID]
	corrected, corr := s.d.Corrector.Correct(it.Node, it.CaptureNS)
	if it.Source == ingest.SourceAgent && corr.Source == clockcorr.Measured {
		s.d.Corrector.LearnAddrs(it.Node, m.Src.Addr(), m.Dst.Addr())
	}
	now := s.d.Clock.Now()
	if c == nil && s.d.Late != nil && s.d.Late.Message(it, corrected, corr, now) {
		return
	}
	if c == nil {
		initial := m.IsRequest && m.Method == "INVITE" && len(m.ToTag) == 0
		inDialog := len(m.ToTag) > 0 || !m.IsRequest
		switch {
		case initial:
		case inDialog && isInviteDialog(m):
		default:
			// Non-INVITE outside an INVITE dialog: aggregates (FR-013).
			if s.d.NonInvite != nil {
				s.d.NonInvite(*it)
			}
			return
		}
		if !s.admit(it, initial, now) {
			return
		}
		c = newCall(callID)
		c.createdAt = now.UnixNano()
		c.Partial = !initial
		if c.Partial && m.IsRequest && m.Method != "BYE" && m.Method != "CANCEL" {
			// An in-dialog request: the dialog was established before.
			c.State = Confirmed
		}
		c.FirstNS = corrected
		c.FromURI, c.ToURI = string(m.FromURI), string(m.ToURI)
		c.Src, c.Dst = m.Src, m.Dst
		s.calls[callID] = c
		s.peak = max(s.peak, len(s.calls))
		s.active.Add(1)
		c.addNode(it.Node)
		s.addObservation(c, it, corrected, corr)
		c.noteSIP(m, now.UnixNano())
		s.evict.update(c)
		s.schedule(c)
		s.order(c)
		s.name(c)
		s.present(c)
		row := c.Row()
		s.part.Put(row)
		s.publish(&live.Event{Type: live.CallStarted, CallUUID: row.CallUUID, NodeIDs: row.NodeIDs, Row: row, CaptureNS: corrected})
		for _, h := range c.Hops {
			h.emitted = true
		}
		c.lastEmitNS = s.d.Clock.Now().UnixNano()
		s.d.Correlator.Summary(s.summary(c, PhaseStart, now))
		c.media = false
		return
	}
	c.addNode(it.Node)
	s.addObservation(c, it, corrected, corr)
	c.noteSIP(m, now.UnixNano())
	s.evict.update(c)
	s.markDirty(c)
}

// isInviteDialog tells whether a message without a call belongs to an
// INVITE dialog: in-dialog requests of the INVITE family and responses to
// them. A partial call is created for these (FR-005).
func isInviteDialog(m *ingest.SIP) bool {
	switch m.CSeqMethod {
	case "INVITE", "ACK", "BYE", "CANCEL", "PRACK", "UPDATE", "INFO", "REFER":
		return true
	}
	return false
}

// addObservation places an observation in its hop, deduplicating across
// nodes and enforcing the per-call caps.
func (s *Shard) addObservation(c *Call, it *ingest.Item, corrected int64, corr clockcorr.Record) {
	m := it.SIP
	key := keyOf(m)
	obs := Observation{
		Node: it.Node, Source: it.Source, CaptureNS: it.CaptureNS, CorrectedNS: corrected, Correction: corr,
		Src: m.Src, Dst: m.Dst, Transport: m.Transport, Raw: m.Raw, Arrival: it.Arrival,
	}
	where, h := place(c, key, it.Node, corrected, int64(s.cfg.DedupWindow))
	if where == sameHop {
		if len(h.Observations) >= MaxObservations {
			s.drop(ReasonObservationsCap)
			return
		}
		s.sampleClock(h, &obs)
		if c.RawBytes+int64(len(m.Raw)) > s.cfg.Limits.RawBytesPerCall {
			s.overflow(c, m, corrected)
			return
		}
		c.RawBytes += int64(len(m.Raw))
		h.Observations = append(h.Observations, obs)
		h.Uncorrected = h.Uncorrected && corr.Source == clockcorr.None
		c.touch(corrected)
		return
	}
	if len(c.Hops) >= s.cfg.Limits.HopsPerCall || c.RawBytes+int64(len(m.Raw)) > s.cfg.Limits.RawBytesPerCall {
		// Not kept, but the call still follows its dialogs: a BYE beyond
		// the cap ends it.
		s.overflow(c, m, corrected)
		if where == newHop && !c.advance(m, corrected, s.cfg.Limits.DialogsPerCall) {
			s.drop(ReasonDialogsCap)
		}
		if where == newHop {
			c.note(m, corrected)
		}
		return
	}
	h = &Hop{
		Key: key, IsRequest: m.IsRequest, FromTag: string(m.FromTag), ToTag: string(m.ToTag), Line: line(m),
		Retransmission: where == retransHop, Uncorrected: corr.Source == clockcorr.None,
		Observations: []Observation{obs},
	}
	c.Hops = append(c.Hops, h)
	c.byKey[key] = append(c.byKey[key], h)
	c.RawBytes += int64(len(m.Raw))
	c.touch(corrected)
	if where == newHop {
		if !c.advance(m, corrected, s.cfg.Limits.DialogsPerCall) {
			s.drop(ReasonDialogsCap)
		}
		c.note(m, corrected)
		h.sdp = s.sdp(c, m)
	}
}

// overflow counts a message beyond the per-call caps by method.
func (s *Shard) overflow(c *Call, m *ingest.SIP, corrected int64) {
	name := m.Method
	if !m.IsRequest {
		name = m.CSeqMethod
	}
	if _, ok := c.Overflow[name]; !ok && len(c.Overflow) >= maxOverflowNames {
		name = "other"
	}
	c.Overflow[name]++
	c.touch(corrected)
	s.drop(ReasonHopsCap)
}

func (c *Call) touch(ns int64) {
	if c.FirstNS == 0 || ns < c.FirstNS {
		c.FirstNS = ns
	}
	c.LastNS = max(c.LastNS, ns)
	c.newestNS = max(c.newestNS, ns)
}

// sampleClock feeds the offset estimate of a HEP node from a message also
// seen on an agent node with a measured offset (R-10).
func (s *Shard) sampleClock(h *Hop, obs *Observation) {
	for i := range h.Observations {
		o := &h.Observations[i]
		var hep, agent *Observation
		switch {
		case obs.Source == ingest.SourceHEP && o.Correction.Source == clockcorr.Measured:
			hep, agent = obs, o
		case o.Source == ingest.SourceHEP && obs.Correction.Source == clockcorr.Measured:
			hep, agent = o, obs
		default:
			continue
		}
		dir := s.d.Corrector.Direction(agent.Node, agent.Src.Addr(), agent.Dst.Addr())
		s.d.Corrector.Sample(hep.Node, agent.Node, dir, hep.CaptureNS-agent.CorrectedNS, s.d.Clock.Now())
		return
	}
}

// sdp registers the media endpoints a message's SDP announces. An SDP
// replaces what the same sender (its tag, from the same address) announced
// before, so a re-INVITE that moves the media updates the expected flows. It
// tells whether there is one.
func (s *Shard) sdp(c *Call, m *ingest.SIP) bool {
	if len(m.Body) == 0 || !bytes.Contains(bytes.ToLower(m.ContentType), []byte("application/sdp")) {
		return false
	}
	var sess sdp.Session
	if sdp.Parse(m.Body, &sess) != nil {
		return false
	}
	var eps []netip.AddrPort
	for _, md := range sess.Media() {
		if md.Port == 0 || !md.Addr.IsValid() {
			continue
		}
		ep := netip.AddrPortFrom(md.Addr.Unmap(), md.Port)
		if !slices.Contains(eps, ep) {
			eps = append(eps, ep)
			c.noteAddr(ep.Addr())
		}
		c.noteStream(ep, &md)
	}
	tag := m.FromTag
	if !m.IsRequest {
		tag = m.ToTag
	}
	who := string(tag) + "|" + m.Src.Addr().String()
	if c.announced == nil {
		c.announced = map[string][]netip.AddrPort{}
	}
	if slices.Equal(c.announced[who], eps) {
		return true
	}
	c.announced[who] = eps
	old := c.Media
	c.Media = c.Media[:0:0]
	for _, k := range slices.Sorted(maps.Keys(c.announced)) {
		for _, ep := range c.announced[k] {
			if !slices.Contains(c.Media, ep) {
				c.Media = append(c.Media, ep)
			}
		}
	}
	for _, ep := range old {
		if !slices.Contains(c.Media, ep) {
			s.unannounce(c, ep)
		}
	}
	for _, ep := range c.Media {
		if prev := s.media[ep]; prev != c {
			if prev != nil {
				prev.Media = slices.DeleteFunc(prev.Media, func(x netip.AddrPort) bool { return x == ep })
			}
			s.media[ep] = c
			s.d.Flows.Add(ep, s.id)
		}
	}
	c.media = true
	return true
}

func (s *Shard) unannounce(c *Call, ep netip.AddrPort) {
	if s.media[ep] == c {
		delete(s.media, ep)
		s.d.Flows.Remove(ep, s.id)
	}
}

// callOfFlow finds the call of a flow key by its announced endpoints.
func (s *Shard) callOfFlow(k ingest.FlowKey) *Call {
	for _, ep := range [...]netip.AddrPort{k.Dst, k.Src, below(k.Dst), below(k.Src)} {
		if c := s.media[ep]; c != nil {
			return c
		}
	}
	return nil
}

func below(ep netip.AddrPort) netip.AddrPort {
	if !ep.IsValid() || ep.Port() == 0 {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(ep.Addr(), ep.Port()-1)
}

func (s *Shard) callOf(it *ingest.Item) *Call {
	if len(it.CallID) > 0 {
		if c := s.calls[string(it.CallID)]; c != nil {
			return c
		}
	}
	return s.callOfFlow(it.Flow)
}

func (s *Shard) flow(it *ingest.Item) {
	c := s.callOf(it)
	if c == nil {
		s.drop(ingest.ReasonUnmatchedFlow)
		return
	}
	s.attachFlow(c, it.Node, it.Flow, it.FlowSnap)
}

func (s *Shard) attachFlow(c *Call, node string, k ingest.FlowKey, snap *agentv1.FlowSnapshot) {
	now, last := s.d.Clock.Now().UnixNano(), snap.GetStats().GetLastAtNs()
	c.mediaAt = now
	early := c.AnsweredNS == 0
	if last > 0 {
		// The newest media of the snapshot dates the counters event
		// (collector_live_event_delay_seconds); call times stay SIP times.
		corrected, _ := s.d.Corrector.Correct(node, last)
		c.newestNS = max(c.newestNS, corrected)
		early = corrected <= c.AnsweredNS // another node saw the answer first
	}
	for _, f := range c.Flows {
		if f.Node == node && f.Key == k {
			if snap != nil {
				f.Snapshot = snap
				s.measure(c, f, early, now)
			}
			c.countersNew = true
			s.markDirty(c)
			return
		}
	}
	if len(c.Flows) >= s.cfg.Limits.FlowsPerCall {
		s.drop(ReasonFlowsCap)
		c.FlowsCut = true
		return
	}
	f := &Flow{Node: node, Key: k, Snapshot: snap}
	c.Flows = append(c.Flows, f)
	c.addNode(node)
	c.noteAddr(k.Src.Addr())
	c.noteAddr(k.Dst.Addr())
	s.measure(c, f, early, now)
	c.media, c.countersNew = true, true
	s.markDirty(c)
}

// measure takes what a new snapshot of a flow tells about it over time:
// its series, the media before the answer, and that the node sees RTP
// between these two addresses.
func (s *Shard) measure(c *Call, f *Flow, early bool, now int64) {
	st := f.Snapshot.GetStats()
	if st.GetPackets() == 0 {
		return
	}
	if f.coveredAt == 0 { // its first packets
		f.Series = s.d.Series.newSeries(s.cfg.SeriesStep)
	}
	f.Series.add(st)
	if early && c.AnsweredNS != 0 {
		f.AtAnswer = st
	}
	if f.coveredAt == 0 || now-f.coveredAt >= coverageEvery {
		f.coveredAt = now
		s.d.Coverage.Seen(f.Node, f.Key.Src.Addr(), f.Key.Dst.Addr(), now)
	}
}

// answered keeps what each flow counted before the answer.
func (c *Call) answered() {
	for _, f := range c.Flows {
		if st := f.Snapshot.GetStats(); st.GetPackets() > 0 && f.AtAnswer == nil {
			f.AtAnswer = st
		}
	}
}

func (s *Shard) rtcp(it *ingest.Item) {
	c := s.callOf(it)
	if c == nil {
		s.drop(ingest.ReasonUnmatchedFlow)
		return
	}
	if len(c.RTCP) >= s.cfg.Limits.RTCPPerCall {
		s.drop(ReasonRTCPCap)
		return
	}
	corrected, _ := s.d.Corrector.Correct(it.Node, it.CaptureNS)
	c.RTCP = append(c.RTCP, RTCP{Node: it.Node, RTCP: it.RTCP, CaptureNS: it.CaptureNS})
	c.mediaAt = s.d.Clock.Now().UnixNano()
	c.touch(corrected)
	c.countersNew = true
	s.markDirty(c)
}

// dialogClose keeps an agent's close record as evidence and takes its
// final flow snapshots. It does not close the call: other nodes may still
// see it (R-08).
func (s *Shard) dialogClose(it *ingest.Item) {
	c := s.calls[string(it.CallID)]
	if c == nil {
		s.drop(ingest.ReasonUnmatchedFlow)
		return
	}
	if len(c.Closes) < MaxCloses {
		c.Closes = append(c.Closes, it.Close)
	} else {
		s.drop(ReasonClosesCap)
	}
	for _, f := range it.Close.GetFlows() {
		s.attachFlow(c, it.Node, ingest.FlowKeyOf(f.GetKey()), f)
	}
	s.markDirty(c)
}

func (s *Shard) fingerprint(it *ingest.Item) {
	c := s.callOfFlow(it.Flow)
	if c == nil {
		s.drop(ingest.ReasonUnmatchedFlow)
		return
	}
	f := it.Fingerprint
	// The payloads of a stream that had already started serve to compare
	// them now, and are not stored (007 R-05).
	if f.GetInProgress() && len(c.prints) >= MaxFingerprints || !f.GetInProgress() && len(c.Fingerprints) >= MaxFingerprints {
		s.drop(ReasonFingerprintsCap)
		return
	}
	if !f.GetInProgress() {
		c.Fingerprints = append(c.Fingerprints, f)
	}
	p := correlation.Print{Node: it.Node, Src: it.Flow.Src, Dst: it.Flow.Dst, Hashes: f.GetHashes(), InProgress: f.GetInProgress(), NotLookedAt: int(f.GetNotLookedAt())}
	if f.GetFirstNs() != 0 {
		corrected, corr := s.d.Corrector.Correct(it.Node, f.GetFirstNs())
		p.First, p.Uncorrected = corrected, corr.Source == clockcorr.None
	}
	c.prints = append(c.prints, p)
	c.media = true
	s.markDirty(c)
}

func (s *Shard) markDirty(c *Call) {
	c.dirty = true
	s.dirty[c] = struct{}{}
	s.dpeak = max(s.dpeak, len(s.dirty))
	s.schedule(c)
}

// schedule sets the call's timer to its current deadline.
func (s *Shard) schedule(c *Call) {
	at, _ := c.deadline(s.cfg.Timeouts)
	s.timers.schedule(c, at)
	s.beginLooks(c)
}

// expire closes the calls whose deadline passed (R-08).
func (s *Shard) expire(now time.Time) {
	nowNS := now.UnixNano()
	s.timers.due(nowNS, func(c *Call) {
		if s.calls[c.CallID] != c {
			return
		}
		at, why := c.deadline(s.cfg.Timeouts)
		if at > nowNS {
			s.timers.schedule(c, at)
			return
		}
		s.CloseCall(c, why, now)
	})
}

// CloseAll closes every active call with a reason (collector_shutdown).
func (s *Shard) CloseAll(reason string, now time.Time) {
	for _, c := range s.Calls() {
		s.CloseCall(c, reason, now)
	}
}

// order recomputes corrected times (a later measured value refines the
// interpolation; an estimate may have arrived) and the causal order of the
// call's hops (R-09).
func (s *Shard) order(c *Call) {
	hops := make([]order.Hop, len(c.Hops))
	for i, h := range c.Hops {
		unc := true
		for k := range h.Observations {
			o := &h.Observations[k]
			o.CorrectedNS, o.Correction = s.d.Corrector.Correct(o.Node, o.CaptureNS)
			unc = unc && o.Correction.Source == clockcorr.None
		}
		h.Uncorrected = unc
		first := h.First()
		oh := order.Hop{
			IsRequest: h.IsRequest, Method: h.Key.Method, Status: h.Key.Status, CSeq: h.Key.CSeq, CSeqMethod: h.Key.CSeqMethod,
			Branch: h.Key.Branch, FromTag: h.FromTag, ToTag: h.ToTag, Retrans: h.Retransmission,
			CorrectedNS: first.CorrectedNS, Node: first.Node, Arrival: first.Arrival,
			Obs: make([]order.Obs, len(h.Observations)),
		}
		for k, o := range h.Observations {
			oh.Obs[k] = order.Obs{Node: o.Node, CaptureNS: o.CaptureNS, Arrival: o.Arrival}
		}
		hops[i] = oh
	}
	r := order.Sort(hops)
	if r.Conflicts > 0 && !c.OrderConflict {
		c.OrderConflict = true
		s.d.Metrics.Counter("collector_drops_total", ReasonOrderConflicts).Add(uint64(r.Conflicts))
	}
	sorted := make([]*Hop, len(r.Order))
	for seq, i := range r.Order {
		c.Hops[i].Seq = uint32(seq + 1)
		sorted[seq] = c.Hops[i]
	}
	c.Hops = sorted
}

// Tick emits coalesced events: at most one per dirty call per EmitEvery.
func (s *Shard) Tick(now time.Time) {
	s.expire(now)
	s.look(now)
	nowNS := now.UnixNano()
	for c := range s.dirty {
		if nowNS-c.lastEmitNS < int64(EmitEvery) {
			continue
		}
		delete(s.dirty, c)
		s.emit(c, now)
	}
	s.compact()
}

// compact rebuilds the call and dirty maps once they hold less than a
// quarter of their peak: a map keeps its peak size, and memory returns
// after a burst.
func (s *Shard) compact() {
	if s.peak >= compactMin && len(s.calls) < s.peak/4 {
		s.calls, s.peak = rebuild(s.calls), len(s.calls)
	}
	if s.dpeak >= compactMin && len(s.dirty) < s.dpeak/4 {
		s.dirty, s.dpeak = rebuild(s.dirty), len(s.dirty)
	}
}

// compactMin is the peak below which a map is never rebuilt.
const compactMin = 1024

func rebuild[K comparable, V any](m map[K]V) map[K]V {
	out := make(map[K]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Flush emits every pending change now (tests and close).
func (s *Shard) Flush(now time.Time) {
	for c := range s.dirty {
		delete(s.dirty, c)
		s.emit(c, now)
	}
}

// emit publishes what changed since the last time as one event: a call has
// at most one update per second.
func (s *Shard) emit(c *Call, now time.Time) {
	c.dirty = false
	c.lastEmitNS = now.UnixNano()
	s.order(c)
	s.name(c)
	s.present(c)
	row := c.Row()
	prev := s.part.Put(row)
	e := &live.Event{Type: live.HopAdded, CallUUID: row.CallUUID, NodeIDs: row.NodeIDs, Row: row, Prev: prev, At: now, CaptureNS: c.newestNS}
	for _, h := range c.Hops {
		if !h.emitted {
			h.emitted = true
			o := h.First()
			e.Hops = append(e.Hops, live.HopSummary{
				Seq: h.Seq, Node: o.Node, CorrectedAt: time.Unix(0, o.CorrectedNS).UTC(), Line: h.Line, Method: h.Key.Method, Status: h.Key.Status,
			})
		}
	}
	if c.countersNew {
		c.countersNew = false
		e.Counters = counters(c)
		if len(e.Hops) == 0 {
			e.Type = live.CountersUpdated
		}
	}
	// Another node can have seen a known message: only the row changes.
	if len(e.Hops) > 0 || e.Counters != nil || prev == nil || !row.Same(prev) {
		s.publish(e)
	}
	if c.media {
		c.media = false
		s.d.Correlator.Summary(s.summary(c, PhaseChange, now))
	}
}

func counters(c *Call) *live.Counters {
	var packets, lost uint64
	for _, f := range c.Flows {
		if st := f.Snapshot.GetStats(); st != nil {
			packets += st.GetPackets()
			lost += st.GetLost()
		}
	}
	return &live.Counters{Flows: len(c.Flows), Packets: packets, Lost: lost, RTCPReports: len(c.RTCP)}
}

func (s *Shard) publish(e *live.Event) {
	if s.d.Hub != nil {
		e.Trunk = e.Row.TrunkIn
		s.d.Hub.Publish(e)
	}
}

// CloseCall closes an active call with a reason: final order, hand-off to
// Closed, then the end of the call in the live index, its call_closed event
// and its close summary for correlation. The live index gives the call up
// only after Closed has it, so that a reader always finds it (004 R-10).
func (s *Shard) CloseCall(c *Call, reason string, now time.Time) {
	s.release(c, reason, now)
	s.observed(c, now)
	s.d.Metrics.Counter("collector_calls_closed_total", reason).Inc()
	if s.d.Late != nil {
		s.d.Late.Closed(c, now)
	}
	if s.d.Closed != nil {
		s.d.Closed(c)
	}
	s.announceEnd(c, reason, now)
}
