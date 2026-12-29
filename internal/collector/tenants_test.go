// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Requirements: 008/FR-009, 008/FR-021
func TestTotalsOfATenant(t *testing.T) {
	t.Parallel()
	checkTenants(t, sqliteDB(t))
}

// checkTenants: the totals that somebody limited sees are those of the calls
// that they can list, also with a restart in between.
func checkTenants(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	const file = `{"format": 1, "version": 3, "trunks": [
		{"name": "acme-in", "matches": [{"network": "192.0.2.0/24"}]},
		{"name": "globex-in", "matches": [{"network": "203.0.113.0/24"}]},
		{"name": "carrier", "matches": [{"network": "198.51.100.0/24"}]}],
		"tenants": [{"name": "acme", "trunks": ["acme-in"]}, {"name": "globex", "trunks": ["globex-in"]}]}`
	if err := os.WriteFile(filepath.Join(cfg.State.Dir, state.FileDefinitions), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	const acme, globex, carrier, nobody = "192.0.2.10:5060", "203.0.113.10:5060", "198.51.100.20:5060", "[2001:db8::1]:5060"
	// Who called whom, and how often in each run.
	flows := []struct {
		from, to string
		calls    int
	}{{acme, carrier, 3}, {globex, carrier, 2}, {acme, globex, 1}, {nobody, carrier, 2}}
	n := 0
	play := func(rt *Runtime) {
		at := time.Now().Add(-time.Second)
		for _, f := range flows {
			for range f.calls {
				n++
				id := fmt.Sprintf("tenant-%d@example.com", n)
				for i, m := range []struct{ first, cseq, src, dst, tag string }{
					{"INVITE sip:5550002@example.org SIP/2.0", "INVITE", f.from, f.to, ""},
					{"SIP/2.0 486 Busy Here", "INVITE", f.to, f.from, ";tag=t"},
					{"ACK sip:5550002@example.org SIP/2.0", "ACK", f.from, f.to, ";tag=t"},
				} {
					raw := m.first + "\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-" + id + "\r\nFrom: <sip:5550001@example.com>;tag=f\r\nTo: <sip:5550002@example.org>" + m.tag +
						"\r\nCall-ID: " + id + "\r\nCSeq: 1 " + m.cseq + "\r\nContent-Length: 0\r\n\r\n"
					it, err := ingest.NewSIP(ingest.SourceAgent, "edge-a", at.Add(time.Duration(i)*time.Millisecond).UnixNano(), netip.MustParseAddrPort(m.src), netip.MustParseAddrPort(m.dst), agentv1.Transport_TRANSPORT_UDP, []byte(raw))
					if err == nil {
						err = rt.Router.Route(t.Context(), it)
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		eventually(t, "the calls stored", func() bool { return db.sum(t, "1", "call", "true") == n })
	}
	rt, _, stop := serve(t, cfg, path)
	play(rt)
	stop() // it writes the counts and the statistics
	rt, _, stop = serve(t, cfg, path)
	play(rt)
	stop()

	rt, _, _ = serve(t, cfg, path)
	type counted struct {
		Calls      []struct{}                        `json:"calls"`
		Points     []struct{ Count int }             `json:"points"`
		Cells      []struct{ Calls int }             `json:"cells"`
		Groups     []struct{ Trunk, Tenant *string } `json:"groups"`
		Counted    bool                              `json:"counted_twice"`
		Incomplete bool                              `json:"incomplete"`
	}
	for _, x := range []struct {
		name            string
		tenants, trunks []string
		calls           int // in both runs
		twice           int // that count again in the statistics
	}{
		{"everything", nil, nil, 16, 0},
		{"acme", []string{"acme"}, nil, 8, 0},
		{"globex", []string{"globex"}, nil, 6, 0},
		{"both", []string{"acme", "globex"}, nil, 12, 2},
		{"the carrier", nil, []string{"carrier"}, 14, 0},
		{"acme or the carrier", []string{"acme"}, []string{"carrier"}, 16, 6},
	} {
		ask := askerAs(t, rt, access.NewToken{Name: x.name, Permissions: []access.Permission{access.ViewCalls}, Tenants: x.tenants, Trunks: x.trunks})
		get := func(path string) (out counted) { ask(http.MethodGet, path, http.StatusOK, &out); return out }
		if got := len(get("/calls?last=2h&limit=100").Calls); got != x.calls {
			t.Errorf("%s: %d calls are listed, want %d", x.name, got, x.calls)
		}
		sum := 0
		minutes := get("/aggregates/calls?last=2h")
		for _, p := range minutes.Points {
			sum += p.Count
		}
		if sum != x.calls || minutes.Incomplete {
			t.Errorf("%s: the counts per minute have %d calls, want %d", x.name, sum, x.calls)
		}
		for _, step := range []string{"1m", "15m"} {
			sum = 0
			v := get("/quality?metric=ner&last=2h&step=" + step)
			for _, c := range v.Cells {
				sum += c.Calls
			}
			if sum != x.calls+x.twice || v.Counted != (x.twice > 0) {
				t.Errorf("%s by %s: the statistics have %d calls (twice: %v), want %d and %d again", x.name, step, sum, v.Counted, x.calls, x.twice)
			}
		}
		for _, g := range get("/quality?metric=ner&last=2h&by=trunk").Groups {
			if len(x.tenants) == 1 && x.trunks == nil && g.Trunk != nil && *g.Trunk != x.name+"-in" && *g.Trunk != "none" {
				t.Errorf("%s has the name of %s", x.name, *g.Trunk)
			}
		}
	}
	ask := asker(t, rt)
	var by counted
	ask(http.MethodGet, "/quality?metric=ner&last=2h&step=15m&by=tenant", http.StatusOK, &by)
	if len(by.Groups) != 2 || *by.Groups[0].Tenant != "acme" || *by.Groups[1].Tenant != "globex" {
		t.Errorf("by tenant: %+v", by.Groups)
	}
}
