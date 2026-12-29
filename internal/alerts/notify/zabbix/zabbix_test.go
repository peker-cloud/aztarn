// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package zabbix

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
)

var noon = time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)

type rig struct {
	*Sender
	t      *testing.T
	z      *receivers.Zabbix
	now    time.Time
	known  []alerts.Alert
	trunks []Trunk
	nodes  []Node
}

func start(t *testing.T, change func(*Options)) *rig {
	z, err := receivers.NewZabbix(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(z.Close)
	r := &rig{t: t, z: z, now: noon, trunks: []Trunk{{Name: "carrier-a", Tenant: "acme", Attempts: new(int64(120)), ASR: new(61.234), NER: new(95.0), InProgress: 7}, {Name: "carrier-b"}}, nodes: []Node{{Name: "edge-a", State: "connected", Silent: new(3 * time.Second)}, {Name: "edge-b", State: "disconnected"}}}
	o := Options{
		Address: z.Address(), Host: "Aztarn", Texts: notify.NewTexts("en"), Now: func() time.Time { return r.now }, Known: func() []alerts.Alert { return append([]alerts.Alert{}, r.known...) },
		Values: func() ([]Trunk, []Node) { return r.trunks, r.nodes },
	}
	if change != nil {
		change(&o)
	}
	r.Sender = New(o)
	return r
}

func alert(id, kind, name, severity string) alerts.Alert {
	return alerts.Alert{ID: id, Rule: "r", RuleName: "One-way media", Type: "metric", Metric: "one_way", Object: alerts.Object{Kind: kind, Name: name}, Threshold: new(3.0), Unit: "%", Window: 300, Basis: "ended", Severity: severity, State: alerts.StateFiring, StartedAt: noon, Last: &alerts.Value{Value: 4.8, Unit: "%", Calls: 125, Matching: 6}}
}

func (r *rig) send(event string, list ...alerts.Alert) error {
	m := &notify.Message{Kind: notify.KindAlerts}
	for _, a := range list {
		m.Notices = append(m.Notices, alerts.Notice{Alert: a, Change: 1, Event: event})
	}
	return r.Send(r.t.Context(), m)
}

func (r *rig) period() {
	r.t.Helper()
	if err := r.Period(r.t.Context()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) has(want map[string]string) {
	r.t.Helper()
	for k, v := range want {
		if got := r.z.Value(k); got != v {
			r.t.Errorf("%s: %q, want %q", k, got, v)
		}
	}
	if _, _, broken := r.z.Packets(); len(broken) > 0 {
		r.t.Errorf("not as the protocol says: %q", broken)
	}
}

// Requirements: 009/FR-006, 009/FR-020
func TestPeriodicValues(t *testing.T) {
	r := start(t, nil)
	r.known = []alerts.Alert{alert("1", definitions.ByTrunk, "carrier-a", "warning"), alert("2", definitions.ByTrunk, "carrier-a", "critical"), alert("3", definitions.ByNode, "edge-b", "notice"), alert("4", definitions.ByAll, "", "info")}
	r.period()
	r.has(map[string]string{
		"aztarn.trunks": `[{"{#TENANT}":"acme","{#TRUNK}":"carrier-a"},{"{#TENANT}":"","{#TRUNK}":"carrier-b"}]`, "aztarn.nodes": `[{"{#NODE}":"edge-a"},{"{#NODE}":"edge-b"}]`,
		`aztarn.trunk.attempts["carrier-a"]`: "120", `aztarn.trunk.in_progress["carrier-a"]`: "7", `aztarn.trunk.asr["carrier-a"]`: "61.23", `aztarn.trunk.ner["carrier-a"]`: "95.00", `aztarn.trunk.one_way["carrier-a"]`: "-",
		`aztarn.trunk.severity["carrier-a"]`: "4", `aztarn.trunk.alert["carrier-a"]`: "One-way media 4.8% (threshold 3%) on trunk carrier-a, 6 of 125 calls in 5 min", `aztarn.trunk.attempts["carrier-b"]`: "-",
		`aztarn.trunk.severity["carrier-b"]`: "0", `aztarn.trunk.alert["carrier-b"]`: "", `aztarn.node.state["edge-a"]`: "connected", `aztarn.node.silent_s["edge-a"]`: "3", `aztarn.node.silent_s["edge-b"]`: "-",
		`aztarn.node.severity["edge-b"]`: "2", "aztarn.severity": "1", "aztarn.alerts": "4", "aztarn.running": "1",
	})
	// The discovery goes when it changes and each hour.
	said := func() bool {
		n := 0
		packets, _, _ := r.z.Packets()
		for _, p := range packets {
			for _, v := range p {
				if v.Host != "Aztarn" || v.Clock != r.now.Unix() {
					t.Errorf("%+v", v)
				}
				if v.Key == KeyTrunks {
					n++
				}
			}
		}
		return n > 0
	}
	r.now = r.now.Add(time.Minute)
	if r.period(); said() {
		t.Error("nothing changed")
	}
	r.trunks = append(r.trunks, Trunk{Name: "carrier-c"})
	if r.period(); !said() {
		t.Error("a new trunk")
	}
	r.now = r.now.Add(time.Hour)
	if r.period(); !said() {
		t.Error("an hour later")
	}
}

// Requirements: 009/FR-006
func TestAlertInZabbix(t *testing.T) {
	r := start(t, nil)
	r.period()
	a, b := alert("1", definitions.ByTrunk, "carrier-a", "warning"), alert("2", definitions.ByTrunk, "carrier-a", "notice")
	severity := func(want string) { t.Helper(); r.has(map[string]string{`aztarn.trunk.severity["carrier-a"]`: want}) }
	if err := r.send(alerts.EventStarted, a, b); err != nil {
		t.Fatal(err)
	}
	severity("3")
	r.known = []alerts.Alert{a, b}
	// The highest one ends, and the other goes on.
	if err := r.send(alerts.EventEnded, a); err != nil {
		t.Fatal(err)
	}
	severity("2")
	r.known = []alerts.Alert{b}
	b.Severity = "critical"
	if err := r.send(alerts.EventSeverityChanged, b); err != nil {
		t.Fatal(err)
	}
	severity("4")
	r.known = []alerts.Alert{b}
	if err := r.send(alerts.EventEnded, b); err != nil {
		t.Fatal(err)
	}
	severity("0")
	r.has(map[string]string{`aztarn.trunk.alert["carrier-a"]`: ""})
	// What is not of a trunk or node is of the installation.
	if err := r.send(alerts.EventStarted, alert("3", definitions.ByDestination, "mobile", "warning")); err != nil {
		t.Fatal(err)
	}
	r.has(map[string]string{"aztarn.severity": "3", "aztarn.alert": "One-way media 4.8% (threshold 3%) to mobile, 6 of 125 calls in 5 min"})
}

// Zabbix does not take the values of a trunk that it was just told of. They go
// again with the next period. Later it is a refusal.
//
// Requirements: 009/FR-006, 009/FR-008
func TestItemsThatAreNotThereYet(t *testing.T) {
	r := start(t, nil)
	r.z.Knows(func(k string) bool { return !strings.Contains(k, "carrier-a") })
	a, b := alert("1", definitions.ByTrunk, "carrier-a", "warning"), alert("2", definitions.ByTrunk, "carrier-b", "warning")
	if err := r.send(alerts.EventStarted, a, b); err != nil {
		t.Fatalf("just discovered: %v", err)
	}
	r.has(map[string]string{`aztarn.trunk.severity["carrier-b"]`: "3", `aztarn.trunk.severity["carrier-a"]`: "-"})
	r.known = []alerts.Alert{a, b}
	r.z.Knows(nil)
	r.now = r.now.Add(time.Minute)
	r.period()
	r.has(map[string]string{`aztarn.trunk.severity["carrier-a"]`: "3"})

	r.now = r.now.Add(learning)
	r.z.Knows(func(k string) bool { return !strings.Contains(k, "carrier-a") })
	err := r.send(alerts.EventEnded, a, b)
	var each notify.Each
	var no notify.Refusal
	if !errors.As(err, &each) || !errors.As(each[0], &no) || each[1] != nil {
		t.Errorf("%#v", err)
	}
	// Nothing is taken: the host is not there.
	r.z.Knows(func(string) bool { return false })
	for what, err := range map[string]error{"period": r.Period(t.Context()), "test": r.Send(t.Context(), &notify.Message{Kind: notify.KindTest})} {
		if !errors.As(err, &no) || !strings.Contains(no.Text, `"Aztarn"`) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// Requirements: 009/FR-006
func TestPacketsAreLimited(t *testing.T) {
	r := start(t, nil)
	r.trunks = nil
	long := strings.Repeat("ñ", 1000)
	for i := range 300 {
		name := fmt.Sprintf(`trunk "%d"`, i)
		r.trunks = append(r.trunks, Trunk{Name: name, Attempts: new(int64(1)), ASR: new(1.0), NER: new(1.0), OneWay: new(1.0)})
		a := alert(name, definitions.ByTrunk, name, "warning")
		a.Object.Name = name
		a.Type, a.Metric, a.RuleName = "metric", "one_way", long
		r.known = append(r.known, a)
	}
	r.trunks = append(r.trunks, Trunk{Name: `ends with \`}, Trunk{Name: ""})
	r.period()
	r.has(map[string]string{`aztarn.trunk.attempts["trunk \"7\""]`: "1", `aztarn.trunk.severity["trunk \"299\""]`: "3"})
	r.period()
	packets, largest, _ := r.z.Packets()
	total := 0
	for _, p := range packets {
		if total += len(p); len(p) > 250 {
			t.Errorf("%d values in a packet", len(p))
		}
	}
	if total != 4+300*7+2*3+1 || largest > 128<<10 {
		t.Errorf("%d values, and %d bytes the largest packet", total, largest)
	}
	list := make([]value, 100)
	for i := range list {
		list[i] = value{"h", fmt.Sprint("k", i), strings.Repeat("x", 10_000), 1}
	}
	if taken, _, err := exchange(t.Context(), r.z.Address(), nil, list, noon); err != nil || taken != 100 {
		t.Errorf("%d %v", taken, err)
	}
	if _, largest, _ = r.z.Packets(); largest > 128<<10 {
		t.Errorf("%d bytes", largest)
	}
}

// Requirements: 009/FR-006, 009/FR-008, 009/FR-021
func TestOddAnswers(t *testing.T) {
	r := start(t, nil)
	frame := func(body string) []byte { return packet([]byte(body)) }
	long := append([]byte("ZBXD\x01"), 0, 0, 0, 0, 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(long[5:], 1<<30)
	for name, x := range map[string]struct {
		answer  []byte
		refusal bool
		says    string
	}{
		"nothing":        {nil, false, "cut"},
		"cut":            {frame(`{"response":"success"}`)[:20], false, "cut"},
		"too long":       {long, false, "too long"},
		"compressed":     {append([]byte("ZBXD\x03"), make([]byte, 8)...), false, "not of Zabbix"},
		"something else": {[]byte("HTTP/1.1 400 Bad Request\r\n\r\n"), false, "not of Zabbix"},
		"not JSON":       {frame("ok"), false, "not of Zabbix"},
		"without counts": {frame(`{"response":"success","info":"fine"}`), false, "how many"},
		"failed":         {frame(`{"response":"failed","info":"no\nhost"}`), true, "failed: no host"},
	} {
		r.z.Raw(func(c net.Conn) { _, _ = c.Write(x.answer) })
		err := r.Send(t.Context(), &notify.Message{Kind: notify.KindTest})
		var no notify.Refusal
		if err == nil || errors.As(err, &no) != x.refusal || !strings.Contains(err.Error(), x.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// One that says nothing does not hold it.
	hold := make(chan struct{})
	defer close(hold)
	r.z.Raw(func(net.Conn) { <-hold })
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := r.Send(ctx, &notify.Message{Kind: notify.KindTest}); err == nil || err.Error() != "no answer in time" {
		t.Error(err)
	}
}

// Requirements: 009/FR-006
func TestEncryption(t *testing.T) {
	ca := pki.New(t)
	server, client := ca.Server(t, "zabbix.example.com"), ca.Client(t, "aztarn")
	z, err := receivers.NewZabbix(ca.ServerConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	send := func(conf *tls.Config) error {
		r := start(t, func(o *Options) { o.Address, o.TLS = z.Address(), conf })
		return r.Send(t.Context(), &notify.Message{Kind: notify.KindTest})
	}
	if err := send(ca.ClientConfig(client, "zabbix.example.com")); err != nil || z.Value(KeyTest) != "This is a test of Aztarn. Nothing has happened." {
		t.Errorf("%v %q", err, z.Value(KeyTest))
	}
	if err := send(ca.ClientConfig(client, "other.example.com")); err == nil {
		t.Error("another name")
	}
	if err := send(pki.New(t).ClientConfig(client, "zabbix.example.com")); err == nil {
		t.Error("another authority")
	}
	if err := send(nil); err == nil {
		t.Error("without encryption")
	}
}

// Requirements: 009/FR-006, 009/FR-021
func FuzzAnswer(f *testing.F) {
	f.Add(packet([]byte(`{"response":"success","info":"processed: 1; failed: 0; total: 1; seconds spent: 0.000055"}`)))
	f.Add([]byte("ZBXD\x01\xff\xff\xff\xff\x00\x00\x00\x00"))
	f.Add([]byte("ZBXD\x01\x02\x00\x00\x00\x00\x00\x00\x00{}"))
	f.Fuzz(func(t *testing.T, b []byte) {
		body, err := readPacket(bytes.NewReader(b))
		if err != nil {
			return
		}
		if len(body) > notify.MaxAnswer {
			t.Errorf("%d bytes", len(body))
		}
		taken, refused, err := parseAnswer(body)
		if taken < 0 || refused < 0 || err != nil && err.Error() == "" {
			t.Errorf("%d %d %v", taken, refused, err)
		}
	})
}
