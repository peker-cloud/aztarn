// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/alerts/notify/alertmanager"
	"github.com/peker-cloud/aztarn/internal/alerts/notify/webhook"
	"github.com/peker-cloud/aztarn/internal/alerts/notify/zabbix"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/audit"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/hepsrv"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation/platform"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// pastWithin bounds one read of previous weeks. One goes at a time.
const pastWithin = 30 * time.Second

// alerting are the rules, their alerts and where they are sent (spec 009).
type alerting struct {
	rt      *Runtime
	engine  *alerts.Engine
	history *alerts.History
	hub     *notify.Hub

	mu      sync.Mutex
	cleaned time.Time                  // the history
	shown   map[string]map[string]bool // states of the gauges, to put them back to 0
}

// newAlerting reads the alerts of the last run. Nothing begins until run.
func (rt *Runtime) newAlerting() (*alerting, error) {
	dir := filepath.Join(rt.Config().State.Dir, alerts.Directory)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, rt.Config().State.Dir)
	}
	a := &alerting{rt: rt, shown: map[string]map[string]bool{}}
	a.hub = notify.New(notify.Options{
		Clock: rt.Clock, Event: rt.Events.Add,
		Delivered: func(to, result string) { rt.Metrics.Counter("collector_alert_deliveries_total", to, result).Inc() },
		Dropped:   func(to string) { rt.Metrics.Counter("collector_alert_dropped_total", to).Inc() },
	})
	a.history = alerts.NewHistory(alerts.HistoryOptions{
		Dir: dir, Clock: rt.Clock, Retention: func() time.Duration { return rt.Config().Storage.Retention.Alerts.D() }, MaxBytes: func() int64 { return int64(rt.Config().Alerts.HistoryMaxBytes) }, Event: rt.Events.Add,
	})
	rt.Definitions.Reserve(a.reserved)
	a.engine = alerts.New(alerts.Options{
		Dir: dir, Clock: rt.Clock, Elapsed: rt.elapsed(), Write: state.WriteAtomic, Calls: rt.Quality, Values: storage.QueryValues, Definitions: rt.Definitions.Current,
		Past: a, Facts: a.facts, Notify: a.hub, Forms: rt.Names.Forms, Allowed: a.allowed, Zone: time.Local, Event: rt.Events.Add, Log: rt.Log, Settings: alertSettings(rt.Config()), After: a.after, Keep: a.history.Keep,
	})
	a.hub.Attach(a.engine)
	rt.Definitions.Watch(func(*definitions.Set) { a.engine.Changed() })
	return a, nil
}

// elapsed returns a time that no change of the clock moves. A simulated clock
// is never changed.
func (rt *Runtime) elapsed() func() time.Duration {
	begin := rt.Clock.Now() // of the real clock, it has the monotonic one
	return func() time.Duration { return rt.Clock.Now().Sub(begin) }
}

func alertSettings(cfg *config.Config) alerts.Settings {
	return alerts.Settings{Interval: cfg.Alerts.Interval.D(), MaxBytes: int64(cfg.Alerts.MaxBytes), MaxPerRule: cfg.Alerts.MaxPerRule}
}

// run evaluates until ctx ends. What was not sent then is in the state.
func (a *alerting) run(ctx context.Context) {
	a.set()
	a.engine.Run(ctx)
	a.hub.Close()
	if err := a.engine.Save(); err != nil {
		a.rt.Log.Error("the state of the alerts was not written", "error", err)
	}
}

// set takes the configuration in use.
func (a *alerting) set() {
	cfg := a.rt.Config()
	a.engine.Configure(alertSettings(cfg))
	texts, public := notify.NewTexts(cfg.Alerts.Language), cfg.PublicAddress()
	var list []notify.Spec
	for i := range cfg.Alerts.Destinations {
		d := cfg.Alerts.Destinations[i]
		spec, err := a.spec(d, texts, public)
		if err != nil { // it was checked with the configuration, and changed since
			a.rt.Log.Error("a destination of alerts cannot be used", "destination", d.Name, "error", err)
			continue
		}
		if d.Unencrypted() {
			a.rt.Log.Warn("alerts cross the network without encryption", "destination", d.Name)
		}
		for _, t := range d.Tenants {
			if a.rt.Definitions.Current().Tenant(t) == nil {
				a.rt.Log.Warn("a destination of alerts is reserved for a tenant that does not exist", "destination", d.Name, "tenant", t)
			}
		}
		list = append(list, spec)
	}
	a.hub.Configure(list)
	a.engine.Changed()
}

// spec makes a destination. Its key changes with anything that it uses.
func (a *alerting) spec(d config.AlertDestination, texts *notify.Texts, public string) (notify.Spec, error) {
	secrets, err := d.Secrets(config.HostEnv())
	if err != nil {
		return notify.Spec{}, err
	}
	var roots *x509.CertPool
	var pem []byte
	if d.CAFile != "" {
		if pem, err = os.ReadFile(d.CAFile); err != nil {
			return notify.Spec{}, err
		}
		if roots = x509.NewCertPool(); !roots.AppendCertsFromPEM(pem) {
			return notify.Spec{}, fmt.Errorf("%s has no certificate", d.CAFile)
		}
	}
	b, err := json.Marshal([]any{d, secrets, pem, texts.Lang(), public})
	if err != nil {
		return notify.Spec{}, err
	}
	sum := sha256.Sum256(b)
	out := notify.Spec{Name: d.Name, Key: hex.EncodeToString(sum[:]), Running: d.RunningSignal}
	known := func() []alerts.Alert { return a.engine.Known(d.Name) }
	switch d.Kind {
	case config.KindWebhook:
		keys := []string{secrets.Secret}
		if secrets.Previous != "" {
			keys = append(keys, secrets.Previous)
		}
		out.New = func() notify.Sender {
			return webhook.New(webhook.Options{URL: d.URL, Secrets: keys, Roots: roots, Texts: texts, Public: public, Now: a.rt.Clock.Now})
		}
	case config.KindAlertmanager:
		out.New = func() notify.Sender {
			return alertmanager.New(alertmanager.Options{
				URLs: d.URLs, Labels: d.Labels, User: d.User, Password: secrets.Password, Token: secrets.Token, Roots: roots, Texts: texts, Public: public, Now: a.rt.Clock.Now, Known: known,
			})
		}
	case config.KindZabbix:
		conf, files, err := zabbixTLS(&d)
		if err != nil {
			return notify.Spec{}, err
		}
		sum = sha256.Sum256(append(b, files...))
		out.Key = hex.EncodeToString(sum[:])
		out.New = func() notify.Sender {
			values := &trunkValues{rt: a.rt, tenants: d.Tenants}
			return zabbix.New(zabbix.Options{Address: d.Address, Host: d.Host, TLS: conf, Texts: texts, Now: a.rt.Clock.Now, Known: known, Values: values.get})
		}
	default:
		return notify.Spec{}, fmt.Errorf("kind %s is not known", d.Kind)
	}
	return out, nil
}

// zabbixTLS reads the certificates of a destination, and returns what the files
// have, to notice when they change.
func zabbixTLS(d *config.AlertDestination) (*tls.Config, []byte, error) {
	if d.TLS == nil {
		return nil, nil, nil
	}
	host, _, _ := net.SplitHostPort(d.Address)
	conf := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: cmp.Or(d.TLS.ServerName, host)}
	var all []byte
	read := func(path string) ([]byte, error) {
		b, err := os.ReadFile(path)
		all = append(all, b...)
		return b, err
	}
	if d.TLS.CAFile != "" {
		pem, err := read(d.TLS.CAFile)
		if err != nil {
			return nil, nil, err
		}
		if conf.RootCAs = x509.NewCertPool(); !conf.RootCAs.AppendCertsFromPEM(pem) {
			return nil, nil, fmt.Errorf("%s has no certificate", d.TLS.CAFile)
		}
	}
	if d.TLS.CertFile != "" {
		cert, err := read(d.TLS.CertFile)
		if err != nil {
			return nil, nil, err
		}
		key, err := read(d.TLS.KeyFile)
		if err != nil {
			return nil, nil, err
		}
		pair, err := tls.X509KeyPair(cert, key)
		if err != nil {
			return nil, nil, err
		}
		conf.Certificates = []tls.Certificate{pair}
	}
	return conf, all, nil
}

// reserved are the destinations that only some tenants can use.
func (a *alerting) reserved() map[string][]string {
	out := map[string][]string{}
	for _, d := range a.rt.Config().Alerts.Destinations {
		if len(d.Tenants) > 0 {
			out[d.Name] = d.Tenants
		}
	}
	return out
}

// allowed tells whether a destination can have an alert: any, unless it is
// reserved for some tenants (R-17). It is checked before each delivery,
// because the configuration and the tenants can change after the rule.
func (a *alerting) allowed(to string, x *alerts.Alert) bool {
	list := a.rt.Config().Alerts.Destinations
	i := slices.IndexFunc(list, func(d config.AlertDestination) bool { return d.Name == to })
	if i < 0 || len(list[i].Tenants) == 0 {
		return true
	}
	set := a.rt.Definitions.Current()
	if r := set.Document().AlertRule(x.Rule); r != nil {
		return set.Within(r, list[i].Tenants)
	}
	// The rule was deleted, and this is its end.
	return x.Object.Tenant != "" && slices.Contains(list[i].Tenants, x.Object.Tenant) || x.Object.Kind == definitions.ByTenant && slices.Contains(list[i].Tenants, x.Object.Name)
}

// Past implements alerts.Past.
func (a *alerting) Past(ctx context.Context, q quality.PastRequest, each func(time.Time, string, *quality.Values), running func(time.Time)) error {
	rt := a.rt
	if rt.store == nil {
		return storage.ErrUnavailable
	}
	views := quality.NewViews(quality.ViewOptions{
		Storage: rt.store, Pending: rt.Quality.Pending, Read: rt.Quality.Read, Definitions: rt.Definitions.Current, Clock: rt.Clock,
		Limited: func(ctx context.Context, _ *access.Identity, fn func(context.Context) (bool, error)) error {
			ctx, cancel := context.WithTimeout(ctx, pastWithin)
			defer cancel()
			_, err := fn(ctx)
			return err
		},
		DefaultRange: func() time.Duration { return rt.Config().Search.DefaultRange.D() }, Minutes: func() time.Duration { return rt.Config().Storage.Retention.QualityMinute.D() },
	})
	return views.Past(ctx, q, each, running)
}

// forAPI is what the API and the pages show and do.
func (a *alerting) forAPI() *api.Alerting {
	rt := a.rt
	out := &api.Alerting{
		Engine: a.engine, History: a.history, Hub: a.hub, Destinations: func() []config.AlertDestination { return rt.Config().Alerts.Destinations }, Public: func() string { return rt.Config().PublicAddress() },
		Facts: a.facts, Settings: func() alerts.Settings { return alertSettings(rt.Config()) }, Minutes: func() time.Duration { return rt.Config().Storage.Retention.QualityMinute.D() }, Zone: time.Local,
	}
	if rt.store != nil {
		out.Past = a
	}
	return out
}

// facts reads the state of the collector, from memory.
func (a *alerting) facts() *alerts.Facts {
	rt := a.rt
	f := &alerts.Facts{Drops: rt.dropped(), Queue: new(100 * rt.Queue.Fill())}
	for _, n := range rt.Nodes.List() {
		x := alerts.NodeFact{ID: n.ID, Revoked: n.Revoked != nil, LastData: n.LastDataAt}
		if n.Clock != nil {
			x.Offset = new(float64(n.Clock.OffsetNS) / 1e6)
		}
		if n.Kind == nodes.KindAgent {
			var sum uint64
			for _, v := range n.Drops {
				sum += v
			}
			x.Drops = &sum
		}
		f.Nodes = append(f.Nodes, x)
	}
	if rt.store != nil {
		f.Unavailable = new(rt.Queue.Failing())
		if rt.disk != nil {
			d := rt.disk.State()
			f.Paused, f.Free = &d.Paused, d.FreePct
		}
		if h := rt.maintenance.Health(); h != nil {
			f.Maintenance = new(h.Failed || h.Overdue)
			if h.Archives {
				f.Archive = &h.Unarchived
			}
		} else {
			f.NotLooked = true
		}
	}
	if rt.API != nil {
		if s := rt.API.Status(); s.CertificateNotAfter != nil {
			f.Certificate = &alerts.CertificateFact{NotAfter: *s.CertificateNotAfter, Usable: s.CertificateError == ""}
		}
	}
	for _, p := range rt.correlator.platforms.status() {
		if p.Kind == "asterisk" && p.State != platform.Off {
			f.Platforms = append(f.Platforms, alerts.PartFact{Name: p.Name, Answers: new(p.State == platform.Connected)})
		}
	}
	for _, p := range rt.SignOn.Providers() {
		x := alerts.PartFact{Name: p.Name}
		if p.State != api.ProviderUnknown {
			x.Answers = new(p.State == api.ProviderAnswers)
		}
		f.Providers = append(f.Providers, x)
	}
	for _, d := range a.hub.Status() {
		x := alerts.PartFact{Name: d.Name}
		if d.State != notify.StateUnknown {
			x.Answers = new(d.State != notify.StateSilent)
		}
		f.Destinations = append(f.Destinations, x)
	}
	if c := rt.Verifier.Last(); c != nil && (c.Administrative != audit.Unaltered || c.Access != audit.Unaltered) {
		for _, where := range c.Where {
			f.Altered = append(f.Altered, alerts.AlteredFact{Name: where, At: c.CheckedAt})
		}
	}
	return f
}

// dropped counts the messages and calls that the collector lost because there
// was no time or room for them. What does not belong to any call is not lost.
func (rt *Runtime) dropped() (n uint64) {
	for _, reason := range []string{writeq.ReasonQueueFull, assembly.ReasonActiveCallsCap, assembly.ReasonHopsCap, assembly.ReasonFlowsCap, assembly.ReasonDialogsCap} {
		n += rt.Metrics.Counter("collector_drops_total", reason).Value()
	}
	return n + rt.Metrics.Counter("collector_hep_refused_total", hepsrv.ReasonQueueFull).Value()
}

// after writes the metrics of an evaluation.
func (a *alerting) after(took time.Duration, skipped int) {
	m, n := a.rt.Metrics, a.engine.Counts()
	m.Histogram("collector_alert_evaluation_seconds").Observe(took.Seconds())
	m.Counter("collector_alert_evaluations_skipped_total").Add(uint64(skipped))
	m.Gauge("collector_alert_bytes").Set(float64(n.Bytes))
	a.mu.Lock()
	defer a.mu.Unlock()
	if now := a.rt.Clock.Now(); now.Sub(a.cleaned) >= time.Hour {
		a.cleaned = now
		a.history.Clean()
	}
	a.gauge("collector_alert_rules", n.Rules, func(k string) []string { return []string{k} })
	active := map[string]int{}
	for _, severity := range alerts.Severities {
		for _, silenced := range []bool{false, true} {
			active[severity+" "+strconv.FormatBool(silenced)] = n.Alerts[[2]string{severity, strconv.FormatBool(silenced)}]
		}
	}
	a.gauge("collector_alerts_active", active, func(k string) []string {
		severity, silenced, _ := strings.Cut(k, " ")
		return []string{severity, silenced}
	})
	queued, up := map[string]int{}, map[string]int{}
	for _, d := range a.hub.Status() {
		queued[d.Name] = d.Queued
		if up[d.Name] = 1; d.State == notify.StateSilent {
			up[d.Name] = 0
		}
	}
	one := func(k string) []string { return []string{k} }
	a.gauge("collector_alert_queue", queued, one)
	a.gauge("collector_alert_destination_up", up, one)
}

// gauge writes a family, with 0 for what it had before and is not there.
func (a *alerting) gauge(name string, now map[string]int, labels func(string) []string) {
	was := a.shown[name]
	if was == nil {
		was = map[string]bool{}
		a.shown[name] = was
	}
	for k := range now {
		was[k] = true
	}
	for _, k := range slices.Sorted(maps.Keys(was)) {
		a.rt.Metrics.Gauge(name, labels(k)...).Set(float64(now[k]))
	}
}
