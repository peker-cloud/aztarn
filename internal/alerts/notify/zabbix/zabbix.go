// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package zabbix

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

const (
	// discoverEvery is how often the trunks and nodes are said again.
	discoverEvery = time.Hour
	// learning is how long Zabbix can take to know the items of something
	// that it was just told of. Until then it does not take their values.
	learning = 10 * time.Minute
)

// Keys of the items (contracts/notifications.md). Those of a trunk or node
// have its name.
const (
	KeyTrunks   = "aztarn.trunks"
	KeyNodes    = "aztarn.nodes"
	KeySeverity = "aztarn.severity"
	KeyAlert    = "aztarn.alert"
	KeyAlerts   = "aztarn.alerts"
	KeyRunning  = "aztarn.running"
	KeyTest     = "aztarn.test"
)

// Macros of the discoveries.
const (
	MacroTrunk  = "{#TRUNK}"
	MacroTenant = "{#TENANT}"
	MacroNode   = "{#NODE}"
)

// The ends of the keys of a trunk and of a node.
var (
	TrunkItems = []string{"attempts", "in_progress", "asr", "ner", "one_way", "severity", "alert"}
	NodeItems  = []string{"state", "silent_s", "severity", "alert"}
)

// TrunkKey and NodeKey are the key of an item of a trunk or node.
func TrunkKey(item, name string) string { return "aztarn.trunk." + item + quoted(name) }
func NodeKey(item, name string) string  { return "aztarn.node." + item + quoted(name) }

func quoted(name string) string { return `["` + strings.ReplaceAll(name, `"`, `\"`) + `"]` }

// nameable: a key cannot have a name that ends with the character that would
// escape its last quote.
func nameable(name string) bool { return name != "" && !strings.HasSuffix(name, `\`) }

// Trunk has the values of a trunk. Those that are not known are nil.
type Trunk struct {
	Name, Tenant     string
	Attempts         *int64 // of the last 5 minutes, as the shares, in percent
	ASR, NER, OneWay *float64
	InProgress       int
}

// Node has the values of a node.
type Node struct {
	Name, State string
	Silent      *time.Duration
}

// Options of a destination.
type Options struct {
	Address string
	Host    string      // its name in Zabbix
	TLS     *tls.Config // nil: without encryption
	Texts   *notify.Texts
	Now     func() time.Time
	// Known lists the alerts that this destination knows and that fire.
	Known func() []alerts.Alert
	// Values are the trunks and nodes that it can have.
	Values func() ([]Trunk, []Node)
}

// Sender implements notify.Sender and notify.Periodic.
type Sender struct {
	o Options

	mu         sync.Mutex
	told       time.Time // of the last discovery
	last       string    // what it said
	discovered map[string]time.Time
}

// New returns a destination.
func New(o Options) *Sender { return &Sender{o: o, discovered: map[string]time.Time{}} }

// Close implements notify.Sender.
func (s *Sender) Close() {}

// place is where the alerts of an object are shown.
type place struct{ kind, name string }

func placeOf(a *alerts.Alert) place {
	if o := a.Object; !a.More() && (o.Kind == definitions.ByTrunk || o.Kind == definitions.ByNode) && nameable(o.Name) {
		return place{o.Kind, o.Name}
	}
	return place{}
}

func (p place) keys() (severity, alert string) {
	switch p.kind {
	case definitions.ByTrunk:
		return TrunkKey("severity", p.name), TrunkKey("alert", p.name)
	case definitions.ByNode:
		return NodeKey("severity", p.name), NodeKey("alert", p.name)
	}
	return KeySeverity, KeyAlert
}

// highest finds the most severe alert of each place.
func highest(list []alerts.Alert) map[place]*alerts.Alert {
	out := map[place]*alerts.Alert{}
	for i := range list {
		a := &list[i]
		if p := placeOf(a); out[p] == nil || a.Rank() > out[p].Rank() {
			out[p] = a
		}
	}
	return out
}

func (s *Sender) severity(p place, a *alerts.Alert, now time.Time) []value {
	severity, text := p.keys()
	rank, said := 0, ""
	if a != nil {
		rank, said = a.Rank(), s.o.Texts.Summary(a)
	}
	return []value{s.value(severity, strconv.Itoa(rank), now), s.value(text, said, now)}
}

func (s *Sender) value(key, v string, now time.Time) value {
	return value{s.o.Host, key, v, now.Unix()}
}

func (s *Sender) send(ctx context.Context, list []value, now time.Time) (taken, refused int, err error) {
	return exchange(ctx, s.o.Address, s.o.TLS, list, now)
}

// notTaken is why values are refused, as far as Zabbix lets one know.
func (s *Sender) notTaken(n int) error {
	return notify.Refusal{Text: fmt.Sprintf("Zabbix did not take %d values: is there a host %q with the template of Aztarn, which accepts this server?", n, s.o.Host)}
}

// Send implements notify.Sender. The values of a message are the state of its
// objects after it.
func (s *Sender) Send(ctx context.Context, m *notify.Message) error {
	now := s.o.Now()
	switch m.Kind {
	case notify.KindTest:
		switch taken, refused, err := s.send(ctx, []value{s.value(KeyTest, s.o.Texts.Test(), now)}, now); {
		case err != nil:
			return err
		case taken == 0:
			return s.notTaken(refused)
		}
		return nil
	case notify.KindRunning:
		return nil // Period says it
	}
	if err := s.discover(ctx, now); err != nil {
		return err
	}
	known := s.o.Known()
	for i := range m.Notices {
		n := &m.Notices[i]
		at := slices.IndexFunc(known, func(a alerts.Alert) bool { return a.ID == n.Alert.ID })
		if at >= 0 {
			known = slices.Delete(known, at, at+1)
		}
		if n.Event != alerts.EventEnded {
			known = append(known, n.Alert)
		}
	}
	top := highest(known)
	var list []value
	said := map[place]bool{}
	for i := range m.Notices {
		if p := placeOf(&m.Notices[i].Alert); !said[p] {
			said[p] = true
			list = append(list, s.severity(p, top[p], now)...)
		}
	}
	_, refused, err := s.send(ctx, list, now)
	if err != nil || refused == 0 {
		return err
	}
	// It does not say which ones, so each object goes on its own.
	each := make(notify.Each, len(m.Notices))
	results := map[place]error{}
	for i := range m.Notices {
		p := placeOf(&m.Notices[i].Alert)
		if _, ok := results[p]; !ok {
			_, refused, err := s.send(ctx, s.severity(p, top[p], now), now)
			if err == nil && refused > 0 && !s.isLearning(p, now) {
				err = s.notTaken(refused)
			}
			results[p] = err // Period says it again while it learns
		}
		each[i] = results[p]
	}
	if !slices.ContainsFunc(each, func(err error) bool { return err != nil }) {
		return nil
	}
	return each
}

func (s *Sender) isLearning(p place, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.discovered[p.kind+" "+p.name]
	return ok && now.Sub(at) < learning
}

// discover says which trunks and nodes there are, when it changed and each
// hour.
func (s *Sender) discover(ctx context.Context, now time.Time) error {
	trunks, nodes := s.o.Values()
	a, b := make([]map[string]string, 0, len(trunks)), make([]map[string]string, 0, len(nodes))
	names := map[string]bool{}
	for _, t := range trunks {
		if nameable(t.Name) {
			a, names[definitions.ByTrunk+" "+t.Name] = append(a, map[string]string{MacroTrunk: t.Name, MacroTenant: t.Tenant}), true
		}
	}
	for _, n := range nodes {
		if nameable(n.Name) {
			b, names[definitions.ByNode+" "+n.Name] = append(b, map[string]string{MacroNode: n.Name}), true
		}
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	said := string(x) + string(y)
	s.mu.Lock()
	due := said != s.last || now.Sub(s.told) >= discoverEvery
	s.mu.Unlock()
	if !due {
		return nil
	}
	taken, _, err := s.send(ctx, []value{s.value(KeyTrunks, string(x), now), s.value(KeyNodes, string(y), now)}, now)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if taken == 2 {
		s.told, s.last = now, said
	}
	for n := range names {
		if _, ok := s.discovered[n]; !ok && taken == 2 {
			s.discovered[n] = now
		}
	}
	for n := range s.discovered {
		if !names[n] {
			delete(s.discovered, n)
		}
	}
	return nil
}

// Period implements notify.Periodic: every value, each minute.
func (s *Sender) Period(ctx context.Context) error {
	now := s.o.Now()
	if err := s.discover(ctx, now); err != nil {
		return err
	}
	trunks, nodes := s.o.Values()
	known := s.o.Known()
	top := highest(known)
	list := []value{s.value(KeyRunning, "1", now), s.value(KeyAlerts, strconv.Itoa(len(known)), now)}
	list = append(list, s.severity(place{}, top[place{}], now)...)
	share := func(key string, v *float64) {
		if v != nil {
			list = append(list, s.value(key, strconv.FormatFloat(*v, 'f', 2, 64), now))
		}
	}
	for _, t := range trunks {
		if !nameable(t.Name) {
			continue
		}
		list = append(list, s.value(TrunkKey("in_progress", t.Name), strconv.Itoa(t.InProgress), now))
		if t.Attempts != nil {
			list = append(list, s.value(TrunkKey("attempts", t.Name), strconv.FormatInt(*t.Attempts, 10), now))
		}
		share(TrunkKey("asr", t.Name), t.ASR)
		share(TrunkKey("ner", t.Name), t.NER)
		share(TrunkKey("one_way", t.Name), t.OneWay)
		p := place{definitions.ByTrunk, t.Name}
		list = append(list, s.severity(p, top[p], now)...)
	}
	for _, n := range nodes {
		if !nameable(n.Name) {
			continue
		}
		list = append(list, s.value(NodeKey("state", n.Name), n.State, now))
		if n.Silent != nil {
			list = append(list, s.value(NodeKey("silent_s", n.Name), strconv.FormatInt(int64(*n.Silent/time.Second), 10), now))
		}
		p := place{definitions.ByNode, n.Name}
		list = append(list, s.severity(p, top[p], now)...)
	}
	switch taken, refused, err := s.send(ctx, list, now); {
	case err != nil:
		return err
	case taken == 0:
		return s.notTaken(refused)
	}
	return nil // what it does not know yet goes again in the next period
}
