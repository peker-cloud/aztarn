// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Requirements: 002/FR-025, 002/FR-026
func TestViews(t *testing.T) {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	st := &Status{
		V: 1, Version: "dev", UptimeS: 3600, Ready: false, Failing: []string{"agent_listener"},
		Agents: AgentCounts{Connected: 2, Enrolled: 3, Revoked: 1}, Calls: CallCounts{Active: 5, Cap: 20000}, WriteQ: WriteQueue{Bytes: 2048, MaxBytes: 1 << 20, SinkReady: true},
		HEP:    []HEPSource{{Name: "edge-proxy/1", Auth: nodes.AuthHEPKey, State: nodes.Receiving}},
		Events: []observe.Event{{Type: observe.EventClockOffset, Subject: "pbx-1", Value: 62, Threshold: 50, Unit: "ms", At: at}},
	}
	tok := &admin.TokenReply{Token: "AAAA", Node: "edge-1", Address: "collector.example.com:9060", ExpiresAt: at}
	list := &admin.AgentsReply{Agents: []admin.Agent{{ID: "edge-1", Connection: nodes.Revoked, Revoked: true, CertNotAfter: at}}}
	for lang, want := range map[string][]string{
		"en": {"Agents: 2 connected, 3 enrolled, 1 revoked", "Active calls: 5 of 20000", "Write queue: 2 KiB of 1024 KiB, storage ready: yes", "Not ready: agent_listener", "62.0, threshold 50.0 ms", "edge-1", "AAAA", "revoked"},
		"es": {"Agentes: 2 conectados, 3 enrolados, 1 revocados", "Llamadas activas: 5 de 20000", "recibiendo", "AAAA", "revocado"},
	} {
		loc := i18n.For(lang)
		out := RenderStatus(loc, st) + RenderToken(loc, tok) + RenderAgents(loc, list) + RenderAgents(loc, &admin.AgentsReply{})
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: %q missing in\n%s", lang, w, out)
			}
		}
		if strings.Contains(out, "%!") || strings.Contains(out, "cli.collector.") {
			t.Errorf("%s: unformatted or missing string:\n%s", lang, out)
		}
	}
}
