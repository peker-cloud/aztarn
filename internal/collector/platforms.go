// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/correlation/platform"
)

// platforms are the connections to the PBXs of the configuration.
type platforms struct {
	c *correlator

	mu     sync.Mutex
	ctx    context.Context // nil until Run
	list   []*connection   // as in the configuration
	closed bool
	wg     sync.WaitGroup
}

type connection struct {
	config.Platform
	source *platform.Source
	stop   context.CancelFunc
	off    time.Time // since when it is off; zero: it is not
}

// run keeps the connections until ctx ends.
func (p *platforms) run(ctx context.Context) {
	p.mu.Lock()
	p.ctx = ctx
	p.mu.Unlock()
	p.set()
	<-ctx.Done()
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.wg.Wait()
}

// set opens the connections of the configuration in effect and closes the
// others. One that did not change goes on.
func (p *platforms) set() {
	p.mu.Lock()
	cfg := p.c.rt.Config().Correlation
	on := cfg.Enabled && !p.c.rt.Definitions.Current().Correlation().Off[correlation.ByPlatform]
	if p.ctx == nil || p.closed {
		p.mu.Unlock()
		return
	}
	was := map[config.Platform]*connection{}
	for _, x := range p.list {
		was[x.Platform] = x
	}
	p.list = nil
	names := map[string]bool{}
	for _, f := range cfg.Platforms {
		names[f.Name] = true
		x := was[f]
		if delete(was, f); x == nil {
			x = &connection{Platform: f, off: p.c.rt.Clock.Now()}
		}
		switch {
		case on && x.source == nil:
			p.open(x)
		case !on && x.source != nil:
			x.stop()
			x.source, x.off = nil, p.c.rt.Clock.Now()
		}
		p.list = append(p.list, x)
	}
	for _, x := range was {
		if x.source != nil {
			x.stop()
		}
		if !names[x.Name] {
			p.c.rt.Metrics.Gauge("collector_platform_up", x.Name).Set(0)
		}
	}
	p.mu.Unlock()
	p.changed()
}

// open starts a connection.
func (p *platforms) open(x *connection) {
	rt := p.c.rt
	var ctx context.Context
	ctx, x.stop = context.WithCancel(p.ctx)
	o := platform.Options{
		Name: x.Name, Address: x.Address, User: x.User, Clock: rt.Clock, Changed: p.changed,
		Secret: func() (string, error) { return x.Secret(config.HostEnv()) },
		Give:   func(g *correlation.Given) { p.c.engine.Give(g, rt.Clock.Now()) },
		Failed: func(reason string) { rt.Metrics.Counter("collector_platform_errors_total", x.Name, reason).Inc() },
		Notice: func(n platform.Notice) { p.notice(x.Name, n) },
	}
	if !x.Insecure {
		o.TLS = func() (*tls.Config, error) { return tlsOf(x.CAFile) }
	}
	if slices.Contains(config.UnencryptedPlatforms(rt.Config()), x.Name) {
		rt.Log.Warn("the secret and the events of a platform cross the network without encryption", "platform", x.Name)
	}
	x.source, x.off = platform.New(o), time.Time{}
	p.wg.Go(func() { x.source.Run(ctx) })
}

func tlsOf(caFile string) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile == "" {
		return cfg, nil
	}
	b, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	cfg.RootCAs = x509.NewCertPool()
	if !cfg.RootCAs.AppendCertsFromPEM(b) {
		return nil, fmt.Errorf("%s has no certificate", caFile)
	}
	return cfg, nil
}

func (p *platforms) notice(name string, n platform.Notice) {
	e := observe.Event{Type: observe.EventPlatformSilent, Subject: name, Value: 1, Unit: "items", Reason: n.Reason, Detail: n.Detail}
	switch n.Kind {
	case platform.NoticeRefused:
		e.Type = observe.EventPlatformRefused
	case platform.NoticeWithoutCalls:
		e.Type = observe.EventPlatformNoCallID
	}
	p.c.rt.Events.Add(e)
}

// changed tells the engine whether a platform is not connected, so that no
// call says that its channels were compared.
func (p *platforms) changed() {
	p.mu.Lock()
	defer p.mu.Unlock()
	n, down := 0, false
	for _, x := range p.list {
		if x.source == nil {
			continue
		}
		n++
		up := x.source.Status().State == platform.Connected
		down = down || !up
		p.c.rt.Metrics.Gauge("collector_platform_up", x.Name).Set(boolGauge(up))
	}
	p.c.engine.SetPlatforms(n, down)
}

func boolGauge(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// status is what is shown of each platform, and of who sends pairs.
func (p *platforms) status() []statusview.PlatformStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []statusview.PlatformStatus{}
	for _, x := range p.list {
		n := p.c.engine.PlatformCount(x.Name)
		s := statusview.PlatformStatus{Name: x.Name, Kind: "asterisk", State: platform.Off, Since: x.off.UTC(), Linked: n.Linked, Unmatched: n.Unmatched}
		if x.source != nil {
			now := x.source.Status()
			s.State, s.Since, s.Error = now.State, now.Since.UTC(), now.Error
			if !now.LastAt.IsZero() {
				s.LastDataAt = new(now.LastAt.UTC())
			}
		}
		out = append(out, s)
	}
	for _, x := range p.c.engine.Senders() {
		out = append(out, statusview.PlatformStatus{Name: x.Name, Kind: "pairs", State: "sends", Since: x.First.UTC(), LastDataAt: new(x.Last.UTC()), Linked: x.Linked, Unmatched: x.Unmatched})
	}
	return out
}

func (p *platforms) gauges(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range p.list {
		if x.source == nil {
			continue
		}
		if last := x.source.Status().LastAt; !last.IsZero() {
			p.c.rt.Metrics.Gauge("collector_platform_last_event_seconds", x.Name).Set(now.Sub(last).Seconds())
		}
	}
}
