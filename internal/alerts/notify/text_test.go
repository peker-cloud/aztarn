// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Requirements: 009/FR-007, 009/FR-020
func TestSummary(t *testing.T) {
	trunk := alerts.Object{Kind: "trunk", Name: "carrier-a"}
	for _, c := range []struct {
		a      alerts.Alert
		en, es string
	}{
		{
			alerts.Alert{Type: "metric", Metric: "mos_p50", Object: trunk, Threshold: new(3.5), Basis: "ended", Window: 3600, Last: &alerts.Value{Value: 2.914, Calls: 1200, Matching: 1100}},
			"MOS (median) 2.91 (threshold 3.50) on trunk carrier-a, 1,100 of 1,200 calls in 1 h", "MOS (mediana) 2,91 (umbral 3,50) en la troncal carrier-a, 1.100 de 1.200 llamadas en 1 h",
		},
		{
			alerts.Alert{Type: "metric", Metric: "acd", Unit: "s", Object: alerts.Object{Kind: "all"}, Threshold: new(20.0), Basis: "ended", Window: 90, Last: &alerts.Value{Value: 11.25, Unit: "s", Calls: 9, Matching: 9}},
			"Mean duration (ACD) 11.3 s (threshold 20 s), 9 of 9 calls in 1.5 min", "Duración media (ACD) 11,3 s (umbral 20 s), 9 de 9 llamadas en 1,5 min",
		},
		{
			alerts.Alert{Type: "attempts", Metric: "attempts", Object: alerts.Object{Kind: "destination", Name: "none"}, Threshold: new(100.0), Basis: "started", Window: 300, Last: &alerts.Value{Value: 140, Calls: 140, Matching: 140}},
			"Attempts 140 (threshold 100) to numbers without a group in 5 min", "Intentos 140 (umbral 100) hacia números sin grupo en 5 min",
		},
		{
			alerts.Alert{Type: "concurrency", Metric: "concurrency", Object: alerts.Object{Kind: "node", Name: "edge-a"}, Threshold: new(8.0), Basis: "now", Last: &alerts.Value{Value: 9}},
			"Calls in progress 9 (threshold 8) on node edge-a", "Llamadas en curso 9 (umbral 8) en el nodo edge-a",
		},
		{
			alerts.Alert{Type: "change_weeks", Metric: "asr", Unit: "%", Object: trunk, Threshold: new(-30.0), Basis: "ended", Window: 1800, Last: &alerts.Value{Value: -48, Unit: "%", Calls: 90, Matching: 60, Measured: new(33.3), Usual: new(64.0)}},
			"ASR changed by -48%: usually 64%, now 33.3% (threshold -30%) on trunk carrier-a, 60 of 90 calls in 30 min", "ASR cambió -48 %: lo habitual es 64 %, ahora 33,3 % (umbral -30 %) en la troncal carrier-a, 60 de 90 llamadas en 30 min",
		},
		{
			alerts.Alert{Type: "destination_spike", Metric: "attempts", Unit: "x", Object: alerts.Object{Kind: "destination", Name: "mobile"}, Threshold: new(3.0), Basis: "started", Window: 900, Last: &alerts.Value{Value: 4.5, Unit: "x", Measured: new(90.0), Usual: new(20.0)}},
			"4.5 times the usual attempts: 90, usually 20 (threshold 3×) to mobile in 15 min", "4,5 veces los intentos habituales: 90; lo habitual es 20 (umbral 3×) hacia mobile en 15 min",
		},
		{
			alerts.Alert{Type: "no_calls", Metric: "attempts", Object: trunk, Basis: "started", Window: 900, Last: &alerts.Value{Usual: new(29.7)}},
			"No attempts; usually 30 on trunk carrier-a in 15 min", "Sin intentos; lo habitual es 30 en la troncal carrier-a en 15 min",
		},
		{
			alerts.Alert{Type: "node_silent", Unit: "s", Object: alerts.Object{Kind: "node", Name: "edge-a"}, Threshold: new(300.0), Basis: "state", Last: &alerts.Value{Value: 420, Unit: "s"}},
			"Node edge-a has sent nothing for 7 min (threshold 5 min)", "El nodo edge-a no envió nada durante 7 min (umbral 5 min)",
		},
		{alerts.Alert{Type: "storage_paused", Object: alerts.Object{Kind: "system"}, Basis: "state"}, "Writes are paused by the disk limit", "Las escrituras están en pausa por el límite del disco"},
		{alerts.Alert{Type: "metric", RuleName: "Media", Object: alerts.Object{Kind: "system", Name: alerts.ObjectMore}, Basis: "ended", Last: &alerts.Value{Value: 12}}, "12 more alerts of the rule Media, above its limit", "12 alertas más de la regla Media, por encima de su límite"},
	} {
		for lang, want := range map[string]string{"en": c.en, "es": c.es} {
			if got := NewTexts(lang).Summary(&c.a); got != want {
				t.Errorf("%s\n got %s\nwant %s", lang, got, want)
			}
		}
	}
	// Every type and value has its words.
	for _, lang := range []string{"en", "es"} {
		x := NewTexts(lang)
		for _, ty := range definitions.AlertTypes {
			if x.Type(ty.Name) == ty.Name {
				t.Errorf("%s: the type %s has no name", lang, ty.Name)
			}
			a := alerts.Alert{Type: ty.Name, Basis: ty.Basis, RuleName: "its rule", Object: alerts.Object{Name: "x"}}
			if ty.Basis == definitions.BasisState && x.Summary(&a) == "its rule" {
				t.Errorf("%s: %s has no summary", lang, ty.Name)
			}
		}
		for _, v := range definitions.AlertValues {
			if x.Name(v.Name) == v.Name {
				t.Errorf("%s: %s has no name", lang, v.Name)
			}
		}
	}
}
