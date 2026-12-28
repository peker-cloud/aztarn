// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// quality does not import assembly, so it names the reasons again: calls that
// the collector ended by itself are no attempts, and those of a caller are.
//
// Requirements: 006/FR-006
func TestUnfinishedCallsAreNoAttempts(t *testing.T) {
	for reason, want := range map[string]int64{assembly.CloseShutdown: 0, assembly.CloseEvicted: 0, assembly.CloseBye: 1} {
		v := quality.Of(&writeq.CallRecord{CloseReason: reason, FirstAt: time.Now()})
		if v.Counts[quality.Calls] != 1 || v.Counts[quality.Attempts] != want {
			t.Errorf("%s: %+v", reason, v.Counts)
		}
	}
}

// Requirements: 006/FR-020
func TestFoldedCombinationsAreTold(t *testing.T) {
	cfg, path := testConfig(t, "")
	cfg.Limits.QualityKeys = 2
	clk := clock.NewFake(time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC))
	rt, err := New(cfg, path, &syncBuf{}, clk)
	if err != nil {
		t.Fatal(err)
	}
	many := func() {
		for i := range 40 {
			rt.Quality.Call(&writeq.CallRecord{CloseReason: "bye", FirstAt: clk.Now(), CountNode: new("edge-a"), Trunk: new(string(rune('a' + i)))})
		}
	}
	many()
	many()
	if l := eventsOf(rt, observe.EventQualityFolded); len(l) != 1 || l[0].Threshold != 2 || l[0].Value <= 2 {
		t.Errorf("events %+v", l)
	}
	clk.Advance(repeatFoldedEvent)
	many()
	if l := eventsOf(rt, observe.EventQualityFolded); len(l) != 2 {
		t.Errorf("an hour later: %+v", l)
	}
}

// Of the calls that analysisAnswers plays.
var private = []string{"5550117", "5550142", "loop@example.com", "Example Phone"}

// analysisAnswers runs a collector with two trunks and a call that has a
// finding, starts it again, and returns what its API tells. Without the
// identities of calls and the time that it took, they do not depend on the
// run.
func analysisAnswers(t *testing.T, db *testDB, at time.Time) (answers map[string]string, rt *Runtime, logs *syncBuf) {
	t.Helper()
	cfg, path := db.config(t)
	const file = `{"format": 1, "version": 3, "profile": "strict", "trunks": [
		{"name": "customer", "label": "Customer", "matches": [{"network": "192.0.2.0/24"}]},
		{"name": "carrier", "label": "Carrier", "matches": [{"network": "198.51.100.20"}]}],
		"destinations": [{"name": "local", "prefixes": ["555"]}]}`
	if err := os.WriteFile(filepath.Join(cfg.State.Dir, state.FileDefinitions), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	rt, _, stop := serve(t, cfg, path)
	const a, b = "192.0.2.10:5060", "198.51.100.20:5060"
	send := func(ms int, src, dst, first, cseq, tag string) {
		t.Helper()
		raw := first + "\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-" + strings.ReplaceAll(cseq, " ", "") +
			"\r\nFrom: \"Example Phone\" <sip:5550117@example.com>;tag=f\r\nTo: <sip:5550142@example.org>" + tag + "\r\nCall-ID: loop@example.com\r\nCSeq: " + cseq + "\r\nContent-Length: 0\r\n\r\n"
		it, err := ingest.NewSIP(ingest.SourceAgent, "edge-a", at.Add(time.Duration(ms)*time.Millisecond).UnixNano(), netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst), agentv1.Transport_TRANSPORT_UDP, []byte(raw))
		if err == nil {
			err = rt.Router.Route(t.Context(), it)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range 4 {
		n, status := strconv.Itoa(i+1), "SIP/2.0 407 Proxy Authentication Required"
		if i == 3 {
			status = "SIP/2.0 503 Service Unavailable"
		}
		send(100*i, a, b, "INVITE sip:5550142@example.org SIP/2.0", n+" INVITE", "")
		send(100*i+20, b, a, status, n+" INVITE", ";tag=t"+n)
		send(100*i+40, a, b, "ACK sip:5550142@example.org SIP/2.0", n+" ACK", ";tag=t"+n)
	}
	eventually(t, "the call stored", func() bool { return db.sum(t, "1", "call", "true") == 1 })
	stop()

	rt, logs, _ = serve(t, cfg, path) // with the definitions and what it stored
	ask := asker(t, rt)
	hours := "from=" + at.Add(-time.Hour).UTC().Format(time.RFC3339) + "&to=" + at.Add(time.Hour).UTC().Format(time.RFC3339)
	answers = map[string]string{}
	var uuid string
	get := func(path string) string {
		var v any
		ask(http.MethodGet, path, http.StatusOK, &v)
		text, err := json.MarshalIndent(v, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	list := get("/findings?" + hours)
	if m := regexp.MustCompile(`"call_uuid": "([0-9a-f-]{36})"`).FindStringSubmatch(list); m != nil {
		uuid = m[1]
	} else {
		t.Fatalf("no call with findings: %s", list)
	}
	answers["findings"] = list
	for name, path := range map[string]string{
		"analysis": "/calls/" + uuid + "/analysis", "trunks": "/trunks", "rules": "/rules", "definitions": "/definitions",
		"quality": "/quality?by=trunk&" + hours, "destinations": "/quality?by=destination&" + hours, "breakdown": "/quality/breakdown?" + hours,
	} {
		answers[name] = get(path)
	}
	for name, a := range answers {
		answers[name] = regexp.MustCompile(`"took_ms": \d+`).ReplaceAllString(strings.ReplaceAll(a, uuid, "UUID"), "")
	}
	for name, part := range map[string]string{"analysis": "sip.auth-loop", "breakdown": "sip.auth-loop", "quality": `"carrier"`, "destinations": `"local"`} {
		if !strings.Contains(answers[name], part) {
			t.Errorf("%s without %s: %s", name, part, answers[name])
		}
	}
	return answers, rt, logs
}

// A finding is stored, shown and counted. Nobody is told to do anything, and
// neither the log nor the metrics have what the call says.
//
// Requirements: 006/FR-017, 006/FR-040
func TestFindingStartsNothing(t *testing.T) {
	_, rt, logs := analysisAnswers(t, sqliteDB(t), time.Now().Add(-2*time.Minute))
	resp, err := http.Get("http://" + rt.Observe.Addr().String() + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), "collector_analysis_seconds") {
		t.Error("no metrics of the analysis")
	}
	for where, s := range map[string]string{"log": logs.String(), "metrics": string(text)} {
		for _, p := range private {
			if strings.Contains(s, p) {
				t.Errorf("%s has %q", where, p)
			}
		}
		if strings.Contains(s, "sip.auth-loop") && where != "metrics" {
			t.Errorf("%s tells of the finding: %s", where, s)
		}
	}
	for _, e := range rt.Events.Recent(0) {
		if strings.Contains(e.Subject+e.Detail, "sip.auth-loop") {
			t.Errorf("event %+v", e)
		}
	}
}
