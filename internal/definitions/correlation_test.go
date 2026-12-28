// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/correlation"
)

// everyCorrelation has a value in each field.
const everyCorrelation = `{"format": 1, "version": 4, "trunks": [{"name": "carrier-a", "matches": [{"network": "192.0.2.1"}]}],
 "correlation": {"methods": {"similarity": true, "media_fingerprint": false},
  "headers": [{"name": "X-CID", "ignore_trunks": ["carrier-a"]}, {"name": "Session-ID", "compare": "session_id"}],
  "hosts": [{"name": "pbx", "addresses": ["192.0.2.10", "2001:db8::10"]}],
  "fingerprint": {"threshold": 70, "minimum": 10, "margin": 0},
  "similarity": {"threshold": 80, "margin": 20, "weights": {"numbers": 30, "ports": 0}}}}`

// Requirements: 007/FR-002, 007/FR-005, 007/FR-012, 007/FR-015, 007/FR-023
func TestCorrelationInUse(t *testing.T) {
	got := Compile(&Document{Format: Format, Version: 7}).Correlation()
	want := correlation.Defaults()
	want.Version = 7
	if !reflect.DeepEqual(got, want) || !want.Off[correlation.BySimilarity] || len(want.Off) != 1 {
		t.Errorf("without changes: %+v", got)
	}
	d := parse(t, everyCorrelation)
	if !reflect.DeepEqual(d, d.Clone()) {
		t.Error("a copy differs")
	}
	got = Compile(d).Correlation()
	want = correlation.Settings{
		Version: 4, Off: map[correlation.Method]bool{correlation.BySimilarity: false, correlation.ByFingerprint: true},
		Headers:     []correlation.Header{{Name: "X-CID", Compare: "text", IgnoreTrunks: []string{"carrier-a"}}, {Name: "Session-ID", Compare: "session_id"}},
		Hosts:       []correlation.Host{{Name: "pbx", Addresses: []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")}}},
		Fingerprint: correlation.Fingerprint{Threshold: 70, Minimum: 10, Margin: 0},
		Similarity:  correlation.Similarity{Threshold: 80, Margin: 20, Weights: correlation.Weights{30, 15, 10, 15, 20, 0, 10}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v\nwant\n%+v", got, want)
	}

	// Without any header is not the same as without a list.
	d = parse(t, `{"format": 1, "version": 0, "correlation": {"headers": []}}`)
	b, err := json.Marshal(d.Clone())
	if err != nil || string(b) != `{"format":1,"version":0,"correlation":{"headers":[]}}` || len(Compile(d).Correlation().Headers) != 0 || d.Empty() {
		t.Errorf("%s, %v", b, err)
	}
	if got := Changed(d, &Document{Format: Format}); !slices.Equal(got, CorrelationSections) {
		t.Errorf("changed %q", got)
	}
	if got := Differences(&Document{Format: Format}, parse(t, everyCorrelation)); !slices.ContainsFunc(got, func(x Difference) bool {
		return x == Difference{Path: "correlation.hosts[pbx].addresses[1]", After: `"2001:db8::10"`}
	}) {
		t.Errorf("%+v", got)
	}
}

// Requirements: 007/FR-005, 007/FR-012, 007/FR-015, 007/FR-023
func TestValidateCorrelation(t *testing.T) {
	host := func(name string, a ...string) string {
		b, _ := json.Marshal(Host{Name: name, Addresses: a})
		return string(b)
	}
	many := func(n int, f func(int) string) string {
		var out []string
		for i := range n {
			out = append(out, f(i))
		}
		return strings.Join(out, ", ")
	}
	addresses := func(n int) string {
		return many(n, func(i int) string { return fmt.Sprintf(`"192.0.2.%d"`, i) })
	}
	for _, c := range []struct{ text, want string }{
		{`"methods": {"header": false, "x": true}`, "methods.x"},
		{
			`"headers": [{"name": "a b"}, {"name": "X"}, {"name": "x"}, {"name": "Y", "compare": "regexp"}, {"name": "Z", "ignore_trunks": ["nobody"]}]`,
			"headers[0].name headers[2].name headers[3].compare headers[4].ignore_trunks[0]",
		},
		{`"headers": [` + many(16, func(i int) string { return fmt.Sprintf(`{"name": "X-%d"}`, i) }) + `]`, ""},
		{`"headers": [` + many(17, func(i int) string { return fmt.Sprintf(`{"name": "X-%d"}`, i) }) + `]`, "headers!"},
		{
			`"hosts": [` + host("a", "192.0.2.1") + "," + host("a", "192.0.2.2", "192.0.2.3") + "," + host("B", "x", "::ffff:192.0.2.3", "192.0.2.4") + `]`,
			"hosts[0].addresses hosts[1].name hosts[2].name hosts[2].addresses[0] hosts[2].addresses[1]",
		},
		{`"hosts": [{"name": "a", "addresses": [` + addresses(16) + `]}]`, ""},
		{`"hosts": [{"name": "a", "addresses": [` + addresses(17) + `]}]`, "hosts[0].addresses!"},
		{`"hosts": [` + many(200, func(i int) string {
			return host(fmt.Sprint(i), fmt.Sprintf("2001:db8::%d", i), fmt.Sprintf("2001:db8:1::%d", i))
		}) + `]`, ""},
		{`"hosts": [` + many(201, func(i int) string {
			return host(fmt.Sprint(i), fmt.Sprintf("2001:db8::%d", i), fmt.Sprintf("2001:db8:1::%d", i))
		}) + `]`, "hosts!"},
		{`"fingerprint": {"threshold": 50, "minimum": 4, "margin": 0}, "similarity": {"threshold": 99, "margin": 50}`, ""},
		{`"fingerprint": {"threshold": 99, "minimum": 20, "margin": 50}, "similarity": {"threshold": 50, "margin": 0}`, ""},
		{
			`"fingerprint": {"threshold": 49, "minimum": 3, "margin": -1}, "similarity": {"threshold": 100, "margin": 51}`,
			"fingerprint.threshold fingerprint.minimum fingerprint.margin similarity.threshold similarity.margin",
		},
		{`"fingerprint": {"threshold": 100, "minimum": 21, "margin": 51}`, "fingerprint.threshold fingerprint.minimum fingerprint.margin"},
		{`"similarity": {"weights": {"numbers": 101, "start": -1, "color": 1}}`, "similarity.weights.color similarity.weights.numbers similarity.weights.start"},
		{`"similarity": {"weights": {"numbers": 0, "start": 0, "ringing": 0, "answer": 0, "end": 0, "ports": 0, "silences": 0}}`, "similarity.weights"},
	} {
		_, err := Parse([]byte(`{"format": 1, "version": 0, "correlation": {` + c.text + `}}`))
		var got []string
		var list Errors
		if errors.As(err, &list) {
			for _, e := range list {
				p := strings.TrimPrefix(e.Path, "correlation.")
				if e.Limit {
					p += "!"
				}
				got = append(got, p)
			}
		} else if err != nil {
			t.Errorf("%s: %v", c.text, err)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%.90s: %q, want %q", c.text, got, c.want)
		}
	}
}

// The values of similarity that were in use are kept, whatever a change says
// of them.
//
// Requirements: 007/FR-007
func TestPreviousSimilarity(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := Open(st, clock.NewFake(time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)))
	change := func(f func(*Correlation)) *Document {
		t.Helper()
		d := s.Current().Document().Clone()
		f(&d.Correlation)
		set, err := s.Change(d.Version, "ana", d, func(_, _ *Document) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return set.Document()
	}
	if d := change(func(c *Correlation) { c.Methods = map[string]bool{"similarity": true} }); d.Correlation.Similarity.Previous != nil {
		t.Errorf("another value is not a change of these: %+v", d.Correlation.Similarity)
	}
	d := change(func(c *Correlation) { c.Similarity.Threshold = new(80) })
	p := d.Correlation.Similarity.Previous
	if len(p) != 1 || p[0].Threshold != 75 || p[0].Margin != 10 || p[0].Weights["numbers"] != 25 || p[0].Version != 1 || p[0].Until.IsZero() {
		t.Fatalf("%+v", p)
	}
	version := d.Version
	if d = change(func(c *Correlation) { c.Similarity.Previous = nil }); d.Version != version || len(d.Correlation.Similarity.Previous) != 1 {
		t.Errorf("a request took the history away: version %d", d.Version)
	}
	for i := range MaxPrevious + 3 {
		d = change(func(c *Correlation) { c.Similarity.Threshold = new(60 + i) })
	}
	if p = d.Correlation.Similarity.Previous; len(p) != MaxPrevious || p[0].Threshold != 60+MaxPrevious+1 {
		t.Errorf("%d values, the last one %+v", len(p), p[0])
	}
}
