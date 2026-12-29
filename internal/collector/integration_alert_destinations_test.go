// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
)

// writePEM writes a certificate and its key, or an authority.
func writePEM(t *testing.T, name string, c *tls.Certificate) (certFile, keyFile string) {
	t.Helper()
	dir := t.TempDir()
	put := func(file, kind string, b []byte) string {
		p := filepath.Join(dir, file)
		if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	certFile = put(name+".crt", "CERTIFICATE", c.Certificate[0])
	if c.PrivateKey != nil {
		b, err := x509.MarshalPKCS8PrivateKey(c.PrivateKey)
		if err != nil {
			t.Fatal(err)
		}
		keyFile = put(name+".key", "PRIVATE KEY", b)
	}
	return certFile, keyFile
}

func (r *alertRig) post(path string, into any) int {
	r.t.Helper()
	req, _ := http.NewRequestWithContext(r.t.Context(), http.MethodPost, r.URL+api.Base+path, nil)
	req.Header.Set("Authorization", "Bearer "+r.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(b, into); err != nil {
			r.t.Fatal(err)
		}
	}
	return resp.StatusCode
}

// An alert reaches an Alertmanager with a password, a Zabbix with
// certificates, and another one that is reserved for a tenant, which has only
// the trunks and nodes of that tenant. The API and the command test them.
//
// Requirements: 009/FR-005, 009/FR-006, 009/FR-019, 009/FR-024
func TestAlertmanagerAndZabbix(t *testing.T) {
	am := receivers.NewAlertmanager(time.Now, true)
	defer am.Close()
	ca := pki.New(t)
	server, client := ca.Server(t, "127.0.0.1"), ca.Client(t, "aztarn")
	zabbix, err := receivers.NewZabbix(ca.ServerConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	defer zabbix.Close()
	reserved, err := receivers.NewZabbix(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reserved.Close()
	amFile, _ := writePEM(t, "am", &tls.Certificate{Certificate: [][]byte{am.Certificate().Raw}})
	caFile, _ := writePEM(t, "ca", &tls.Certificate{Certificate: [][]byte{ca.Cert.Raw}})
	certFile, keyFile := writePEM(t, "client", &client)
	password := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(password, []byte("a-password-of-a-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newAlertRig(t, func(c *config.Config) {
		c.Alerts.Destinations = append(c.Alerts.Destinations,
			config.AlertDestination{Name: "am", Kind: config.KindAlertmanager, URLs: []string{am.URL}, User: "aztarn", PasswordFile: password, CAFile: amFile, Labels: map[string]string{"team": "voice"}},
			config.AlertDestination{Name: "zbx", Kind: config.KindZabbix, Address: zabbix.Address(), Host: "Aztarn", TLS: &config.AlertTLS{CAFile: caFile, CertFile: certFile, KeyFile: keyFile}, RunningSignal: true},
			config.AlertDestination{Name: "zbx-a", Kind: config.KindZabbix, Address: reserved.Address(), Host: "Aztarn A", Tenants: []string{"customer-a"}},
		)
	})
	am.Now = r.Clock.Now

	doc := *r.Definitions.Current().Document()
	doc.Trunks = []definitions.Trunk{{Name: "carrier-0", Matches: []definitions.Match{{Network: "192.0.2.10"}}}, {Name: "carrier-1", Matches: []definitions.Match{{Network: "192.0.2.11"}}}}
	doc.Tenants = []definitions.Tenant{{Name: "customer-a", Trunks: []string{"carrier-0"}}}
	all := trunkRule(definitions.AlertMetric, definitions.AlertParameters{Metric: "asr"}, 60)
	all.Name, all.Enabled, all.Window, all.MinimumCalls, all.Destinations = "all", true, 60, 3, []string{"am", "zbx"}
	own := all
	own.Name, own.Destinations, own.Limits.Tenants = "of a tenant", []string{"zbx-a"}, []string{"customer-a"}
	doc.Alerts.Rules = []definitions.AlertRule{all, own}
	if _, err := r.Definitions.Change(doc.Version, "test", &doc, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	r.pass(75 * time.Second)
	var list []played
	for range 5 {
		list = append(list, played{trunk: 0, status: "503 Service Unavailable"}, played{trunk: 1, status: "404 Not Found"})
	}
	r.play(list...)
	r.Until("the calls", func() bool {
		return r.Queue.Len() == 0 && r.Alerts.Counts().Bytes > 0 && len(r.calls("from:5550001", r.Clock.Now().Add(-time.Hour), r.Clock.Now().Add(time.Minute))) == 10
	})
	r.Alerts.Evaluate()
	if n := len(r.Alerts.Alerts()); n != 3 {
		t.Fatalf("%d alerts: %s", n, r.active())
	}

	r.Until("Alertmanager", func() bool { return len(am.Firing()) == 2 })
	if got, h := am.Firing(), am.Header(); !slices.Equal(got, []string{"all carrier-0 warning", "all carrier-1 warning"}) || !strings.HasPrefix(h.Get("Authorization"), "Basic ") {
		t.Errorf("%q, %q", got, h.Get("Authorization"))
	}
	const other = `aztarn.trunk.severity["carrier-1"]`
	r.Until("Zabbix", func() bool {
		return zabbix.Value(other) == "3" && zabbix.Value(`aztarn.trunk.severity["carrier-0"]`) == "3"
	})
	r.Until("the reserved one", func() bool { return reserved.Value(`aztarn.trunk.severity["carrier-0"]`) == "3" })
	if v := reserved.Value(`aztarn.trunk.alert["carrier-0"]`); !strings.Contains(v, "carrier-0") {
		t.Errorf("text %q", v)
	}

	// Each says how its test went, by the API and by the command.
	for _, name := range []string{"noc", "am", "zbx", "zbx-a"} {
		var got api.AlertTest
		if code := r.post("/alerts/destinations/"+name+"/test", &got); code != http.StatusOK || !got.Delivered {
			t.Errorf("%s: %d %+v", name, code, got)
		}
	}

	// The values of the last five minutes, once they are known.
	minute := func() (got map[string]string) {
		r.Clock.Forward(time.Minute)
		zabbix.Packets()
		r.post("/alerts/destinations/zbx/test", &api.AlertTest{}) // it wakes what is due
		r.Until("the values of a minute", func() bool {
			list, _, _ := zabbix.Packets()
			for _, p := range list {
				if p[0].Key == "aztarn.running" {
					got = map[string]string{}
					for _, v := range p {
						got[v.Key] = v.Value
					}
				}
			}
			return got != nil
		})
		return got
	}
	const attempts, asr = `aztarn.trunk.attempts["carrier-1"]`, `aztarn.trunk.asr["carrier-1"]`
	if v := zabbix.Value(attempts); v != "-" {
		t.Errorf("%s attempts of a time that is not known", v)
	}
	var got map[string]string
	for range 6 {
		got = minute()
	}
	if v, ok := got[asr]; got[attempts] != "0" || ok {
		t.Errorf("without calls: %s attempts, ASR %s", got[attempts], v)
	}
	r.play(played{trunk: 1, forth: true, back: true}, played{trunk: 1, status: "486 Busy Here"}, played{trunk: 1, status: "404 Not Found"}, played{trunk: 1, status: "503 Service Unavailable"})
	r.ended(14)
	got = minute()
	if _, ok := got[`aztarn.trunk.ner["carrier-1"]`]; got[attempts] != "4" || got[asr] != "25.00" || !ok {
		t.Errorf("%v", got)
	}

	zabbix.Close()
	reply, ok := r.Admin.Handle(admin.Peer{User: "root", Root: true}, []byte(`{"cmd":"alert_test","name":"zbx"}`)).(admin.AlertTestReply)
	if !ok || reply.Delivered || reply.Reason == "" {
		t.Errorf("the one that does not run: %+v", reply)
	}
	if n := strings.Count(fmt.Sprint(r.StatusView().Alerts.Destinations), "answers"); n < 3 {
		t.Errorf("%+v", r.StatusView().Alerts)
	}

	// The values of each minute.
	packets, _, broken := reserved.Packets()
	if len(broken) > 0 {
		t.Errorf("%v", broken)
	}
	var names []string
	for _, p := range packets {
		for _, v := range p {
			if names = append(names, v.Key+"="+v.Value); strings.Contains(v.Key+v.Value, "carrier-1") || strings.Contains(v.Key, "aztarn.node.") {
				t.Errorf("of another tenant, or of nobody: %+v", v)
			}
		}
	}
	if s := strings.Join(names, " "); !strings.Contains(s, `aztarn.trunks=`) || !strings.Contains(s, "carrier-0") {
		t.Errorf("%s", s)
	}
	if strings.Contains(r.Logs(), "a-password-of-a-test") {
		t.Error("the password is in the log")
	}
}

var metricLine = regexp.MustCompile(`(?m)^(aztarn_\w+?)(?:\{(.*)\})? (\S+)$`)

// SC-003: the counts of the metrics are those of the quality view for the same
// calls.
//
// Requirements: 009/FR-009, 009/FR-010
func TestMetricsEqualQuality(t *testing.T) {
	r := newAlertRig(t)
	r.define()
	var list []played
	for i := range 40 {
		c := played{trunk: i % 4, forth: true, back: i%7 != 3}
		switch {
		case i%5 == 1:
			c = played{trunk: i % 4, status: "486 Busy Here"}
		case i%11 == 2:
			c = played{trunk: i % 4, status: "503 Service Unavailable"}
		case i%13 == 4:
			c.lost = 30
		}
		list = append(list, c)
	}
	from := r.Clock.Now().Add(-10 * time.Minute)
	r.play(list...)
	r.ended(40)

	resp, err := http.Get("http://" + r.Observe.Addr().String() + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	got := map[string]float64{}
	for _, m := range metricLine.FindAllStringSubmatch(string(b), -1) {
		v, _ := strconv.ParseFloat(m[3], 64)
		for l := range strings.SplitSeq(m[2], ",") {
			if n, ok := strings.CutPrefix(l, `trunk="`); ok {
				key := strings.TrimSuffix(n, `"`) + " " + strings.TrimPrefix(m[1], "aztarn_trunk_")
				if strings.Contains(m[2], "result=") {
					_, res, _ := strings.Cut(m[2], `result="`)
					res, _, _ = strings.Cut(res, `"`)
					got[key+" "+res] += v
				}
				got[key] += v
			}
		}
	}
	var q api.Quality
	r.ask(fmt.Sprintf("/quality?by=trunk&step=1m&from=%s&to=%s", from.Format("2006-01-02T15:04:05Z07:00"), r.Clock.Now().Add(time.Minute).Format("2006-01-02T15:04:05Z07:00")), &q)
	want := map[string]float64{}
	for _, c := range q.Cells {
		name := *q.Groups[c.Group].Trunk
		add := func(metric, as string, share bool) {
			v := c.Values[metric]
			if v.Value == nil {
				return
			}
			if share {
				want[name+" "+as] += *v.Value / 100 * float64(v.Of)
				return
			}
			want[name+" "+as] += *v.Value
		}
		add("attempts", "attempts_total", false)
		add("asr", "ended_total answered", true)
		add("ner", "effective_total", true)
		add("one_way", "one_way_total", true)
		want[name+" media_known_total"] += float64(c.Values["one_way"].Of)
		want[name+" duration_seconds_count"] += float64(c.Values["acd"].Of)
	}
	if len(want) < 4*6 {
		t.Fatalf("the quality view has %v of %d cells", want, len(q.Cells))
	}
	total := 0.0
	for _, k := range slices.Sorted(maps.Keys(want)) {
		if d := got[k] - want[k]; d > 0.01 || d < -0.01 {
			t.Errorf("%s: %v in the metrics, %v in the view", k, got[k], want[k])
		}
		if strings.HasSuffix(k, " attempts_total") {
			total += want[k]
		}
	}
	if total != 40 {
		t.Errorf("%v attempts of 40", total)
	}
}
