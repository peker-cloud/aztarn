// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/analysis/lab"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const (
	charted = `document.querySelector("#series > svg") !== null`
	// the cells of the table of the media, by row
	mediaRows = `[...document.querySelectorAll("#streams tr")].map((r) => [...r.querySelectorAll("td")].map((d) => d.textContent.replace(/\s/g, " ").replaceAll(" %", "%")))`
	// what only a threshold that somebody set may color
	colored = `document.querySelectorAll(".crossed.notice, .crossed.warning, .crossed.critical, .finding.notice, .finding.warning, .finding.critical").length`
)

// plain has a text with the spaces of a keyboard, and none before a %.
func plain(text string) string {
	return strings.ReplaceAll(strings.Join(strings.FieldsFunc(text, unicode.IsSpace), " "), " %", "%")
}

// built are calls that no golden capture has: with reports of both ends, with
// points whose order is not known, and with a codec without a reference.
func built(t *testing.T, r *webrig.Rig) (reported, unordered, unknown string) {
	t.Helper()
	at := func(id string, back time.Duration) *lab.Lab {
		lab.Start = r.Clock.Now().Add(-back).UnixNano()
		l := lab.New(t)
		l.Rec.CallID, l.Nodes, l.Rec.Nodes = id, []string{"edge-a", "edge-b"}, []string{"edge-a", "edge-b"}
		return l
	}
	a, b := lab.At(lab.A, 10000), lab.At(lab.B, 20000)
	receiver := func(ssrc, fraction, lost uint32) *agentv1.RtcpPacket {
		return &agentv1.RtcpPacket{Type: 201, Reports: []*agentv1.RtcpReportBlock{{Ssrc: ssrc, FractionLost: fraction, HighestSeq: 1000, Jitter: 96, CumulativeLost: int32(lost)}}}
	}

	l := at("reported@example.com", 9*time.Minute)
	l.Clock("edge-a", 0)
	l.Clock("edge-b", 0)
	l.Answered("0")
	for i, lost := range []uint64{0, 60} {
		f := l.Stream(l.Nodes[i], a, b, lab.Caller, 1000+int64(20*i), 21000+int64(20*i), lost)
		l.Print(f, 1)
		f.Series = &callv1.StreamSeries{StartNs: lab.MS(1000), StepMs: 10_000, Packets: []uint32{500, 440}, Bytes: []uint32{80_000, 70_400}, Lost: []int32{0, int32(lost)}, JitterUs: []int32{1500, 2100}}
		l.Stream(l.Nodes[1-i], b, a, lab.Callee, 1000+int64(20*i), 21000+int64(20*i), 0)
	}
	l.RTCP("edge-b", 10000, receiver(0x1000, 18, 70))
	l.RTCP("edge-a", 10000, receiver(0x2000, 0, 0))
	l.Bye(21100)
	reported = r.Keep(l.Rec, l.Detail, false)

	l = at("unordered@example.com", 8*time.Minute)
	l.Answered("0")
	l.Stream("edge-a", a, b, lab.Caller, 1000, 21000, 60)
	l.Stream("edge-b", a, b, lab.Caller, 1000, 21000, 0)
	l.Bye(21100)
	unordered = r.Keep(l.Rec, l.Detail, false)

	l = at("unknown@example.com", 7*time.Minute)
	l.Answered("98")
	there, back := l.Both("edge-a", 1000, 21000)
	there.Snapshot.Stats.PayloadType, back.Snapshot.Stats.PayloadType = 98, 98
	l.Bye(21100)
	return reported, unordered, r.Keep(l.Rec, l.Detail, false)
}

// The six scenarios of the story.
//
// Requirements: 006/FR-003, 006/FR-004, 006/FR-007, 006/FR-012, 006/FR-024
func TestMediaPath(t *testing.T) {
	r := withCalls(t)
	reported, unordered, unknown := built(t, r)
	for _, x := range []struct {
		lang                                              string
		dark                                              bool
		none, segment, between, threshold, order, without string
	}{
		{"en", false, "not reported", "the first segment observed", "between edge-a and edge-b", "threshold 3%", "no first segment is indicated", "not estimated"},
		{"en", true, "not reported", "the first segment observed", "between edge-a and edge-b", "threshold 3%", "no first segment is indicated", "not estimated"},
		{"es", false, "no informado", "el primer tramo observado", "entre edge-a y edge-b", "umbral 3%", "no se indica un primer tramo", "sin estimar"},
		{"es", true, "no informado", "el primer tramo observado", "entre edge-a y edge-b", "umbral 3%", "no se indica un primer tramo", "sin estimar"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1600})
			look := func(uuid, shown string) string {
				t.Helper()
				open(p, r, uuid)
				if wide := browser.Eval[[]string](p, strings.Replace(inside, ".scroll *", ".scroll *, .ladder *", 1)); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", shown, wide)
				}
				browser.Accessible(t, p)
				browser.Eval[bool](p, `(document.getElementById("media").scrollIntoView(), true)`)
				shot(p, "media-"+shown+"-"+name)
				return plain(p.Text("#path"))
			}
			rows := func() [][]string { return browser.Eval[[][]string](p, mediaRows) }

			// 1: what the nodes measured beside what the ends reported.
			path := look(reported, "reported")
			if !strings.Contains(path, x.segment) || !strings.Contains(path, x.between) || !strings.Contains(path, x.threshold) {
				t.Errorf("the path is %q", path)
			}
			got := rows()
			if len(got) != 4 {
				t.Fatalf("%d rows", len(got))
			}
			// The whole table is read without moving it (contracts/pages.md).
			if over := browser.Eval[int](p, `(() => { const x = document.getElementById("streams").closest(".scroll"); return x.scrollWidth - x.clientWidth })()`); over > 0 {
				t.Errorf("the table is %d pixels wider than its place", over)
			}
			for _, row := range got {
				if row[8] == x.none || row[9] == x.none || !strings.Contains(row[4], x.threshold) {
					t.Errorf("without a report, or its threshold: %q", row)
				}
			}
			if n := browser.Eval[int](p, colored); n != 0 {
				t.Errorf("%d colors for thresholds that nobody set", n)
			}
			// The chart is inside its card.
			p.Until(charted)
			if browser.Eval[bool](p, `document.querySelector("#series > svg").getBoundingClientRect().right > document.getElementById("series").getBoundingClientRect().right`) {
				t.Error("the chart is wider than its card")
			}

			// 2: without reports it is said, and it is no 0.
			look(r.Calls["two-points-loss-between"][0].String(), "no-reports")
			for _, row := range rows() {
				if !slices.Equal(row[8:12], []string{x.none, x.none, x.none, x.none}) {
					t.Errorf("reported: %q", row[8:])
				}
			}

			// 4: an order that is not known.
			if path = look(unordered, "unordered"); !strings.Contains(path, x.order) || strings.Contains(path, x.segment) {
				t.Errorf("the path is %q", path)
			}
			// 5: a codec without a reference.
			if path = look(unknown, "no-reference"); !strings.Contains(path, x.without+": ") || strings.Contains(path, "0.0") || strings.Contains(path, "0,0") {
				t.Errorf("the path is %q", path)
			}

			// 6: loss in one part of the call only, and the message of a moment.
			look(r.Calls["loss-in-one-minute"][0].String(), "one-minute")
			p.Until(charted)
			browser.Eval[bool](p, `(document.getElementById("over-time").scrollIntoView(), true)`)
			shot(p, "media-over-time-"+name)
			now := `document.querySelector("#series > svg").ariaValueText`
			lossAt := func(share float64) string {
				return browser.Eval[string](p, fmt.Sprintf(`(() => {
  const svg = document.querySelector("#series > svg"), box = svg.getBoundingClientRect();
  svg.dispatchEvent(new PointerEvent("pointermove", { clientX: box.left + %g * box.width, clientY: box.top + 80 }));
  return %s;
})()`, share, now))
			}
			first := func(text string) string { // of the direction that loses
				_, text, _ = strings.Cut(plain(text), "/s, ")
				text, _, _ = strings.Cut(text, ", jitter")
				return text[strings.LastIndex(text, " ")+1:]
			}
			if a, b, c := first(lossAt(0.2)), first(lossAt(0.48)), first(lossAt(0.8)); a != "0%" || c != "0%" || !strings.HasPrefix(b, "1") {
				t.Errorf("the loss is %q, %q and %q", a, b, c)
			}
			p.Do(focusOn("#series > svg"))
			p.Press(kb.End)
			p.Press(kb.Enter)
			p.Until(selected + `.startsWith("200 (BYE)") || document.querySelector('.hop[tabindex="0"]').ariaRowIndex === "7"`)
			if got := sent(t, p, "m"); got != "6" {
				t.Errorf("the message of the end is %q", got)
			}

			// 3: with less assistance there is no segment, and the rest stays.
			prefer(p, r, map[string]string{"assistance": "metrics"})
			if path = look(reported, "metrics-only"); strings.Contains(path, x.segment) || !strings.Contains(strings.Join(rows()[0], " "), x.threshold) {
				t.Errorf("with metrics only: %q", path)
			}
			if browser.Eval[bool](p, `document.getElementById("diagnostics") !== null`) {
				t.Error("findings with metrics only")
			}
			prefer(p, r, map[string]string{"assistance": "findings"})
		})
	}
}

// Without script the values over time are a table.
//
// Requirements: 006/FR-004, 006/FR-024
func TestMediaPathWithoutScript(t *testing.T) {
	r := withCalls(t)
	p := searching(t, r, browser.Options{NoScript: true})
	p.Go(r.URL + "/calls/" + r.Calls["loss-in-one-minute"][0].String())
	if browser.Eval[bool](p, `document.getElementById("series").checkVisibility()`) {
		t.Error("there is an empty chart")
	}
	p.Click("#series-table summary")
	values := browser.Eval[[][]string](p, `[...document.querySelectorAll("#series-table tbody")].map((b) => [...b.rows].map((r) => r.cells[2].textContent))`)
	if len(values) != 2 || len(values[0]) != 36 {
		t.Fatalf("%d series: %q", len(values), values)
	}
	lossy := 0
	for i, v := range slices.Concat(values...) {
		if v != "0%" {
			if lossy++; i%36 < 12 || i%36 > 22 {
				t.Errorf("loss of %s in step %d", v, i%36)
			}
		}
	}
	if lossy < 6 || lossy > 8 {
		t.Errorf("loss in %d steps", lossy)
	}
	shot(p, "media-noscript")
	p.Follow("#series-table tbody a")
	if sent(t, p, "m") == "" {
		t.Errorf("at %s", p.URL())
	}
}

// Requirements: 006/FR-007, 006/FR-024
func TestMediaPathOnSmallScreens(t *testing.T) {
	r := withCalls(t)
	for _, width := range []int{390, 1024, 1920} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			p := searching(t, r, browser.Options{Width: width, Lang: "es"})
			open(p, r, r.Calls["loss-in-one-minute"][0].String())
			p.Until(charted)
			if wide := browser.Eval[[]string](p, strings.Replace(inside, ".scroll *", ".scroll *, .ladder *", 1)); len(wide) != 0 {
				t.Errorf("wider than the window: %q", wide)
			}
			browser.Accessible(t, p)
			browser.Eval[bool](p, `(document.getElementById("over-time").scrollIntoView(), true)`)
			shot(p, fmt.Sprintf("media-%d", width))
		})
	}
}
