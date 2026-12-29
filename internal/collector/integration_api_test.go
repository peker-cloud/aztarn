// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/testkit/openapi"
)

// guide is a page of the documentation: its blocks of code in order, with
// the heading that they are under.
type guide []codeBlock

type codeBlock struct{ section, lang, text string }

func readGuide(t *testing.T, lang, page string) guide {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", lang, filepath.FromSlash(page)))
	if err != nil {
		t.Fatal(err)
	}
	var g guide
	section, in := "", false
	for line := range strings.Lines(string(b)) {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "```"):
			if in = !in; in {
				g = append(g, codeBlock{section: section, lang: trimmed[3:]})
			}
		case in:
			g[len(g)-1].text += trimmed + "\n"
		case strings.HasPrefix(line, "#"):
			section = strings.TrimSpace(strings.TrimLeft(line, "#"))
		}
	}
	if len(g) == 0 {
		t.Fatalf("%s has no examples", page)
	}
	return g
}

// guides returns a page in English, after checking that the Spanish one has
// the same examples.
func guides(t *testing.T, page string) guide {
	t.Helper()
	en, es := readGuide(t, "en", page), readGuide(t, "es", page)
	same := func(a, b codeBlock) bool { return a.lang == b.lang && a.text == b.text }
	if !slices.EqualFunc(en, es, same) {
		t.Errorf("%s: the examples in Spanish differ", page)
	}
	return en
}

// apiRig is a collector with the API on its default address, some calls,
// and the commands of the guides.
type apiRig struct {
	rt       *Runtime
	logs     *syncBuf
	bin      string // directory with sudo and aztarn
	state    string
	document *openapi.Document
	secrets  []string // tokens of the run
}

func newAPIRig(t *testing.T, change ...func(*config.Config)) *apiRig {
	t.Helper()
	cfg, path := standaloneConfig(t, filepath.Join(t.TempDir(), "data"))
	cfg.API.Listen = "127.0.0.1:9063" // of the guides; the test has its own network
	cfg.Log.Level = "debug"
	cfg.NonInvite.StoreFull = true
	for _, c := range change {
		c(cfg)
	}
	r := &apiRig{bin: t.TempDir(), state: cfg.State.Dir}
	r.rt, r.logs, _ = serve(t, cfg, path)
	t.Cleanup(func() {
		if t.Failed() {
			l := r.logs.String()
			t.Logf("log of the collector, its end:\n%s", l[max(0, len(l)-4000):])
		}
	})
	for name, text := range map[string]string{
		"sudo":   "#!/bin/sh\nexec \"$@\"\n",
		"aztarn": fmt.Sprintf("#!/bin/sh\n%s=1 exec '%s' \"$@\" --socket '%s'\n", commandChildEnv, os.Args[0], cfg.Admin.Socket),
	} {
		if err := os.WriteFile(filepath.Join(r.bin, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if r.document, err = openapi.Parse(api.Document()); err != nil {
		t.Fatal(err)
	}
	return r
}

// bash runs a script as a reader of the guides would, who pastes the token.
func (r *apiRig) bash(t *testing.T, token, script string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "bash", "-c", "set -e\n"+script)
	cmd.Dir = r.bin
	cmd.Env = append(os.Environ(), "PATH="+r.bin+":"+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader(token + "\n")
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s\n%v\n%s%s", script, err, out, errOut.String())
	}
	return string(out)
}

var shownToken = regexp.MustCompile(`(?m)^  (\S+)$`)

// token creates a token with a command of the guides.
func (r *apiRig) token(t *testing.T, line string) string {
	t.Helper()
	out := r.bash(t, "", line)
	m := shownToken.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no token in:\n%s", out)
	}
	r.secrets = append(r.secrets, m[1])
	return m[1]
}

// ask returns the status and the answer, which must follow the document.
func (r *apiRig) ask(t *testing.T, token, path string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+r.rt.API.Addr().String()+api.Base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.document.Check(http.MethodGet, path, resp.StatusCode, b); err != nil {
		t.Error(err)
	}
	return resp.StatusCode, b
}

// message is a SIP message at a time.
type message struct {
	at           time.Time
	back         bool // from the second address to the first
	first, extra string
	cseq         string
	tag          string // of To
}

const (
	caller = "1155550100"
	callee = "1155550142"
	agent  = "Example PBX"
)

func route(rt *Runtime, kind ingest.Source, id, from, to string, msgs ...message) error {
	a, b := netip.MustParseAddrPort("192.0.2.10:5060"), netip.MustParseAddrPort("198.51.100.20:5060")
	for _, m := range msgs {
		src, dst := a, b
		if m.back {
			src, dst = b, a
		}
		if m.tag != "" {
			m.tag = ";tag=" + m.tag
		}
		raw := m.first + "\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-" + id + strings.ReplaceAll(m.cseq, " ", "") +
			"\r\nFrom: <sip:" + from + "@example.com>;tag=f\r\nTo: <sip:" + to + "@example.org>" + m.tag +
			"\r\nCall-ID: " + id + "\r\nCSeq: " + m.cseq + "\r\n" + m.extra + "Content-Length: 0\r\n\r\n"
		it, err := ingest.NewSIP(kind, "edge-a", m.at.UnixNano(), src, dst, agentv1.Transport_TRANSPORT_UDP, []byte(raw))
		if err == nil {
			err = rt.Router.Route(context.Background(), it)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// refused is a call that ends at once with a code.
func refused(rt *Runtime, at time.Time, id, from, to, status string) error {
	uri := " sip:" + to + "@example.org SIP/2.0"
	return route(rt, ingest.SourceAgent, id, from, to,
		message{at: at, first: "INVITE" + uri, cseq: "1 INVITE", extra: "User-Agent: " + agent + "\r\n"},
		message{at: at.Add(20 * time.Millisecond), back: true, first: "SIP/2.0 " + status, cseq: "1 INVITE", tag: "t"},
		message{at: at.Add(40 * time.Millisecond), first: "ACK" + uri, cseq: "1 ACK", tag: "t"})
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// stored counts the calls that a list has; none while one is in progress.
func (r *apiRig) stored(t *testing.T, token string) int {
	var found api.Calls
	_, b := r.ask(t, token, "/calls")
	must(t, json.Unmarshal(b, &found))
	for _, c := range found.Calls {
		var d api.CallDetail
		_, b := r.ask(t, token, "/calls/"+c.CallUUID+"?raw=false")
		must(t, json.Unmarshal(b, &d))
		if d.State != "stored" {
			return 0
		}
	}
	return len(found.Calls)
}

// calls sends the calls that the guides find, and waits until they are
// stored.
func (r *apiRig) calls(t *testing.T, token string) {
	t.Helper()
	at := time.Now().Add(-20 * time.Second)
	uri := " sip:" + callee + "@example.org SIP/2.0"
	// One call from before the trunk of the guide was defined.
	must(t, refused(r.rt, at.Add(10*time.Second), "third@example.com", callee, "1155550199", "503 Service Unavailable"))
	eventually(t, "the call without a trunk is stored", func() bool { return r.stored(t, token) == 1 })
	d := r.rt.Definitions.Current().Document().Clone()
	d.Trunks = []definitions.Trunk{{Name: "carrier-a", Matches: []definitions.Match{{Network: "198.51.100.0/24"}}}}
	d.Tenants = []definitions.Tenant{{Name: "acme", Trunks: []string{"carrier-a"}}}
	d.Destinations = []definitions.Destination{{Name: "mobile", Prefixes: []string{callee[:6]}}}
	_, err := r.rt.Definitions.Change(d.Version, "root", d, func(_, _ *definitions.Document) error { return nil })
	must(t, err)
	must(t, route(r.rt, ingest.SourceAgent, "first@example.com", caller, callee,
		message{at: at, first: "INVITE" + uri, cseq: "1 INVITE", extra: "User-Agent: " + agent + "\r\n"},
		message{at: at.Add(4 * time.Second), back: true, first: "SIP/2.0 180 Ringing", cseq: "1 INVITE", tag: "t"},
		message{at: at.Add(5 * time.Second), back: true, first: "SIP/2.0 200 OK", cseq: "1 INVITE", tag: "t"},
		message{at: at.Add(5100 * time.Millisecond), first: "ACK" + uri, cseq: "1 ACK", tag: "t"},
		message{at: at.Add(8 * time.Second), first: "BYE" + uri, cseq: "2 BYE", tag: "t"},
		message{at: at.Add(8100 * time.Millisecond), back: true, first: "SIP/2.0 200 OK", cseq: "2 BYE", tag: "t"}))
	must(t, refused(r.rt, at.Add(9*time.Second), "second@example.com", caller, callee, "486 Busy Here"))
	// Agents count requests outside calls; those of HEP sources are stored.
	must(t, route(r.rt, ingest.SourceHEP, "register@example.com", caller, caller,
		message{at: at, first: "REGISTER sip:example.org SIP/2.0", cseq: "1 REGISTER"},
		message{at: at.Add(20 * time.Millisecond), back: true, first: "SIP/2.0 403 Forbidden", cseq: "1 REGISTER", tag: "t"}))
	eventually(t, "every call is stored", func() bool { return r.stored(t, token) == 3 })
	eventually(t, "the registration is stored", func() bool {
		_, b := r.ask(t, token, "/transactions?q=method:REGISTER")
		return strings.Contains(string(b), caller)
	})
	// The counts wait for the end of their minute.
	r.rt.Aggregates.FlushAll(time.Now())
	eventually(t, "the counts are stored", func() bool { return r.rt.Queue.Len() == 0 })
}

// hasFields tells which part of an example an answer lacks: every field of
// the example must be in it, down to the first element of each list.
func hasFields(example, answer any, at string) error {
	switch e := example.(type) {
	case map[string]any:
		a, ok := answer.(map[string]any)
		if !ok {
			return fmt.Errorf("%s is %v", at, answer)
		}
		for k, v := range e {
			have, ok := a[k]
			if !ok {
				return fmt.Errorf("%s has no %s", at, k)
			}
			if err := hasFields(v, have, at+"."+k); err != nil {
				return err
			}
		}
	case []any:
		a, ok := answer.([]any)
		if !ok || len(a) == 0 && len(e) > 0 {
			return fmt.Errorf("%s is %v", at, answer)
		}
		if len(e) > 0 {
			var err error
			for _, x := range a { // one of them is like the first of the example
				if err = hasFields(e[0], x, at+"[]"); err == nil {
					return nil
				}
			}
			return err
		}
	}
	return nil
}

// hasEvent looks for an event of an example in a stream.
func hasEvent(example, stream string) error {
	name, data, _ := strings.Cut(example, "\n")
	var want any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &want); err != nil {
		return err
	}
	_, after, ok := strings.Cut(stream, name+"\ndata: ")
	if !ok {
		return fmt.Errorf("no %s", name)
	}
	line, _, _ := strings.Cut(after, "\n")
	var got any
	if err := json.Unmarshal([]byte(line), &got); err != nil {
		return err
	}
	return hasFields(want, got, name)
}

// The API of a running collector does what its guides say: every command
// and every query of them is run as written. While calls arrive, searches
// neither delay nor lose them. A revoked token stops at once. What was
// searched, the numbers and the tokens are in no log and no metric.
//
// Requirements: 004/FR-010, 004/FR-031, 004/FR-034, 004/FR-035, 004/FR-036
func TestAPIGuides(t *testing.T) {
	r := newAPIRig(t)
	page := guides(t, "integrations/api-guide.md")
	var setup, create string
	for _, b := range page {
		if strings.Contains(b.text, "api-token create") {
			create = b.text
		}
		if strings.Contains(b.text, "api() {") {
			setup = b.text
		}
	}
	token := r.token(t, create)
	every := r.token(t, "aztarn collector api-token create --name every --permission calls.view --permission calls.view_raw --permission nodes.manage --permission settings.manage")
	r.calls(t, token)

	t.Run("api guide", func(t *testing.T) { r.apiGuide(t, page, setup, token, every) })
	t.Run("search language", func(t *testing.T) { r.searchGuide(t, token) })
	t.Run("tokens", func(t *testing.T) { r.tokenGuide(t) })
	t.Run("while calls arrive", func(t *testing.T) { r.searchWhileCallsArrive(t, token) })
	t.Run("saved searches", func(t *testing.T) { r.savedGuide(t, token, setup) })
	t.Run("deep search", func(t *testing.T) { r.deepGuide(t, setup) })
	t.Run("nothing shown", func(t *testing.T) { r.nothingShown(t) })
}

func (r *apiRig) apiGuide(t *testing.T, page guide, setup, token, every string) {
	var found api.Calls
	_, b := r.ask(t, token, "/calls?limit=2")
	must(t, json.Unmarshal(b, &found))
	if len(found.Calls) != 2 || found.Next == nil {
		t.Fatalf("%s", b)
	}
	// A cursor belongs to its query and range, so NEXT is the one of the
	// command before.
	replace := map[string]string{"CALL_UUID": found.Calls[0].CallUUID}
	var last any
	streamed := ""
	commands := 0
	uri := " sip:" + callee + "@example.org SIP/2.0"
	must(t, route(r.rt, ingest.SourceAgent, "live@example.com", caller, callee,
		message{at: time.Now(), first: "INVITE" + uri, cseq: "1 INVITE"},
		message{at: time.Now(), back: true, first: "SIP/2.0 200 OK", cseq: "1 INVITE", tag: "t"}))
	eventually(t, "the live call is answered", func() bool {
		_, b := r.ask(t, token, "/live/calls?q=state:confirmed")
		return strings.Contains(string(b), "live@example.com")
	})
	for _, block := range page {
		if block.lang == "json" {
			var example any
			must(t, json.Unmarshal([]byte(block.text), &example))
			if err := hasFields(example, last, "answer"); err != nil {
				t.Errorf("%s: %v\n%s", block.section, err, block.text)
			}
			continue
		}
		if block.lang == "text" && strings.HasPrefix(block.text, "event: ") {
			for ev := range strings.SplitSeq(strings.TrimSpace(block.text), "\n\n") {
				if err := hasEvent(ev, streamed); err != nil {
					t.Errorf("%s: %v\n%s", block.section, err, streamed)
				}
			}
			continue
		}
		if block.lang != "bash" || block.text == setup || strings.Contains(block.text, "api-token create") {
			continue
		}
		for line := range strings.Lines(block.text) {
			commands++
			for k, v := range replace {
				line = strings.ReplaceAll(line, k, v)
			}
			with := token
			if block.section == "Nodes and collector" {
				with = every
			}
			if strings.Contains(line, "/live/events") { // it goes on until it is stopped
				streamed = r.bash(t, with, setup+strings.TrimSpace(line)+" --max-time 2 2>/dev/null || [ $? = 28 ]\n")
				continue
			}
			out := r.bash(t, with, setup+line)
			if strings.Contains(line, "-o aztarn-openapi.json") {
				b, err := os.ReadFile(filepath.Join(r.bin, "aztarn-openapi.json"))
				if err != nil || string(b) != string(api.Document()) {
					t.Errorf("%s: %v, %d bytes", line, err, len(b))
				}
				continue
			}
			last = nil
			if err := json.Unmarshal([]byte(out), &last); err != nil {
				t.Fatalf("%s: %v\n%s", line, err, out)
			}
			a := last.(map[string]any)
			if _, failed := a["error"]; failed != (block.section == "Errors") {
				t.Errorf("%s\n%s", line, out)
			}
			if next, ok := a["next"].(string); ok {
				replace["NEXT"] = next
			}
			if e, ok := a["token"].(string); ok {
				r.secrets = append(r.secrets, e)
			}
		}
	}
	if commands < 15 {
		t.Errorf("%d commands were run", commands)
	}
}

func (r *apiRig) searchGuide(t *testing.T, token string) {
	page := guides(t, "user-guide/search.md")
	ask := func(q string) (int, []byte) {
		path := "/calls"
		if strings.Contains(q, "method:") {
			path = "/transactions"
		}
		return r.ask(t, token, path+"?last=1h&q="+url.QueryEscape(q))
	}
	queries := 0
	for _, b := range page {
		if b.lang != "text" { // the commands of savedGuide
			continue
		}
		for q := range strings.Lines(b.text) {
			q = strings.TrimSpace(q)
			queries++
			time.Sleep(50 * time.Millisecond) //aztarn:allow-sleep stays under the rate of a token
			if status, b := ask(q); status != http.StatusOK {
				t.Errorf("%s: %d %s", q, status, b)
			}
		}
	}
	if queries < 20 {
		t.Errorf("%d queries were run", queries)
	}

	// The tables: the first has queries that find a call, the last has
	// queries that are not valid.
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "en", "user-guide", "search.md"))
	must(t, err)
	_, text, _ := strings.Cut(string(b), "## Start here")
	first, text, _ := strings.Cut(text, "\n## ")
	_, invalid, _ := strings.Cut(text, "## When a query is not valid")
	for _, m := range regexp.MustCompile("(?m)^\\| [^`]+ \\| `(.+)` \\|$").FindAllStringSubmatch(first, -1) {
		queries--
		var found api.Calls
		status, b := ask(m[1])
		if json.Unmarshal(b, &found) != nil || status != http.StatusOK || len(found.Calls) == 0 {
			t.Errorf("%s: %d %s", m[1], status, b)
		}
	}
	wrong := regexp.MustCompile("(?m)^\\| `([^`]+)`").FindAllStringSubmatch(invalid, -1)
	if len(wrong) != 4 {
		t.Errorf("%d queries that are not valid", len(wrong))
	}
	for _, m := range wrong {
		status, b := r.ask(t, token, "/calls?q="+url.QueryEscape(m[1]))
		var e api.Error
		if json.Unmarshal(b, &e) != nil || status != http.StatusBadRequest || e.Error.Details == nil {
			t.Errorf("%s: %d %s", m[1], status, b)
		}
	}
}

// savedGuide runs the commands about saved searches of the guide of the
// search language.
func (r *apiRig) savedGuide(t *testing.T, token, setup string) {
	id, commands := "", 0
	var last any
	for _, block := range guides(t, "user-guide/search.md") {
		switch block.lang {
		case "json":
			var example any
			must(t, json.Unmarshal([]byte(block.text), &example))
			if err := hasFields(example, last, "answer"); err != nil {
				t.Errorf("%s: %v\n%v", block.section, err, last)
			}
		case "bash":
			for line := range strings.Lines(block.text) {
				commands++
				out := r.bash(t, token, setup+strings.ReplaceAll(line, "SAVED_ID", id))
				last = nil
				must(t, json.Unmarshal([]byte(out), &last))
				a := last.(map[string]any)
				if a["error"] != nil {
					t.Errorf("%s\n%s", line, out)
				}
				if x, ok := a["id"].(string); ok {
					id = x
				}
				if calls, ok := a["calls"].([]any); ok && len(calls) == 0 {
					t.Errorf("%s finds no call", line)
				}
			}
		}
	}
	if commands != 5 {
		t.Errorf("%d commands were run", commands)
	}
	_, b := r.ask(t, token, "/saved-searches")
	if strings.Contains(string(b), id) {
		t.Errorf("the search was not deleted: %s", b)
	}
}

// deepGuide runs the commands of the guide of deep searches: each search
// finds the call that it describes.
func (r *apiRig) deepGuide(t *testing.T, setup string) {
	uri := " sip:" + callee + "@example.org SIP/2.0"
	at := time.Now().Add(-2 * time.Second)
	must(t, route(r.rt, ingest.SourceAgent, "campaign@example.com", caller, callee,
		message{at: at, first: "INVITE" + uri, cseq: "1 INVITE", extra: "X-Campaign: 7731\r\n"},
		message{at: at.Add(20 * time.Millisecond), back: true, first: "SIP/2.0 486 Busy Here", cseq: "1 INVITE", tag: "t", extra: "X-Campaign: 7731\r\n"},
		message{at: at.Add(40 * time.Millisecond), first: "ACK" + uri, cseq: "1 ACK", tag: "t"}))
	page := guides(t, "user-guide/deep-search.md")
	token, id := "", ""
	var last any
	ended := func() (j api.DeepSearch) {
		eventually(t, "the deep search ends", func() bool {
			time.Sleep(100 * time.Millisecond) //aztarn:allow-sleep stays under the rate of a token
			_, b := r.ask(t, token, "/deep-searches/"+id)
			must(t, json.Unmarshal(b, &j))
			return j.EndedAt != nil
		})
		return j
	}
	started := 0
	for _, block := range page {
		if block.lang == "json" {
			var example any
			must(t, json.Unmarshal([]byte(block.text), &example))
			if err := hasFields(example, last, "answer"); err != nil {
				t.Errorf("%s: %v\n%v", block.section, err, last)
			}
			continue
		}
		for line := range strings.Lines(block.text) {
			if strings.Contains(line, "api-token create") {
				token = r.token(t, line)
				eventually(t, "the call is stored", func() bool {
					time.Sleep(100 * time.Millisecond) //aztarn:allow-sleep stays under the rate of a token
					var found api.Calls
					var d api.CallDetail
					_, b := r.ask(t, token, "/calls?q=callid:campaign@example.com")
					must(t, json.Unmarshal(b, &found))
					if len(found.Calls) == 1 {
						_, b = r.ask(t, token, "/calls/"+found.Calls[0].CallUUID+"?raw=false")
						must(t, json.Unmarshal(b, &d))
					}
					return d.State == "stored"
				})
				continue
			}
			out := r.bash(t, token, setup+strings.ReplaceAll(line, "JOB_ID", id))
			last = nil
			if err := json.Unmarshal([]byte(out), &last); err != nil {
				t.Fatalf("%s: %v\n%s", line, err, out)
			}
			if a := last.(map[string]any); strings.Contains(line, " -d ") {
				started++
				if id, _ = a["id"].(string); id == "" {
					t.Fatalf("%s\n%s", line, out)
				}
				if j := ended(); j.State != "finished" || j.Matches == 0 || len(j.Skipped) > 0 {
					t.Errorf("%s\n%+v", line, j)
				}
			}
		}
	}
	if started != 4 {
		t.Errorf("%d deep searches were started", started)
	}
	if n := r.rt.StatusView().API.DeepSearches["finished"]; n != started {
		t.Errorf("the status has %d deep searches", n)
	}
}

func (r *apiRig) tokenGuide(t *testing.T) {
	var limited, id string
	// A token works when its owner has finished the setup of the account.
	ana, _, err := r.rt.Accounts.CreateUser(t.Context(), accounts.By{Actor: state.Actor{User: "root"}},
		accounts.UserValues{Name: "ana", Roles: []string{accounts.RoleOperator}}, func(accounts.Changed) error { return nil })
	must(t, err)
	must(t, r.rt.Accounts.ChoosePassword(t.Context(), ana.ID, "a long phrase of ana", nil))
	for _, block := range guides(t, "administration/sso-and-tokens.md") {
		// The rest of the page prepares single sign-on, which tools/sso-lab
		// checks.
		if !strings.Contains(block.text, "api-token") {
			continue
		}
		for line := range strings.Lines(block.text) {
			line = strings.ReplaceAll(line, "/var/lib/aztarn/collector", r.state)
			switch {
			case strings.Contains(line, "create"):
				limited = r.token(t, line)
			case strings.Contains(line, "TOKEN_ID"):
				if id == "" {
					id = r.used(t, limited)
				}
				out := r.bash(t, "", strings.ReplaceAll(line, "TOKEN_ID", id))
				if !strings.Contains(out, id) {
					t.Errorf("%s\n%s", line, out)
				}
				// Renewed or revoked: refused from the next request on. With
				// other permissions or an owner it goes on.
				want := http.StatusUnauthorized
				if strings.Contains(line, "set-permissions") || strings.Contains(line, "set-owner") {
					want = http.StatusOK
				}
				if status, b := r.ask(t, limited, "/calls"); status != want {
					t.Errorf("%d %s", status, b)
				}
			default:
				if out := r.bash(t, "", line); !strings.Contains(out, "support-tool") {
					t.Errorf("%s\n%s", line, out)
				}
			}
		}
	}
	if id == "" {
		t.Error("the page revokes no token")
	}
}

// used searches with a token and returns its ID.
func (r *apiRig) used(t *testing.T, token string) string {
	t.Helper()
	status, b := r.ask(t, token, "/calls?q=to:*0142")
	var found api.Calls
	if json.Unmarshal(b, &found) != nil || status != http.StatusOK || len(found.Calls) != 2 {
		t.Fatalf("%d %s", status, b)
	}
	who, ok := r.rt.APITokens.Authenticate(token)
	if !ok {
		t.Fatal("not valid")
	}
	return who.ID
}

// found counts the calls of the last day that match, page by page.
func (r *apiRig) found(t *testing.T, token, q string) (n int) {
	t.Helper()
	first := "/calls?limit=500&last=24h&q=" + url.QueryEscape(q)
	for path := first; ; {
		var page api.Calls
		_, b := r.ask(t, token, path)
		must(t, json.Unmarshal(b, &page))
		n += len(page.Calls)
		if page.Next == nil {
			return n
		}
		path = first + "&cursor=" + url.QueryEscape(*page.Next)
	}
}

func (r *apiRig) searchWhileCallsArrive(t *testing.T, token string) {
	const calls, lasts = 1000, 5 * time.Second
	var before api.Calls
	_, b := r.ask(t, token, "/calls?limit=500")
	must(t, json.Unmarshal(b, &before))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	searches := make([]int, 2)
	for i, q := range []string{"ua:" + url.QueryEscape(`"no such phone"`), "to:*0142"} {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(120 * time.Millisecond):
				}
				start := time.Now()
				if status, b := r.ask(t, token, "/calls?limit=500&last=24h&q="+q); status != http.StatusOK {
					t.Errorf("%s: %d %s", q, status, b)
				}
				if d := time.Since(start); d > r.rt.Config().Search.Timeout.D()+time.Second {
					t.Errorf("a search took %s", d)
				}
				searches[i]++
			}
		})
	}
	var slowest time.Duration
	fill := 0.0
	start := time.Now()
	for i := range calls {
		if wait := time.Until(start.Add(lasts * time.Duration(i) / calls)); wait > 0 {
			time.Sleep(wait) //aztarn:allow-sleep calls arrive at a rate
		}
		at := time.Now()
		if err := refused(r.rt, at, fmt.Sprintf("load-%d@example.com", i), caller, callee, "486 Busy Here"); err != nil {
			t.Error(err)
			break
		}
		slowest = max(slowest, time.Since(at))
		fill = max(fill, r.rt.Queue.Fill())
	}
	close(stop)
	wg.Wait()
	if searches[0] < 10 || searches[1] < 10 {
		t.Errorf("searches: %v", searches)
	}
	if slowest > time.Second || fill > 0.1 {
		t.Errorf("a call waited %s to enter, and the write queue reached %.1f %%", slowest, 100*fill)
	}
	eventually(t, "every call is stored", func() bool {
		time.Sleep(200 * time.Millisecond) //aztarn:allow-sleep stays under the rate of a token
		return r.rt.Queue.Len() == 0 && r.found(t, token, "code:486") == calls+1
	})
	for line := range strings.Lines(r.metrics(t)) {
		if strings.HasPrefix(line, "collector_drops_total") && !strings.HasSuffix(line, " 0\n") {
			t.Errorf("%s", line)
		}
	}
	t.Logf("%d calls, %v searches, slowest entry %s, write queue %.2f %%", calls, searches, slowest, 100*fill)
}

func (r *apiRig) metrics(t *testing.T) string {
	t.Helper()
	resp, err := http.Get("http://" + r.rt.Observe.Addr().String() + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (r *apiRig) nothingShown(t *testing.T) {
	shown := map[string]string{"log": r.logs.String(), "metrics": r.metrics(t)}
	if !r.rt.Log.Enabled(t.Context(), slog.LevelDebug) || !strings.Contains(shown["metrics"], "collector_api_requests_total") {
		t.Fatal("the log is not at its lowest level, or the metrics of the API are missing")
	}
	for name, v := range map[string]any{"status": r.rt.StatusView(), "diagnostic bundle": r.rt.DiagView(), "events": r.rt.Events.Recent(200)} {
		b, err := json.Marshal(v)
		must(t, err)
		shown[name] = string(b)
	}
	// Queries also as they are in a URL. Digits alone could be part of a time.
	values := []string{caller, callee, "1155550199", "*0142", "2A0142", agent, "Example+PBX", "Example%20PBX", "no such phone", "no+such+phone", "X-Campaign", "campaign: 77", "example.com", "192.0.2.10"}
	for _, s := range r.secrets {
		values = append(values, s, s[len(s)-20:])
	}
	for where, text := range shown {
		for _, v := range values {
			if i := strings.Index(text, v); i >= 0 {
				t.Errorf("%s has %q: …%s…", where, v, text[max(0, i-150):min(len(text), i+100)])
			}
		}
	}
	if len(r.secrets) < 5 {
		t.Errorf("%d tokens were looked for", len(r.secrets))
	}
}
