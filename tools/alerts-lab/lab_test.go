// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build alertslab

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/integrations"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// The images, as they were when the lab was written.
const (
	alertmanagerImage = "docker.io/prom/alertmanager:v0.28.1@sha256:27c475db5fb156cab31d5c18a4251ac7ed567746a2483ff264516437a39b15ba"
	prometheusImage   = "docker.io/prom/prometheus:v3.5.0@sha256:63805ebb8d2b3920190daf1cb14a60871b16fd38bed42b857a3182bc621f4996"
	grafanaImage      = "docker.io/grafana/grafana:12.1.1@sha256:a1701c2180249361737a99a01bc770db39381640e4d631825d38ff4535efa47d"
	server60          = "docker.io/zabbix/zabbix-server-pgsql:alpine-6.0-latest@sha256:b3e9566d20a1418f1d5d941c3ee827b66befec2ad593caf34da6db785b7516a3"
	web60             = "docker.io/zabbix/zabbix-web-nginx-pgsql:alpine-6.0-latest@sha256:5d6d4f5d9d7baa29d7befddf3e5d091bbc6a343c788c1747f45230e42b762aba"
	server80          = "docker.io/zabbix/zabbix-server-pgsql:alpine-8.0-latest@sha256:df488d6cf5335c650a44e07f0b86cd51c2fd4582f970491883902e3a3b1853ef"
	web80             = "docker.io/zabbix/zabbix-web-nginx-pgsql:alpine-8.0-latest@sha256:15cc88b2f7f8736de7d986240469b3336cfc75523c71a6e7346a62a62abdea8d"
)

const (
	label  = "org.aztarn.alerts-lab" // of everything that the lab makes
	secret = "lab-only"              // of servers that only this host reaches
	host   = "Aztarn lab"            // in Zabbix
	odd    = `edge "a", b`           // a node whose name has what a key must escape
	trunk  = "carrier-a"
	many   = 150 // trunks: more values than fit in one packet
)

func TestMain(m *testing.M) { browser.Main(m) }

// lab is a network of containers.
type lab struct {
	t  *testing.T
	id string
}

func docker(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, bytes.TrimSpace(out))
	}
	return strings.TrimSpace(string(out)), nil
}

func start(t *testing.T) *lab {
	t.Helper()
	l := &lab{t, fmt.Sprintf("aztarn-alerts-lab-%d-%s", os.Getpid(), strings.ToLower(t.Name()))}
	l.docker("network", "create", "--label", label, l.id)
	t.Cleanup(func() {
		if _, err := docker(context.Background(), "network", "rm", l.id); err != nil {
			t.Error(err)
		}
	})
	return l
}

func (l *lab) docker(args ...string) string {
	l.t.Helper()
	out, err := docker(l.t.Context(), args...)
	if err != nil {
		l.t.Fatal(err)
	}
	return out
}

// run starts a container, whose port only this host reaches, and returns the
// address of the port. Files are copied: a mount would need the paths of the
// host.
func (l *lab) run(name, port, image string, files map[string]string, command []string, options ...string) string {
	l.t.Helper()
	c := l.id + "-" + name
	args := []string{"create", "--label", label, "--name", c, "--network", l.id, "--network-alias", name}
	if port != "" {
		args = append(args, "-p", "127.0.0.1::"+port)
	}
	l.docker(slices.Concat(args, options, []string{image}, command)...)
	l.t.Cleanup(func() {
		if l.t.Failed() {
			out, _ := docker(context.Background(), "logs", "--tail", "15", c)
			l.t.Logf("%s:\n%s", name, out)
		}
		if _, err := docker(context.Background(), "rm", "-f", "-v", c); err != nil {
			l.t.Error(err)
		}
	})
	dir := l.t.TempDir()
	for to, text := range files {
		from := filepath.Join(dir, "file")
		if err := os.WriteFile(from, []byte(text), 0o644); err != nil { //nolint:gosec // the user of the container is another one
			l.t.Fatal(err)
		}
		l.docker("cp", from, c+":"+to)
	}
	l.docker("start", c)
	if port == "" {
		return ""
	}
	return l.docker("port", c, port)
}

func until(t *testing.T, what string, within time.Duration, try func() error) {
	t.Helper()
	for end := time.Now().Add(within); ; time.Sleep(time.Second) { //aztarn:allow-sleep waits for another program
		err := try()
		if err == nil {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("not in time: %s: %v", what, err)
		}
	}
}

func ask(t *testing.T, method, url, auth string, body, into any) error {
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, in)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s: %.500s", res.Status, b)
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(b, into)
}

// collector has a rule about the clocks and another about the calls in
// progress of each trunk.
func collector(t *testing.T, d config.AlertDestination) *webrig.Rig {
	t.Helper()
	d.Name = "lab"
	r := webrig.Start(t, "", func(c *config.Config) {
		c.Alerts.Destinations = []config.AlertDestination{d}
		c.Timeouts.NoMedia, c.Timeouts.Unanswered = config.Duration(5*time.Hour), config.Duration(5*time.Hour)
	})
	now := r.Definitions.Current().Document()
	next := now.Clone()
	next.Trunks = []definitions.Trunk{{Name: trunk, Matches: []definitions.Match{{Network: "192.0.2.0/24"}}}}
	for i := range many {
		next.Trunks = append(next.Trunks, definitions.Trunk{Name: fmt.Sprintf("other-%d", i), Matches: []definitions.Match{{Network: fmt.Sprintf("198.51.100.%d/32", i)}}})
	}
	if _, err := r.Definitions.Change(now.Version, "root", next, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	r.Offset(odd, 0)
	r.AlertRules(
		definitions.AlertRule{Name: "Clocks", Type: definitions.AlertClockOffset, Severity: "critical", Enabled: true, For: new(0), RecoverAfter: new(0), Destinations: []string{"lab"}, Note: "Look at the clock."},
		definitions.AlertRule{Name: "In progress", Type: definitions.AlertConcurrency, Parameters: definitions.AlertParameters{Direction: definitions.AlertAbove}, By: definitions.ByTrunk, Enabled: true, For: new(0), RecoverAfter: new(0), Warning: new(0.5), Destinations: []string{"lab"}},
	)
	return r
}

// call begins one.
func call(r *webrig.Rig) {
	r.Play(webrig.Message{Node: odd, At: r.Clock.Now(), Src: "192.0.2.10:5060", Dst: "192.0.2.20:5060", First: "INVITE sip:b@example.com SIP/2.0", CallID: "lab@example.com", CSeq: "1 INVITE", From: "<sip:a@example.com>;tag=a", To: "<sip:b@example.com>"})
}

// Requirements: 009/FR-005
func TestAlertmanager(t *testing.T) {
	l := start(t)
	at := "http://" + l.run("alertmanager", "9093", alertmanagerImage, nil, nil)
	until(t, "Alertmanager", time.Minute, func() error { return ask(t, http.MethodGet, at+"/api/v2/status", "", nil, nil) })
	// The probe of a destination is an empty list.
	if err := ask(t, http.MethodPost, at+"/api/v2/alerts", "", []any{}, nil); err != nil {
		t.Error("an empty list:", err)
	}
	r := collector(t, config.AlertDestination{Kind: config.KindAlertmanager, URLs: []string{at}, Labels: map[string]string{"team": "voice"}, RunningSignal: true})
	type alert struct {
		Labels, Annotations map[string]string
		GeneratorURL        string
	}
	var list []alert
	have := func(names ...string) func() error {
		return func() error {
			list = nil
			if err := ask(t, http.MethodGet, at+"/api/v2/alerts?active=true", "", nil, &list); err != nil {
				return err
			}
			var got []string
			for _, a := range list {
				got = append(got, a.Labels["alertname"])
			}
			slices.Sort(got)
			if !slices.Equal(got, names) {
				return fmt.Errorf("it has %q", got)
			}
			return nil
		}
	}
	r.Offset(odd, 700*time.Millisecond)
	call(r)
	r.Live("lab@example.com", 1)
	r.Alerts.Evaluate()
	until(t, "both alerts", time.Minute, have("AztarnRunning", "Clocks", "In progress"))
	for _, a := range list {
		switch a.Labels["alertname"] {
		case "Clocks":
			if a.Labels["node"] != odd || a.Labels["severity"] != "critical" || a.Labels["team"] != "voice" || a.Annotations["summary"] == "" || !strings.Contains(a.Annotations["description"], "Look at the clock.") {
				t.Errorf("%+v", a)
			}
		case "In progress":
			if a.Labels["trunk"] != trunk || a.Labels["severity"] != "warning" || a.Annotations["value"] == "" {
				t.Errorf("%+v", a)
			}
		}
	}
	r.Offset(odd, 0)
	r.Alerts.Evaluate()
	until(t, "the end of one", time.Minute, have("AztarnRunning", "In progress"))
	if x, err := r.Destinations.Test(t.Context(), "lab", func() error { return nil }); err != nil || !x.Delivered {
		t.Error(x, err)
	}
	until(t, "the test", time.Minute, have("AztarnRunning", "AztarnTest", "In progress"))
}

type zabbix struct {
	t          *testing.T
	url, token string
	old        bool // the token goes in the body
}

func (z *zabbix) call(method string, params, into any) error {
	body := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}
	auth := ""
	if z.token != "" {
		if z.old {
			body["auth"] = z.token
		} else {
			auth = "Bearer " + z.token
		}
	}
	var out struct {
		Result json.RawMessage
		Error  *struct{ Message, Data string }
	}
	if err := ask(z.t, http.MethodPost, z.url, auth, body, &out); err != nil {
		return err
	}
	if out.Error != nil {
		return errors.New(out.Error.Message + " " + out.Error.Data)
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(out.Result, into)
}

func (z *zabbix) must(method string, params, into any) {
	z.t.Helper()
	if err := z.call(method, params, into); err != nil {
		z.t.Fatalf("%s: %v", method, err)
	}
}

func database(t *testing.T) string {
	b, err := os.ReadFile("../../internal/testkit/pg/image.txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// Requirements: 009/FR-006
func TestZabbix60(t *testing.T) { withZabbix(t, server60, web60, true) }

// Requirements: 009/FR-006
func TestZabbix80(t *testing.T) { withZabbix(t, server80, web80, false) }

func withZabbix(t *testing.T, server, web string, old bool) {
	l := start(t)
	l.run("db", "", database(t), nil, []string{"-c", "fsync=off"}, "-e", "POSTGRES_USER=zabbix", "-e", "POSTGRES_PASSWORD="+secret, "-e", "POSTGRES_DB=zabbix")
	// Without -h it also finds the server that only prepares the database.
	until(t, "the database", time.Minute, func() error {
		_, err := docker(t.Context(), "exec", l.id+"-db", "pg_isready", "-U", "zabbix", "-h", "127.0.0.1")
		return err
	})
	access := []string{"-e", "DB_SERVER_HOST=db", "-e", "POSTGRES_USER=zabbix", "-e", "POSTGRES_PASSWORD=" + secret, "-e", "POSTGRES_DB=zabbix"}
	trapper := l.run("server", "10051", server, nil, nil, append(slices.Clone(access), "-e", "ZBX_CACHEUPDATEFREQUENCY=2")...)
	at := l.run("web", "8080", web, nil, nil, append(access, "-e", "ZBX_SERVER_HOST=server", "-e", "PHP_TZ=UTC")...)
	z := &zabbix{t: t, url: "http://" + at + "/api_jsonrpc.php", old: old}
	until(t, "Zabbix", 5*time.Minute, func() error {
		var token string
		err := z.call("user.login", map[string]string{"username": "Admin", "password": "zabbix"}, &token)
		z.token = token
		return err
	})

	// The template as somebody downloads it.
	file, _ := integrations.Find("zabbix-template.yaml")
	text, err := file.Render(i18n.For("en"), "")
	if err != nil {
		t.Fatal(err)
	}
	add, change := map[string]bool{"createMissing": true}, map[string]bool{"createMissing": true, "updateExisting": true}
	rules := map[string]any{"templates": change, "items": change, "discoveryRules": change, "triggers": change, "valueMaps": change}
	if old {
		rules["groups"] = add
	} else {
		rules["template_groups"], rules["host_groups"] = add, add
	}
	for range 2 { // again, as when a newer version is imported
		z.must("configuration.import", map[string]any{"format": "yaml", "source": string(text), "rules": rules}, nil)
	}
	var template []struct{ TemplateID string }
	z.must("template.get", map[string]any{"filter": map[string]any{"host": []string{"Aztarn"}}}, &template)
	if len(template) != 1 {
		t.Fatal(template)
	}
	var group struct{ GroupIDs []string }
	z.must("hostgroup.create", map[string]string{"name": "Lab"}, &group)
	z.must("host.create", map[string]any{"host": host, "groups": []any{map[string]string{"groupid": group.GroupIDs[0]}}, "templates": []any{map[string]string{"templateid": template[0].TemplateID}}, "macros": []any{map[string]string{"macro": "{$AZTARN.HOSTS}", "value": "0.0.0.0/0"}}}, nil)

	r := collector(t, config.AlertDestination{Kind: config.KindZabbix, Address: trapper, Host: host})
	until(t, "the host to be known by the server", time.Minute, func() error {
		x, err := r.Destinations.Test(t.Context(), "lab", func() error { return nil })
		if err == nil && !x.Delivered {
			err = errors.New(x.Error)
		}
		return err
	})
	r.Offset(odd, 700*time.Millisecond)
	call(r)
	r.Live("lab@example.com", 1)
	r.Alerts.Evaluate()

	values := func() map[string]string {
		var list []struct {
			Key       string `json:"key_"`
			LastValue string
			LastClock string
			Error     string
		}
		z.must("item.get", map[string]any{"output": []string{"key_", "lastvalue", "lastclock", "error"}, "host": host}, &list)
		out := map[string]string{}
		for _, i := range list {
			if i.Error != "" {
				t.Errorf("%s: %s", i.Key, i.Error)
			}
			if i.LastClock != "0" {
				out[i.Key] = i.LastValue
			}
		}
		return out
	}
	node, line := `["edge \"a\", b"]`, `["`+trunk+`"]`
	until(t, "the values", 3*time.Minute, func() error {
		r.Clock.Forward(time.Minute) // each one is sent again
		have := values()
		for key, want := range map[string]string{"aztarn.running": "1", "aztarn.alerts": "2", "aztarn.severity": "0", "aztarn.node.severity" + node: "4", "aztarn.trunk.severity" + line: "3", "aztarn.trunk.in_progress" + line: "1", fmt.Sprintf(`aztarn.trunk.in_progress["other-%d"]`, many-1): "0"} {
			if have[key] != want {
				return fmt.Errorf("%s is %q, and there are %d values", key, have[key], len(have))
			}
		}
		for _, key := range []string{"aztarn.test", "aztarn.node.alert" + node, "aztarn.trunk.alert" + line} {
			if have[key] == "" {
				return errors.New(key + " is empty")
			}
		}
		return nil
	})
	problems := func(want ...string) func() error {
		return func() error {
			var list []struct{ Name, OpData, Severity string }
			z.must("problem.get", map[string]any{"output": []string{"name", "opdata", "severity"}}, &list)
			var got []string
			for _, p := range list {
				if strings.Contains(p.Name, "Alert on") {
					got = append(got, p.Name)
					if p.OpData == "" || strings.Contains(p.OpData, "{") {
						t.Errorf("%s says %q", p.Name, p.OpData)
					}
				}
			}
			if slices.Sort(got); !slices.Equal(got, want) {
				return fmt.Errorf("its problems are %q", got)
			}
			return nil
		}
	}
	onNode, onTrunk := "Alert on node "+odd+" (Critical)", "Alert on trunk "+trunk+" (Warning)"
	until(t, "both problems", time.Minute, problems(onNode, onTrunk))
	r.Offset(odd, 0)
	r.Alerts.Evaluate()
	until(t, "the end of one", time.Minute, problems(onTrunk))
	if have := values(); have["aztarn.node.severity"+node] != "0" || have["aztarn.node.alert"+node] != "" {
		t.Errorf("the end: %q %q", have["aztarn.node.severity"+node], have["aztarn.node.alert"+node])
	}
	t.Logf("%d values", len(values()))
}

// Requirements: 009/FR-009, 009/FR-011
func TestPrometheusAndGrafana(t *testing.T) {
	l := start(t)
	t.Setenv("LAB_TOKEN", strings.Repeat("lab-only", 4))
	r := webrig.Start(t, "", func(c *config.Config) { c.Observe.TokenEnv = "LAB_TOKEN" })
	now := r.Definitions.Current().Document()
	next := now.Clone()
	r.Offset("edge-a", 0)
	next.Trunks = []definitions.Trunk{{Name: trunk, Matches: []definitions.Match{{Network: "192.0.2.0/24"}}}}
	next.Tenants = []definitions.Tenant{{Name: "customer-a", Trunks: []string{trunk}}}
	if _, err := r.Definitions.Change(now.Version, "root", next, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	// Docker Desktop gives this name to the loopback of the host.
	_, port, _ := strings.Cut(r.Observe.Addr().String(), ":")
	conf := fmt.Sprintf(`global: {scrape_interval: 1s}
scrape_configs:
  - job_name: aztarn
    static_configs: [{targets: ["host.docker.internal:%s"]}]
    authorization: {credentials: "%s"}
`, port, strings.Repeat("lab-only", 4))
	prometheus := "http://" + l.run("prometheus", "9090", prometheusImage, map[string]string{"/etc/prometheus/prometheus.yml": conf}, nil)
	grafana := "http://" + l.run("grafana", "3000", grafanaImage, nil, nil, "-e", "GF_SECURITY_ADMIN_PASSWORD="+secret, "-e", "GF_ANALYTICS_REPORTING_ENABLED=false", "-e", "GF_ANALYTICS_CHECK_FOR_UPDATES=false", "-e", "GF_PLUGINS_PREINSTALL_DISABLED=true", "-e", "GF_AUTH_ANONYMOUS_ENABLED=true")

	// Calls of a trunk while it collects: a counter needs two values to grow.
	n := 0
	ring := func() {
		n++
		id := fmt.Sprintf("lab-%d@example.com", n)
		say := func(first, cseq string, back bool) webrig.Message {
			m := webrig.Message{Node: "edge-a", At: r.Clock.Now(), Src: "192.0.2.10:5060", Dst: "192.0.2.20:5060", First: first, CallID: id, CSeq: cseq, From: "<sip:a@example.com>;tag=a", To: "<sip:b@example.com>;tag=b"}
			if back {
				m.Src, m.Dst = m.Dst, m.Src
			}
			return m
		}
		first := say("INVITE sip:b@example.com SIP/2.0", "1 INVITE", false)
		first.To = "<sip:b@example.com>"
		r.Play(first)
		r.Clock.Forward(200 * time.Millisecond)
		r.Play(say("SIP/2.0 180 Ringing", "1 INVITE", true))
		r.Play(say("SIP/2.0 200 OK", "1 INVITE", true), say("ACK sip:b@example.com SIP/2.0", "1 ACK", false))
		if n%4 != 0 { // the others stay in progress
			r.PlayMedia(webrig.Media{Node: "edge-a", CallID: id, Src: "192.0.2.10:4000", Dst: "192.0.2.20:4000", At: r.Clock.Now(), For: time.Second, SSRC: uint32(2 * n), Packets: 50, CNAME: "a"})
			r.Clock.Forward(time.Second)
			r.Play(say("BYE sip:b@example.com SIP/2.0", "2 BYE", false), say("SIP/2.0 200 OK", "2 BYE", true))
		}
	}
	type answer struct {
		Data struct{ Result []json.RawMessage }
	}
	query := func(expr string) (int, error) {
		var x answer
		req, _ := http.NewRequest(http.MethodGet, prometheus+"/api/v1/query", nil)
		q := req.URL.Query()
		q.Set("query", expr)
		req.URL.RawQuery = q.Encode()
		err := ask(t, http.MethodGet, req.URL.String(), "", nil, &x)
		return len(x.Data.Result), err
	}
	until(t, "the metrics with names", 2*time.Minute, func() error {
		ring()
		if n, err := query(`increase(aztarn_trunk_ended_total{trunk="` + trunk + `",result="answered"}[1m]) > 3`); err != nil || n == 0 {
			return fmt.Errorf("%d series, %w", n, errors.Join(err, errors.New("none grew")))
		}
		return nil
	})

	auth := "Basic YWRtaW46" + "bGFiLW9ubHk=" // admin and the password of the lab
	until(t, "Grafana", 2*time.Minute, func() error { return ask(t, http.MethodGet, grafana+"/api/org", auth, nil, nil) })
	if err := ask(t, http.MethodPost, grafana+"/api/datasources", auth, map[string]any{"name": "Prometheus", "uid": "lab", "type": "prometheus", "access": "proxy", "url": "http://prometheus:9090", "isDefault": true}, nil); err != nil {
		t.Fatal(err)
	}
	// What needs a real agent, Linux, a storage limit or something that was dropped.
	absent := regexp.MustCompile(`aztarn_agent_|collector_hep_refused|collector_drops_total|collector_write_seconds|collector_storage|collector_alerts_active|collector_agents_connected|collector_node_clock|collector_process_`)
	for _, f := range integrations.Files() {
		if !strings.HasPrefix(f.Name, "grafana-") {
			continue
		}
		text, err := f.Render(i18n.For("en"), "https://aztarn.example.com")
		if err != nil {
			t.Fatal(err)
		}
		var board map[string]any
		if err := json.Unmarshal(text, &board); err != nil {
			t.Fatal(err)
		}
		var saved struct{ UID, Status string }
		if err := ask(t, http.MethodPost, grafana+"/api/dashboards/db", auth, map[string]any{"dashboard": board, "overwrite": true}, &saved); err != nil || saved.Status != "success" {
			t.Fatalf("%s: %+v %v", f.Name, saved, err)
		}
		var back struct {
			Dashboard struct {
				Panels []struct {
					ID      int
					Title   string
					Targets []struct{ Expr string }
				}
			}
		}
		if err := ask(t, http.MethodGet, grafana+"/api/dashboards/uid/"+saved.UID, auth, nil, &back); err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, p := range back.Dashboard.Panels {
			for _, q := range p.Targets {
				count++
				expr := strings.NewReplacer("$window", "5m", "$__rate_interval", "1m", "$trunk", ".*", "$tenant", ".*", "$node", ".*").Replace(q.Expr)
				var out struct {
					Results map[string]struct {
						Error  string
						Frames []struct {
							Data struct{ Values [][]any }
						}
					}
				}
				// Through Grafana, as the panel does.
				body := map[string]any{"from": "now-5m", "to": "now", "queries": []any{map[string]any{"refId": "A", "datasource": map[string]string{"uid": "lab", "type": "prometheus"}, "expr": expr, "range": true, "intervalMs": 1000, "maxDataPoints": 300}}}
				if err := ask(t, http.MethodPost, grafana+"/api/ds/query", auth, body, &out); err != nil {
					t.Errorf("%s, %s: %v", f.Name, p.Title, err)
					continue
				}
				points := 0
				for _, frame := range out.Results["A"].Frames {
					if v := frame.Data.Values; len(v) > 1 {
						points += len(v[1])
					}
				}
				if x := out.Results["A"].Error; x != "" || points == 0 && !absent.MatchString(expr) {
					t.Errorf("%s, %s: %d points %s\n%s", f.Name, p.Title, points, x, expr)
				}
			}
		}
		t.Logf("%s: %d queries", f.Name, count)
		p := browser.Open(t, browser.Options{Height: 1600})
		p.Allow("") // it is the page of others
		p.Go(grafana + "/d/" + saved.UID + "?kiosk&from=now-5m&to=now")
		time.Sleep(5 * time.Second) //aztarn:allow-sleep the panels of Grafana come one by one
		if dir := os.Getenv("LAB_SHOTS"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, f.Name+".png"), p.Image(), 0o600); err != nil {
				t.Error(err)
			}
		}
		if f.Name != "grafana-traffic.json" {
			continue
		}
		for _, panel := range back.Dashboard.Panels {
			if len(panel.Targets) == 1 && strings.Contains(panel.Targets[0].Expr, "aztarn_trunk_in_progress") {
				follow(t, p, fmt.Sprintf("%s/d/%s?kiosk&from=now-5m&to=now&viewPanel=panel-%d", grafana, saved.UID, panel.ID))
			}
		}
	}
}

// follow looks for the link of a point of a panel, which leads to the calls of
// its trunk at those times.
func follow(t *testing.T, p *browser.Page, at string) {
	t.Helper()
	p.Go(at)
	p.Until(`document.querySelector(".u-over") !== null`)
	time.Sleep(3 * time.Second) //aztarn:allow-sleep Grafana moves the panel while it draws it
	place := browser.Eval[[]float64](p, `(() => { const r = document.querySelector(".u-over").getBoundingClientRect(); return [r.right - 30, r.top + r.height / 2]; })()`)
	p.Do(chromedp.MouseEvent(input.DispatchMouseEventTypeMouseMoved, place[0], place[1]), chromedp.Sleep(500*time.Millisecond), chromedp.MouseClickXY(place[0], place[1]))
	p.Until(`document.querySelector('a[href*="/search?q="]') !== null`)
	link := browser.Eval[string](p, `document.querySelector('a[href*="/search?q="]').href`)
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "aztarn.example.com" || q.Get("q") != `trunk:"`+trunk+`"` {
		t.Errorf("the link is %s", link)
	}
	for _, name := range []string{"from", "to"} {
		if _, err := time.Parse(time.RFC3339, q.Get(name)); err != nil {
			t.Errorf("the link is %s: %v", link, err)
		}
	}
	t.Log(link)
}
