// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/correlation"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/synth"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/stage"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// The benchmarks of leg correlation (spec 007). correlation-calls feeds the
// same calls to two standalone collectors, one of them without correlation,
// and takes the time to write a batch at the sustained rate and the time until a
// link is told (SC-004). correlation-open opens
// whole calls in a browser of this computer (SC-007). correlation-similarity
// compares the legs of a server that every call goes through (FR-021). They
// run on every platform.
func init() {
	RegisterSystem(SystemBench{Name: "correlation-calls", Named: true, Budgets: []string{"correlation.store_added", "correlation.link_delay"}, Run: correlationCalls})
	RegisterSystem(SystemBench{Name: "correlation-open", Named: true, Budgets: []string{"correlation.open_p95"}, Run: correlationOpen})
	RegisterSystem(SystemBench{Name: "correlation-similarity", Named: true, Budgets: []string{"correlation.similarity_cpu"}, Run: correlationSimilarity})
}

const (
	steadyTime = 60 * time.Second // of the rate of the profile, for both collectors at once
	linkRounds = 6                // of each collector
	linkCalls  = 4000             // of a round: every two have an identifier in common
	linkPairs  = 200              // whose delay is taken

	openLegs     = 4
	openMessages = 200
	openVisits   = 40

	similarPairs = 20_000
)

// linkCollector is a collector with calls to give it.
type linkCollector struct {
	rt   *collector.Runtime
	sent int
}

// call gives a call that is refused, or only its start.
func (c *linkCollector) call(ctx context.Context, id, cid string, end bool) error {
	a, b := netip.MustParseAddrPort("192.0.2.10:5060"), netip.MustParseAddrPort("198.51.100.20:5060")
	send := func(first, cseq, tag, more string, back bool) error {
		src, dst := a, b
		if back {
			src, dst = b, a
		}
		raw := first + "\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-" + id + "\r\nFrom: <sip:5550001@example.com>;tag=f\r\nTo: <sip:5550002@example.org>" + tag +
			"\r\nCall-ID: " + id + "@example.com\r\nCSeq: " + cseq + "\r\n" + more + "Content-Length: 0\r\n\r\n"
		it, err := ingest.NewSIP(ingest.SourceAgent, "bench", time.Now().UnixNano(), src, dst, agentv1.Transport_TRANSPORT_UDP, []byte(raw))
		if err != nil {
			return err
		}
		return c.rt.Router.Route(ctx, it)
	}
	err := send("INVITE sip:5550002@example.org SIP/2.0", "1 INVITE", "", "X-CID: "+cid+"\r\n", false)
	if end && err == nil {
		err = cmp.Or(send("SIP/2.0 486 Busy Here", "1 INVITE", ";tag=t", "", true), send("ACK sip:5550002@example.org SIP/2.0", "1 ACK", ";tag=t", "", false))
	}
	return err
}

// stored waits until every call and every link is written.
func (c *linkCollector) stored(ctx context.Context) error {
	for until := time.Now().Add(2 * time.Minute); c.rt.Index.Part(0).Len() > 0 || c.rt.Queue.Len() > 0; time.Sleep(2 * time.Millisecond) {
		if ctx.Err() != nil || time.Now().After(until) {
			return cmp.Or(ctx.Err(), fmt.Errorf("after 2 minutes %d calls are not closed and %d records are not stored", c.rt.Index.Part(0).Len(), c.rt.Queue.Len()))
		}
	}
	return nil
}

// round gives calls as fast as they are taken, and returns the milliseconds
// of each until all are stored.
func (c *linkCollector) round(ctx context.Context) (float64, error) {
	start := time.Now()
	for range linkCalls {
		c.sent++
		if err := c.call(ctx, "call-"+strconv.Itoa(c.sent), "pair-"+strconv.Itoa(c.sent/2), true); err != nil {
			return 0, err
		}
	}
	if err := c.stored(ctx); err != nil {
		return 0, err
	}
	return time.Since(start).Seconds() * 1000 / linkCalls, nil
}

// steady gives both collectors the same calls at the rate of the sustained
// load, and returns the milliseconds that the storage takes to write a batch
// in each: a batch waits up to a second to be full, so that is all that
// correlation can add to the time until a call is stored.
func steady(ctx context.Context, cps float64, with, without *linkCollector) (a, b float64, err error) {
	every := time.NewTicker(time.Duration(float64(time.Second) / cps))
	defer every.Stop()
	for i := range int(steadyTime.Seconds() * cps) {
		select {
		case <-ctx.Done():
			return 0, 0, ctx.Err()
		case <-every.C:
		}
		for _, c := range []*linkCollector{with, without} {
			if err := c.call(ctx, "steady-"+strconv.Itoa(i), "steady-pair-"+strconv.Itoa(i/2), true); err != nil {
				return 0, 0, err
			}
		}
	}
	if err := errors.Join(with.stored(ctx), without.stored(ctx)); err != nil {
		return 0, 0, err
	}
	mean := func(c *linkCollector) float64 {
		return 1000 * c.rt.Metrics.Histogram("collector_write_seconds", "ok").Mean()
	}
	return mean(with), mean(without), nil
}

func correlationCalls(ctx context.Context, env *SystemEnv) (_ []Measurement, err error) {
	cps := float64(env.Profile.Rates.CollectorNewCPS)
	if cps <= 0 {
		return nil, errors.New("the profile has no rate of new calls")
	}
	dir, err := os.MkdirTemp("", "aztarn-bench-links")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	var with, without linkCollector
	for c, more := range map[*linkCollector]string{&with: "", &without: "correlation: {enabled: false}\n"} {
		rt, stop, err := runCollector(true, fmt.Sprintf("  sqlite: {dir: '%s'}\nhep: {listen: {udp: ''}}\nassembly: {shards: 1}\ntimeouts: {close_grace: 1s}\n%s", filepath.ToSlash(filepath.Join(dir, strconv.Itoa(len(more)))), more), 30)
		if err != nil {
			return nil, err
		}
		defer func() { err = errors.Join(err, stop()) }()
		c.rt = rt
	}
	a, b, err := steady(ctx, cps, &with, &without)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "bench: correlation-calls: at %.0f calls per second a batch is written in %.1f ms with correlation, %.1f without\n", cps, a, b)
	// Informational: both at full speed, with what writing the links costs.
	took := map[*linkCollector][]float64{}
	for i := range linkRounds + 1 {
		order := []*linkCollector{&with, &without}
		if i%2 == 1 {
			slices.Reverse(order)
		}
		for _, c := range order {
			ms, err := c.round(ctx)
			if err != nil {
				return nil, err
			}
			if i > 0 { // the first one fills the caches
				took[c] = append(took[c], ms)
			}
		}
	}
	links := with.rt.Metrics.Counter("collector_links_total", string(correlation.ByHeader)).Value()
	lost := with.rt.Metrics.Counter("collector_correlation_dropped_total", "queue").Value()
	if links == 0 {
		return nil, errors.New("no call was linked")
	}
	fmt.Fprintf(os.Stderr, "bench: correlation-calls: %d rounds of %d calls: %.3f ms per call with correlation, %.3f without; %d links, %d summaries lost\n",
		linkRounds, linkCalls, percentile(took[&with], 50), percentile(took[&without], 50), links, lost)

	delays, err := linkDelays(ctx, &with)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "bench: correlation-calls: %d links told %.1f ms after the second leg on average, p95 %.1f ms, the slowest %.1f ms\n", len(delays), mean(delays), percentile(delays, 95), slices.Max(delays))
	return []Measurement{{BudgetID: "correlation.store_added", Values: []float64{max(0, a-b)}}, {BudgetID: "correlation.link_delay", Values: delays}}, nil
}

func mean(list []float64) (m float64) {
	for _, x := range list {
		m += x / float64(len(list))
	}
	return m
}

// linkDelays takes the time from the second leg until whoever follows the live
// calls is told.
func linkDelays(ctx context.Context, c *linkCollector) (out []float64, err error) {
	sub, err := c.rt.Hub.Subscribe(nil, access.Everything())
	if err != nil {
		return nil, err
	}
	defer sub.Close()
	for i := range linkPairs {
		pair := "delay-" + strconv.Itoa(i)
		if err := c.call(ctx, pair+"-a", pair, false); err != nil {
			return nil, err
		}
		start := time.Now()
		if err := c.call(ctx, pair+"-b", pair, false); err != nil {
			return nil, err
		}
		late := time.NewTimer(30 * time.Second)
		for told := false; !told; {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-late.C:
				return nil, fmt.Errorf("pair %d is not linked after 30 seconds", i)
			case e := <-sub.C:
				told = e.Type == live.CallLinked
			}
		}
		late.Stop()
		out = append(out, time.Since(start).Seconds()*1000)
		// The same link is told of its other leg too.
		for more := true; more; {
			select {
			case <-sub.C:
			case <-time.After(5 * time.Millisecond):
				more = false
			}
		}
	}
	return out, nil
}

func correlationOpen(ctx context.Context, _ *SystemEnv) ([]Measurement, error) {
	var took []float64
	defer browser.Stop()
	err := stage.Run(ctx, os.Stderr, func(t testing.TB) {
		r := webrig.Start(t, "")
		_, secret := r.Token("operator", nil)
		at := r.Clock.Now()
		legs := make([]webrig.Leg, openLegs)
		for i := range legs {
			legs[i] = webrig.Leg{
				CallID: fmt.Sprintf("whole-%d@example.com", i), Node: "edge-a", Src: webrig.PBX, Dst: fmt.Sprintf("192.0.2.%d:5060", 60+i), From: "5550101", To: strconv.Itoa(5550200 + i),
				After: time.Duration(i) * 100 * time.Millisecond, More: []string{"X-CID: whole"}, Status: "200 OK", Last: true,
			}
		}
		uuids := r.PlayLegs(at, legs)
		var list []webrig.Message
		for n := range openMessages/openLegs - 6 { // the others are those of its start and its end
			for i := range legs {
				list = append(list, webrig.Message{
					Node: legs[i].Node, At: at.Add(4*time.Second + time.Duration(n*openLegs+i)*50*time.Millisecond), Src: legs[i].Src, Dst: legs[i].Dst,
					First: "INFO sip:5550200@example.net SIP/2.0", CallID: legs[i].CallID, CSeq: strconv.Itoa(n+10) + " INFO",
				})
			}
		}
		r.Play(list...)
		r.EndLegs(at, legs)

		p := browser.Open(t, browser.Options{})
		p.Go(r.URL + "/sign-in")
		p.Type("#token", secret)
		p.Follow("button.primary")
		for i := range openVisits + 1 {
			r.Clock.Forward(time.Minute) // below the limits of requests
			p.Go(r.URL + "/calls/" + uuids[i%openLegs] + "/whole")
			p.Until(`performance.getEntriesByName("ladder").length > 0`)
			if i == 0 { // it is not of the time: nothing was loaded
				n := browser.Eval[int](p, `fetch("/api/v1/calls/`+uuids[0]+`/group/flow").then((x) => x.json()).then((f) => f.messages.length)`)
				if n != openMessages {
					t.Fatalf("a whole call of %d messages", n)
				}
				continue
			}
			took = append(took, browser.Eval[float64](p, `performance.getEntriesByName("ladder")[0].startTime`))
		}
	})
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "bench: correlation-open: a whole call of %d legs and %d messages opened %d times: p50 %.0f ms, p95 %.0f ms, the slowest %.0f ms\n", openLegs, openMessages, len(took), percentile(took, 50), percentile(took, 95), slices.Max(took))
	return []Measurement{{BudgetID: "correlation.open_p95", Values: took}}, nil
}

// correlationSimilarity gives the legs of a server that keeps no identifier,
// at the rate of the sustained load and at twice that, and takes the time that
// comparing them needs.
func correlationSimilarity(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	cps := float64(env.Profile.Rates.CollectorNewCPS)
	if cps <= 0 {
		return nil, errors.New("the profile has no rate of new calls")
	}
	share, err := similarityShare(ctx, cps)
	if err != nil {
		return nil, err
	}
	// Informational: the budget is of the sustained load.
	if _, err := similarityShare(ctx, 2*cps); err != nil {
		return nil, err
	}
	return []Measurement{{BudgetID: "correlation.similarity_cpu", Values: []float64{share}}}, nil
}

func similarityShare(ctx context.Context, cps float64) (percent float64, err error) {
	start := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	// 1.36 legs enter the server with each arrival, on average.
	set := synth.NewLegSet(1, similarPairs, start, time.Duration(1.36/cps*float64(time.Second)))
	ns := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.UnixNano()
	}
	id := func(i int) (out correlation.ID) {
		binary.BigEndian.PutUint32(out[12:], uint32(i+1))
		return out
	}
	var news []correlation.Leg
	for i := range set.Legs {
		s := &set.Legs[i]
		l := correlation.Leg{ID: id(i), CallID: strconv.Itoa(i), Caller: s.Caller, Callee: s.Callee, Src: s.Src, Dst: s.Dst, Start: ns(s.Start), Ringing: ns(s.Ringing), Answer: ns(s.Answer)}
		if s.MediaSrc.IsValid() {
			l.Flows = []correlation.Flow{{Src: s.MediaSrc, Dst: s.MediaDst}}
		}
		if l.Answer != 0 {
			news = append(news, l)
		}
		l.End, l.Closed = ns(s.End), true
		news = append(news, l)
	}
	at := func(l *correlation.Leg) int64 { return cmp.Or(l.End, l.Answer) }
	slices.SortStableFunc(news, func(a, b correlation.Leg) int { return cmp.Compare(at(&a), at(&b)) })
	real := map[[2]correlation.ID]bool{}
	for _, p := range set.Pairs {
		real[[2]correlation.ID{id(p[0]), id(p[1])}] = true
	}

	settings := correlation.Defaults()
	settings.Off = nil
	var limited int
	e := correlation.NewEngine(correlation.Options{
		Settings: settings, Window: 5 * time.Minute, MaxBytes: 64 << 20, Took: func(time.Duration) {},
		Count: func(name string, labels ...string) {
			if slices.Contains(labels, string(correlation.Limit)) {
				limited++
			}
		},
	})
	joined := map[[2]correlation.ID]bool{}
	var spent time.Duration
	var most int64
	tick := at(&news[0])
	for i := range news {
		now := time.Unix(0, at(&news[i]))
		began := time.Now()
		for ; tick < at(&news[i]); tick += int64(time.Second) {
			e.Tick(time.Unix(0, tick))
		}
		e.Handle(&news[i], now)
		changes := e.Take()
		spent += time.Since(began)
		for _, c := range changes {
			if c.Kind == correlation.Found || c.Kind == correlation.Gone {
				joined[[2]correlation.ID{c.Link.A.ID, c.Link.B.ID}] = c.Link.State.Joins()
			}
		}
		if i%1000 == 0 {
			most = max(most, e.Stats().Bytes)
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
		}
	}
	var found, wrong int
	for k, yes := range joined {
		switch {
		case !yes:
		case real[k] || real[[2]correlation.ID{k[1], k[0]}]:
			found++
		default:
			wrong++
		}
	}
	arrivals := set.Legs[len(set.Legs)-1].Start.Sub(set.Legs[0].Start)
	percent = 100 * spent.Seconds() / arrivals.Seconds()
	fmt.Fprintf(os.Stderr, "bench: correlation-similarity: %.0f calls per second through one server: %.2f %% of a core, %.1f MiB; %.1f %% of the pairs found, %d false links, %d legs with too many candidates\n",
		float64(len(set.Legs)-len(set.Pairs))/arrivals.Seconds(), percent, float64(most)/(1<<20), 100*float64(found)/float64(len(set.Pairs)), wrong, limited)
	return percent, nil
}
