// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	parse "golang.org/x/net/html"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/ui"
)

// enrolled adds an agent that sends data.
func (s *site) enrolled(id string) {
	s.t.Helper()
	until := s.Clock.Now().Add(90 * 24 * time.Hour)
	if err := s.NodeStore.Enroll(id, state.Cert{Serial: "01", NotAfter: until}, s.Clock.Now()); err != nil {
		s.t.Fatal(err)
	}
	s.Nodes.Update(id, nodes.KindAgent, nodes.AuthCertificate, func(n *nodes.Status) {
		n.Connection, n.LastDataAt, n.Cert = nodes.Connected, s.Clock.Now(), &nodes.Cert{Serial: "01", NotAfter: until}
		n.Clock = &nodes.Clock{OffsetNS: 12_000_000, Source: "measured", Confidence: 1}
		n.Drops = map[string]uint64{"kernel": 1200, "queue_full": 3}
	})
}

// audited are the records of the audit of administrative actions.
func (s *site) audited() (out []admin.Record) {
	s.t.Helper()
	files, _ := filepath.Glob(filepath.Join(s.Config().State.Dir, admin.AuditDir, "*.jsonl"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			s.t.Fatal(err)
		}
		for line := range strings.Lines(string(b)) {
			var r admin.Record
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				s.t.Fatal(f, err)
			}
			out = append(out, r)
		}
	}
	return out
}

// Requirements: 005/FR-014, 005/FR-022
func TestNodes(t *testing.T) {
	s := open(t)
	s.enrolled("edge-a")
	s.enrolled("edge-b")
	s.Nodes.HEPPacket("proxy", 2001, nodes.AuthNone, s.Clock.Now())
	_, secret := s.Token("admin", nil)
	_, viewer := s.Token("viewer", []access.Permission{access.ViewCalls})
	_, limited := s.Token("limited", nil, "edge-a")
	page := s.see("/nodes", s.signIn(secret, false))
	list := page.one("nodes")
	for _, want := range []string{"edge-a", "edge-b", "proxy/2001", "Agent", "Certificate", "HEP", "Without a key: not authenticated", "Connected", "Receiving", "+12 ms", "Measured by the agent", "1,203", "kernel 1,200, queue_full 3", "Revoke"} {
		if !strings.Contains(list, want) {
			t.Errorf("no %q in %q", want, list)
		}
	}
	if !has(page, "add-agent") || !has(page, "add-hep") || strings.Count(page.body, "/revoke\"") != 2 {
		t.Error("not the actions of an administrator")
	}
	for who, x := range map[string]struct {
		secret string
		nodes  int
	}{"viewer": {viewer, 3}, "limited": {limited, 1}} {
		page := s.see("/nodes", s.signIn(x.secret, false))
		if n := strings.Count(page.body, `<b>`); n != x.nodes || has(page, "add-agent") || has(page, "add-hep") || strings.Contains(page.body, "/revoke") {
			t.Errorf("%s: %d nodes: %s", who, n, page.one("nodes"))
		}
	}
}

// The token is in one answer, which nothing keeps, and nowhere else.
//
// Requirements: 005/FR-014
func TestEnrollment(t *testing.T) {
	s := open(t)
	id, secret := s.Token("admin", nil)
	cookie := s.signIn(secret, false)
	r := s.do(asked{method: "POST", path: "/nodes/enroll", cookie: cookie, form: url.Values{"node": {"edge-c"}, "address": {"collector.example.com:9060"}, "ttl": {"1h"}}})
	body := text(r)
	page := seen{Node: parsed(t, body), body: body}
	command := page.one("command")
	token, ok := strings.CutPrefix(command, "sudo aztarn agent enroll --collector collector.example.com:9060 --token ")
	if r.StatusCode != http.StatusOK || !ok || len(token) < 40 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %q", r.StatusCode, command)
	}
	if !strings.Contains(body, "Only an agent with the name edge-c") || !strings.Contains(body, "until 15 Jan") && !strings.Contains(body, "until ") {
		t.Error("the page does not say for whom and until when")
	}
	if e, _ := attr(all(page.Node, "id", "command")[0], "data-once"); e != "" || len(all(page.Node, "data-once", "")) != 1 {
		t.Error("the browser could show it again")
	}
	a := s.audited()
	if last := a[len(a)-1]; last.Action != admin.ActionTokenCreate || last.Actor.APIToken != id || last.Actor.User != "admin" {
		t.Errorf("the audit has %+v", last)
	}
	// The address asks for nothing, so there is no way to read it again.
	if r := s.do(asked{path: "/nodes/enroll", cookie: cookie}); r.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", r.StatusCode)
	}
	b, _ := json.Marshal(a)
	c, _ := json.Marshal(s.records())
	if strings.Contains(s.Logs()+string(b)+string(c)+s.see("/nodes", cookie).body, token) {
		t.Error("the token is somewhere else")
	}

	n := len(a)
	for name, x := range map[string]struct {
		form url.Values
		says string
	}{
		"name":            {url.Values{"node": {"Edge C"}, "address": {"collector.example.com:9060"}}, "1 to 64 characters"},
		"address":         {url.Values{"node": {"edge-c"}, "address": {"collector.example.com"}}, "host:port"},
		"without a host":  {url.Values{"node": {"edge-c"}, "address": {":9060"}}, "host:port"},
		"a wrong time":    {url.Values{"address": {"collector.example.com:9060"}, "ttl": {"soon"}}, "ttl"},
		"for a long time": {url.Values{"address": {"collector.example.com:9060"}, "ttl": {"900d"}}, "AZ-1308"},
	} {
		page, _ := s.send("/nodes/enroll", cookie, x.form)
		if page.status != http.StatusBadRequest || !strings.Contains(page.one("why"), x.says) || page.value("node") != x.form.Get("node") || page.value("address") != x.form.Get("address") {
			t.Errorf("%s: %d %q, form %q %q", name, page.status, page.one("why"), page.value("node"), page.value("address"))
		}
	}
	if len(s.audited()) != n {
		t.Error("something was created")
	}
}

// Requirements: 005/FR-014, 005/FR-022
func TestRevoke(t *testing.T) {
	s := open(t)
	s.enrolled("edge-a")
	s.Nodes.HEPPacket("proxy", 2001, nodes.AuthHEPKey, s.Clock.Now())
	id, secret := s.Token("admin", nil)
	cookie := s.signIn(secret, false)
	// The list only leads to the question, which has the name.
	if list := s.see("/nodes", cookie); !strings.Contains(list.body, `href="/nodes/edge-a/revoke"`) || strings.Contains(list.body, `action="/nodes/edge-a/revoke"`) {
		t.Error("the list revokes without asking")
	}
	page := s.see("/nodes/edge-a/revoke", cookie)
	if page.one("node") != "edge-a" || !strings.Contains(page.one("revoke"), "Revoke edge-a") {
		t.Errorf("%q %q", page.one("node"), page.one("revoke"))
	}
	if s.NodeStore.Revoked("edge-a") {
		t.Fatal("the question revoked it")
	}
	if _, to := s.send("/nodes/edge-a/revoke", cookie, url.Values{}); to != "/nodes" || !s.NodeStore.Revoked("edge-a") {
		t.Errorf("not revoked, to %q", to)
	}
	if page := s.see("/nodes/edge-a/revoke", cookie); has(page, "revoke") || !strings.Contains(page.body, "It was revoked on") {
		t.Error("the page offers to revoke it again")
	}
	if list := s.see("/nodes", cookie); !strings.Contains(list.one("nodes"), "Revoked") || strings.Contains(list.body, "/edge-a/revoke") {
		t.Errorf("the list has %q", list.one("nodes"))
	}
	a := s.audited()
	if last := a[len(a)-1]; last.Action != admin.ActionAgentRevoke || last.Target != "edge-a" || last.Actor.APIToken != id {
		t.Errorf("the audit has %+v", last)
	}
	for _, path := range []string{"/nodes/other/revoke", "/nodes/proxy%2F2001/revoke"} {
		if page := s.see(path, cookie); page.status != http.StatusNotFound {
			t.Errorf("%s: %d", path, page.status)
		}
		if page, _ := s.send(path, cookie, url.Values{}); page.status != http.StatusNotFound {
			t.Errorf("POST %s: %d", path, page.status)
		}
	}
}

// lines is the text of an element with its line breaks.
func (x seen) lines(id string) string {
	var b strings.Builder
	for _, e := range all(x.Node, "id", id) {
		for n := range e.Descendants() {
			if n.Type == parse.TextNode {
				b.WriteString(n.Data)
			}
		}
	}
	return b.String()
}

func hep(kv ...string) string {
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return "/nodes/hep-source?" + v.Encode()
}

// The options are those of the usage of heplify 2.1:
// https://github.com/sipcapture/heplify
//
// Requirements: 005/FR-014
func TestHEPSource(t *testing.T) {
	s := open(t)
	_, secret := s.Token("admin", nil)
	cookie := s.signIn(secret, false)
	audited := len(s.audited())
	if page := s.see("/nodes/hep-source", cookie); page.status != 200 || has(page, "command") || has(page, "nothing-made") {
		t.Errorf("before the form: %d", page.status)
	}
	for name, x := range map[string]struct {
		address, command, file, says string
	}{
		"udp": {
			hep("name", "edge-proxy", "addresses", "192.0.2.10, 198.51.100.77/28", "id", "2001", "interface", "eth0", "server", "192.0.2.5:9064"),
			"sudo heplify -i eth0 -m SIPRTCP -hs 192.0.2.5:9064 -hi 2001 -nt udp -hp KEY", "9064", "travels readable",
		},
		"tcp": {
			hep("name", "p", "addresses", "2001:db8::1", "id", "7", "server", "[2001:db8::5]:9064", "transport", "tcp"),
			"sudo heplify -i any -m SIPRTCP -hs '[2001:db8::5]:9064' -hi 7 -nt tcp -hp KEY", "9064", "travels readable",
		},
		"tls": {
			hep("name", "p", "addresses", "192.0.2.10", "id", "7", "server", "collector.example.com:9065", "transport", "tls"),
			"sudo heplify -i any -m SIPRTCP -hs collector.example.com:9065 -hi 7 -nt tls -hp KEY", "9065", "internal CA",
		},
		"names with other characters": {
			hep("name", "p", "addresses", "192.0.2.10", "id", "7", "interface", "it's; $(x) 1", "server", "$(y):1"),
			`sudo heplify -i 'it'\''s; $(x) 1' -m SIPRTCP -hs '$(y):1' -hi 7 -nt udp -hp KEY`, "9064", "",
		},
		"without a key": {
			hep("name", "old-pbx", "addresses", "192.0.2.10", "id", "7", "server", "192.0.2.5:9064", "no_key", "1"),
			"sudo heplify -i any -m SIPRTCP -hs 192.0.2.5:9064 -hi 7 -nt udp", "9064", "accepts every packet",
		},
	} {
		page := s.see(x.address, cookie)
		if got := page.one("command"); page.status != 200 || got != x.command {
			t.Errorf("%s: %d %q, want %q", name, page.status, got, x.command)
		}
		if !strings.Contains(page.one("nothing-made"), "Nothing was created") || !strings.Contains(page.body, x.says) {
			t.Errorf("%s: the page does not say what it is", name)
		}
		// The lines are a configuration that the collector accepts.
		file := config.Config{HEP: s.Config().HEP}
		if err := yaml.Unmarshal([]byte(page.lines("config")), &file); err != nil {
			t.Fatalf("%s: %v in %s", name, err, page.lines("config"))
		}
		c := file.HEP
		all := *s.Config()
		all.HEP = c
		for _, err := range config.Check(&all, config.HostEnv(), 0) {
			if strings.Contains(err.Error(), "hep.") && !strings.Contains(err.Error(), "key_file") { // which is on another machine
				t.Errorf("%s: %v", name, err)
			}
		}
		one := c.Sources[len(c.Sources)-1]
		none := name == "without a key"
		if one.NoKey != none || (one.KeyFile == "/etc/aztarn/hep-"+one.Name+".key") == none || len(one.NodeIDs) != 1 || has(page, "key-file") == none {
			t.Errorf("%s: %+v", name, one)
		}
		if name == "udp" && !slices.Equal(one.Addresses, []string{"192.0.2.10/32", "198.51.100.64/28"}) {
			t.Errorf("addresses %q", one.Addresses)
		}
		if l := c.Listen; !strings.HasSuffix(l.UDP+l.TCP+l.TLS, ":"+x.file) || !strings.Contains(page.body, "systemctl restart") {
			t.Errorf("%s: listens %+v", name, l)
		}
	}
	for name, address := range map[string]string{
		"name": hep("name", "Proxy 1", "addresses", "192.0.2.10"), "no address": hep("name", "p"), "address": hep("name", "p", "addresses", "192.0.2.300"),
		"id": hep("name", "p", "addresses", "192.0.2.10", "id", "4294967296"), "server": hep("name", "p", "addresses", "192.0.2.10", "server", "x"),
		"transport": hep("name", "p", "addresses", "192.0.2.10", "transport", "sctp"), "interface": hep("name", "p", "addresses", "192.0.2.10", "interface", "a\nb"),
	} {
		if page := s.see(address, cookie); page.status != http.StatusBadRequest || has(page, "command") || !strings.Contains(page.one("why"), "AZ-1308") || !has(page, "hep-form") {
			t.Errorf("%s: %d", name, page.status)
		}
	}
	// The page has no field for a key, and it repeats none.
	page := s.see(hep("name", "p", "addresses", "192.0.2.10", "key", "0123456789abcdef"), cookie)
	if strings.Contains(page.body, "0123456789abcdef") {
		t.Errorf("the page repeats a key: %d", page.status)
	}
	if len(s.audited()) != audited || len(s.Config().HEP.Sources) != 0 {
		t.Error("something was created")
	}
}

// A listener that is turned on needs no line, and its port is the one of
// the command.
//
// Requirements: 005/FR-014
func TestHEPSourceWithAListener(t *testing.T) {
	free, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.LocalAddr().String()
	if err := free.Close(); err != nil {
		t.Fatal(err)
	}
	s := open(t, func(c *config.Config) {
		c.HEP.Listen.UDP = address
		c.HEP.Sources = []config.HEPSource{{Name: "old", Addresses: []string{"198.51.100.1/32"}, NoKey: true}}
	})
	_, secret := s.Token("admin", nil)
	page := s.see(hep("name", "p", "addresses", "192.0.2.10"), s.signIn(secret, false))
	if strings.Contains(page.one("config"), "listen") || !strings.Contains(page.body, "systemctl reload") || !strings.Contains(page.one("command"), " -hs "+address+" ") {
		t.Errorf("%q\n%q", page.one("config"), page.one("command"))
	}
}

// Requirements: 005/FR-014
func TestShell(t *testing.T) {
	if got := ui.Shell("a", "", "b c", "d'e", "$(f)", "g=h", "é"); got != `a '' 'b c' 'd'\''e' '$(f)' g=h 'é'` {
		t.Error(got)
	}
}
