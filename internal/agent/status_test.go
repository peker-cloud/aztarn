// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
)

// The snapshot takes its caps from the configuration, its counters from
// the metrics and leaves what is not known yet as null.
//
// Requirements: 001/FR-025
func TestRuntimeStatus(t *testing.T) {
	cfg := config.Defaults()
	cfg.Collector.Addresses = []string{"192.0.2.1:4433"}
	cfg.Instructions.Capture.Enabled = true
	cfg.Enrollment.Token = "dG9rZW4tc2VjcmV0"
	cfg.HEP.Destinations = []config.HEPDestination{{Name: "migration", Address: "192.0.2.10:9060", Transport: "udp", Password: "hep-secret"}}
	reg := metrics.New()
	start := time.Unix(1_800_000_000, 0)
	now := start
	rt, err := NewRuntime(cfg, Deps{
		Registry: reg, Now: func() time.Time { return now },
		TLS: transport.Config{NodeID: "00000000-0000-4000-8000-000000000001", BootID: "boot", AgentVersion: "1.2.3"},
	}, "n", "boot")
	if err != nil {
		t.Fatal(err)
	}
	reg.Counter("drops_total", "queue_full", "sip").Add(5)
	reg.Counter("drops_total", "table_full", "flow").Add(2)
	reg.Counter("evictions_total", "dialogs").Add(1)
	rt.hep.Start(t.Context(), cfg.HEP.Destinations)
	t.Cleanup(rt.hep.Stop)
	reg.Counter("hep_sent_total", "migration").Add(9)
	now = start.Add(90 * time.Second)

	s := rt.Status()
	if s.Version != "1.2.3" || *s.NodeID != "00000000-0000-4000-8000-000000000001" || s.UptimeS != 90 || s.Enrollment != StateEnrolled {
		t.Errorf("identity %+v", s)
	}
	if s.Connection.State != transport.PhaseConnecting || s.Connection.ProtocolVersion != nil {
		t.Errorf("connection %+v", s.Connection)
	}
	if s.Tables.Dialogs[1] != cfg.Limits.Dialogs || s.Tables.Flows[1] != cfg.Limits.Flows || s.Tables.TCPStreams[1] != cfg.SIP.TCP.MaxStreams {
		t.Errorf("tables %+v", s.Tables)
	}
	if s.Queue.MaxBytes != int(cfg.Queue.MaxBytes) || s.Queue.OldestAgeS != nil {
		t.Errorf("queue %+v", s.Queue)
	}
	if s.Drops.QueueFull != 5 || s.Drops.TableFull != 2 || s.Drops.Evicted != 1 {
		t.Errorf("drops %+v", s.Drops)
	}
	if !s.Instructions.Capture.Enabled || s.Instructions.Live.Enabled {
		t.Errorf("instructions %+v", s.Instructions)
	}
	if s.Clock.Synchronized != nil || s.Clock.CollectorOffsetMs != nil || s.Resources.CPUPercentCore != nil {
		t.Error("unknown values reported as known")
	}
	if len(s.HEP) != 1 || s.HEP[0].Name != "migration" || s.HEP[0].Sent != 9 || s.Resources.MemorySoftBytes != int64(cfg.Limits.MemorySoft) {
		t.Errorf("hep %+v resources %+v", s.HEP, s.Resources)
	}
	b, _ := json.Marshal(s)
	if strings.Contains(string(b), "hep-secret") || strings.Contains(string(b), cfg.Enrollment.Token) {
		t.Error("the status carries a secret")
	}
}

// Requirements: 001/FR-029
func TestParseProc(t *testing.T) {
	stat := []byte("4242 (aztarn agent) S 1 4242 4242 0 -1 4194560 900 0 0 0 250 75 0 0 20 0 3 0 100 1000000 2000 18446744073709551615")
	u, s, ok := ParseStat(stat)
	if !ok || u != 2.5 || s != 0.75 {
		t.Errorf("stat %v %v %v", u, s, ok)
	}
	if _, _, ok := ParseStat([]byte("garbage")); ok {
		t.Error("garbage stat parsed")
	}
	rss, ok := ParseRSS([]byte("Name:\taztarn\nVmRSS:\t   18432 kB\n"))
	if !ok || rss != 18432<<10 {
		t.Errorf("rss %d %v", rss, ok)
	}
}
