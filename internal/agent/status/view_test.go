// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package status

import (
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

func fullSnapshot() *Snapshot {
	return &Snapshot{
		V: 1, Version: "1.2.3", NodeID: Ptr("00000000-0000-4000-8000-000000000001"), UptimeS: 3725, Enrollment: "enrolled",
		Connection: Connection{State: "connected", Collector: Ptr("collector.example.com:4433"), Index: Ptr(1), ProtocolVersion: Ptr(uint32(1)), Since: Ptr("2026-12-22T10:00:00Z"), LastError: Ptr("AZ-1020")},
		Capture: []Interface{
			{Interface: "eth0", State: "up", PacketsPerS: &Rates{SIP: 12, RTP: 3400, RTCP: 5}, KernelDrops: Ptr(uint64(7))},
			{Interface: "eth1", State: "down"},
		},
		Tables:       Tables{Dialogs: Use{10, 5000}, Flows: Use{40, 20000}, Candidates: Use{2, 1024}, FullLength: Use{1, 512}, TCPStreams: Use{0, 1024}},
		Queue:        Queue{Bytes: 2048, MaxBytes: 8 << 20, Batches: 2, OldestAgeS: Ptr(1.5)},
		Drops:        Drops{KernelRing: 7, QueueFull: 3},
		Clock:        Clock{Synchronized: Ptr(true), EstimatedErrorUs: Ptr(int64(120)), CollectorOffsetMs: Ptr(0.4), RoundTripMs: Ptr(1.2), LastStep: &Step{At: "2026-12-22T09:00:00Z", SizeMs: -250}},
		Instructions: Instructions{Capture: InstructionType{Enabled: true, Active: 1}},
		HEP:          []HEP{{Name: "migration", State: "connected", Sent: 10, Dropped: 2, Errors: 1}},
		Resources:    Resources{CPUPercentCore: Ptr(0.4), RSSBytes: Ptr(uint64(18 << 20)), MemorySoftBytes: 20 << 20},
	}
}

// judgments are words that grade instead of measuring (terminology.md).
var judgments = []string{
	"healthy", "unhealthy", "good", "bad", "poor", "excellent", "warning", "critical", "degraded", "ok ",
	"sano", "bueno", "malo", "pobre", "excelente", "advertencia", "crítico", "degradado",
}

// Requirements: 001/FR-025
func TestView(t *testing.T) {
	for _, lang := range []string{"en", "es"} {
		for name, s := range map[string]*Snapshot{"full": fullSnapshot(), "empty": {V: 1, Capture: []Interface{{Interface: "eth0", State: "error"}}, HEP: []HEP{}}} {
			out := Render(i18n.For(lang), s)
			if strings.Contains(out, "cli.agent.status") || strings.Contains(out, "%!") {
				t.Errorf("%s %s: missing catalog key or bad format:\n%s", lang, name, out)
			}
			lower := strings.ToLower(out)
			for _, w := range judgments {
				if strings.Contains(lower, w) {
					t.Errorf("%s %s: judgment word %q", lang, name, w)
				}
			}
			if name == "full" {
				// Values come with their caps.
				for _, v := range []string{"10 / 5000", "40 / 20000", "1 / 512", "2048", "8388608", "3400", "AZ-1020", "collector.example.com:4433", "1h2m5s", "-250.000"} {
					if !strings.Contains(out, v) {
						t.Errorf("%s: %q missing:\n%s", lang, v, out)
					}
				}
			} else if !strings.Contains(out, i18n.For(lang).T(view+"unknown")) {
				t.Errorf("%s: unknown values not shown as unknown:\n%s", lang, out)
			}
		}
	}
	en, es := Render(i18n.For("en"), fullSnapshot()), Render(i18n.For("es"), fullSnapshot())
	if en == es || !strings.Contains(es, "Cola") || !strings.Contains(en, "Queue") {
		t.Error("the view is not translated")
	}
}
