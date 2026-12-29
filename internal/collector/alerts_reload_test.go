// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
)

// The destinations and the interval change without a restart. A destination
// that did not change goes on as it was.
//
// Requirements: 009/FR-016, 009/FR-017
func TestAlertDestinationsReload(t *testing.T) {
	const secret = "a-secret-of-a-test-with-enough-characters"
	to := receivers.NewWebhook(secret, false)
	defer to.Close()
	file := filepath.ToSlash(filepath.Join(t.TempDir(), "secret"))
	if err := os.WriteFile(file, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	section := func(interval string, names ...string) string {
		out := "alerts:\n  interval: " + interval + "\n  destinations:\n"
		for _, n := range names {
			out += "    - {name: " + n + ", kind: webhook, url: '" + to.URL + "/', secret_file: '" + file + "', allow_unencrypted: true}\n"
		}
		return out
	}
	first := section("15s", "noc", "chat")
	cfg, path := testConfig(t, first)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rt, _, _ := serve(t, cfg, path)
	names := func() (out []string) {
		for _, d := range rt.Destinations.Status() {
			out = append(out, d.Name+" "+d.State)
		}
		slices.Sort(out)
		return out
	}
	waitUntil(t, func() bool { return len(names()) == 2 })
	if x, err := rt.Destinations.Test(t.Context(), "noc", func() error { return nil }); err != nil || !x.Delivered {
		t.Fatalf("test: %+v", x)
	}
	if got := to.Got(); len(got) != 1 || !got[0].Signed || !strings.Contains(string(got[0].Body), `"kind":"test"`) {
		t.Errorf("%d requests", len(got))
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), first, section("5s", "noc", "other"), 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Reload(); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"noc answers", "other unknown"}) {
		t.Errorf("after the change: %v", got)
	}
	if rt.Config().Alerts.Interval.D().Seconds() != 5 {
		t.Errorf("interval %s", rt.Config().Alerts.Interval)
	}
}
