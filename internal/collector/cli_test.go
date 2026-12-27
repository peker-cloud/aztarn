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
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Requirements: 002/FR-025, 002/FR-026
func TestViews(t *testing.T) {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	st := &Status{
		Analysis: AnalysisStatus{Profile: "strict", Version: 7, Unreadable: "why"},
		V:        1, Version: "dev", UptimeS: 3600, Ready: false, Failing: []string{"agent_listener"},
		Agents: AgentCounts{Connected: 2, Enrolled: 3, Revoked: 1}, Calls: CallCounts{Active: 5, Cap: 20000}, WriteQ: WriteQueue{Bytes: 2048, MaxBytes: 1 << 20, SinkReady: true},
		HEP:    []HEPSource{{Name: "edge-proxy/1", Auth: nodes.AuthHEPKey, State: nodes.Receiving}},
		Events: []observe.Event{{Type: observe.EventClockOffset, Subject: "pbx-1", Value: 62, Threshold: 50, Unit: "ms", At: at}},
		Storage: &StorageStatus{
			Backend: "postgres", State: StorageReady, Schema: 1, Bytes: new(int64(5 << 20)), Days: map[storage.DayType]int{storage.TypeCall: 30, storage.TypeDetail: 15}, PreparedUntil: "2026-12-29",
			WaitingArchive: 4, LastMaintenance: &MaintenanceDone{At: at, Result: storage.JobFailed},
		},
	}
	tok := &admin.TokenReply{Token: "AAAA", Node: "edge-1", Address: "collector.example.com:9060", ExpiresAt: at}
	list := &admin.AgentsReply{Agents: []admin.Agent{{ID: "edge-1", Connection: nodes.Revoked, Revoked: true, CertNotAfter: at}}}
	for lang, want := range map[string][]string{
		"en": {"Analysis: profile strict, definitions version 7", "the defaults are in use: why", "Agents: 2 connected, 3 enrolled, 1 revoked", "Active calls: 5 of 20000", "Write queue: 2 KiB of 1024 KiB, storage ready: yes", "Not ready: agent_listener", "Storage: postgres, ready", "Stored: 5 MiB; days with calls: 30, with details: 15", "Days prepared until: 2026-12-29", "archive is confirmed: 4", "Last maintenance: 2026-12-22T10:00:00Z; some steps failed", "62.0, threshold 50.0 ms", "edge-1", "AAAA", "revoked"},
		"es": {"Agentes: 2 conectados, 3 enrolados, 1 revocados", "Llamadas activas: 5 de 20000", "recibiendo", "Almacenamiento: postgres, listo", "AAAA", "revocado"},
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
