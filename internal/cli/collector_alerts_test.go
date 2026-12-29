// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 009/FR-019, 009/FR-026
func TestAlertCommands(t *testing.T) {
	e := newTokenEnv(t)
	e.group = "alerts"
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	out, _ := e.run("en", 0, "list")
	contains(t, out, "No active alerts.")
	e.alerts = admin.AlertsReply{V: 1, EvaluatedAt: &at, Alerts: []admin.ActiveAlert{
		{Item: notify.Item{ID: "a1", Severity: "critical", Started: at, Summary: "One-way media 12% (threshold 10%) on trunk carrier-a"}, State: "firing"},
		{Item: notify.Item{ID: "a2", Severity: "warning", Started: at, Summary: "Node edge-b silent"}, State: "silenced", Silence: "s1"},
	}, Silences: []admin.Silence{{ID: "s1", Nodes: []string{"edge-b"}, StartsAt: at, EndsAt: at.Add(time.Hour), Reason: "maintenance", By: "operator"}}}
	out, _ = e.run("en", 0, "list")
	contains(t, out, "2026-12-01T10:00:00Z  critical  One-way media 12% (threshold 10%) on trunk carrier-a\n", "Node edge-b silent (silenced)", "2026-12-01T10:00:00Z to 2026-12-01T11:00:00Z  edge-b: maintenance (operator)")
	out, _ = e.run("es", 0, "list", "--json")
	var r admin.AlertsReply
	if err := json.Unmarshal([]byte(out), &r); err != nil || len(r.Alerts) != 2 || r.Alerts[1].Silence != "s1" || r.Silences[0].Reason != "maintenance" {
		t.Errorf("%v: %s", err, out)
	}

	delivered, recorded := true, 0
	e.test = func(name string, record func() error) (notify.Tested, error) {
		if name != "noc" {
			return notify.Tested{}, errcode.New(errcode.AlertNotFound)
		}
		if err := record(); err != nil {
			return notify.Tested{}, err
		}
		if recorded++; delivered {
			return notify.Tested{Delivered: true, Took: 12 * time.Millisecond}, nil
		}
		return notify.Tested{Error: "the answer was 503"}, nil
	}
	out, _ = e.run("en", 0, "test", "noc")
	contains(t, out, "noc: delivered in 12 ms")
	delivered = false
	out, _ = e.run("es", cli.CollectorExitRuntime, "test", "noc")
	contains(t, out, "noc: sin entregar tras 0 ms: the answer was 503")
	_, errOut := e.run("en", cli.CollectorExitUnknown, "test", "other")
	contains(t, errOut, "AZ-1805")
	if n := strings.Count(e.audited(), `"action":"alert_destination.test","target":"noc"`); n != 2 || recorded != 2 {
		t.Errorf("%d records of %d tests:\n%s", n, recorded, e.audited())
	}
	e.peer = admin.Peer{User: "somebody", Group: true}
	e.run("en", cli.CollectorExitDenied, "list")
	e.run("en", cli.CollectorExitDenied, "test", "noc")
	if recorded != 2 {
		t.Error("somebody who is not root sent a test")
	}
	for _, args := range [][]string{{}, {"x"}, {"list", "x"}, {"test"}, {"test", "a", "b"}} {
		e.run("en", cli.ExitUsage, args...)
	}
}

// Requirements: 009/FR-006, 009/FR-011
func TestIntegrationFile(t *testing.T) {
	e := newTokenEnv(t)
	e.group = "integration-file"
	out, _ := e.run("es", 0)
	contains(t, out, "grafana-quality.json", "zabbix-template.yaml", "Una plantilla para un host")
	out, _ = e.run("es", 0, "grafana-quality.json", "--url", "https://aztarn.example.com")
	contains(t, out, `"title": "Aztarn: calidad de una troncal"`, `"query": "https://aztarn.example.com"`)
	if !json.Valid([]byte(out)) {
		t.Error("not JSON")
	}
	out, _ = e.run("en", 0, "zabbix-template.yaml")
	contains(t, out, "Aztarn sent nothing for 5 minutes")
	e.run("en", cli.ExitUsage, "other.json")
}
