// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Requirements: 007/FR-021, 007/FR-030
func TestCorrelationDefaults(t *testing.T) {
	r := mustParse(t, "", testEnv(nil, nil)).Correlation
	if !r.Enabled || r.Window.D() != 5*time.Minute || r.MaxBytes != 64<<20 || r.Queue != 65536 || r.PairsMaxAge.D() != 24*time.Hour || len(r.Platforms) != 0 {
		t.Errorf("the defaults of correlation are not the documented ones: %+v", r)
	}
}

// Requirements: 007/FR-018, 007/FR-021, 007/FR-030
func TestCorrelationValidation(t *testing.T) {
	const rng, bad = "AZ-1141 correlation.", "AZ-1140 correlation."
	const ok = "name: pbx, address: 'pbx.example.net:5039', user: aztarn, secret_env: PBX"
	env := testEnv(map[string]string{"PBX": hidden, "LINES": hidden + "\nx"}, map[string]string{"/pbx": hidden})
	var many []string
	for i := range 17 {
		many = append(many, fmt.Sprintf("{%s}", strings.Replace(ok, "pbx,", fmt.Sprintf("pbx-%d,", i), 1)))
	}
	for _, c := range []struct{ name, yaml, want string }{
		{"smallest", "window: 10s, max_bytes: 4MiB, queue: 1024, pairs_max_age: 5m", ""},
		{"largest", "window: 1h, max_bytes: 4GiB, queue: 1048576, pairs_max_age: 30d", ""},
		{"below", "window: 9s, max_bytes: 4095KiB, queue: 1023, pairs_max_age: 4m", rng + "window\n" + rng + "max_bytes\n" + rng + "queue\n" + rng + "pairs_max_age\n"},
		{"above", "window: 61m, max_bytes: 5GiB, queue: 1048577, pairs_max_age: 31d", rng + "window\n" + rng + "max_bytes\n" + rng + "queue\n" + rng + "pairs_max_age\n"},
		{"platform", "platforms: [{" + ok + "}]", ""},
		{"file", "platforms: [{name: pbx, address: '192.0.2.20:5038', insecure: true, user: aztarn, secret_file: /pbx}]", ""},
		{"16", "platforms: [" + strings.Join(many[:16], ", ") + "]", ""},
		{"17", "platforms: [" + strings.Join(many, ", ") + "]", rng + "platforms\n"},
		{"repeated", "platforms: [{" + ok + "}, {" + ok + "}]", bad + "platforms[1].name\n"},
		{"both secrets", "platforms: [{" + ok + ", secret_file: /pbx}]", bad + "platforms[0]\n"},
		{"no secret", "platforms: [{name: pbx, address: 'pbx.example.net:5039', user: aztarn}]", bad + "platforms[0]\n"},
		{"secret not there", "platforms: [{" + strings.Replace(ok, "PBX", "OTHER", 1) + "}]", bad + "platforms[0].secret_env\n"},
		{"file not there", "platforms: [{name: pbx, address: 'pbx.example.net:5039', user: aztarn, secret_file: /other}]", bad + "platforms[0].secret_file\n"},
		{"secret of two lines", "platforms: [{" + strings.Replace(ok, "PBX", "LINES", 1) + "}]", bad + "platforms[0].secret_env\n"},
		{"empty", "platforms: [{secret_env: PBX}]", bad + "platforms[0].name\n" + bad + "platforms[0].address\n" + bad + "platforms[0].user\n"},
		{"authority unused", "platforms: [{" + ok + ", insecure: true, ca_file: /ca.pem}]", bad + "platforms[0].ca_file\n"},
	} {
		if got := storageErrs(t, "storage: {backend: sqlite}\ncorrelation: {"+c.yaml+"}\n", env); got != c.want {
			t.Errorf("%s:\n%swant\n%s", c.name, got, c.want)
		}
	}
}

// Requirements: 007/FR-018
func TestUnencryptedPlatforms(t *testing.T) {
	c := mustParse(t, `correlation: {platforms: [
		{name: a, address: '192.0.2.20:5038', insecure: true}, {name: b, address: '127.0.0.1:5038', insecure: true},
		{name: c, address: 'localhost:5038', insecure: true}, {name: d, address: '[::1]:5038', insecure: true},
		{name: e, address: '192.0.2.20:5039'}, {name: f, address: 'pbx.example.net:5038', insecure: true}]}`, testEnv(nil, nil))
	if got := UnencryptedPlatforms(c); !slices.Equal(got, []string{"a", "f"}) {
		t.Errorf("%q", got)
	}
}

// The secret is read when it is needed and is in no copy of the
// configuration.
//
// Requirements: 007/FR-018
func TestPlatformSecretIsNotKept(t *testing.T) {
	env := testEnv(map[string]string{"PBX": hidden}, nil)
	c := mustParse(t, "storage: {backend: sqlite}\ncorrelation: {platforms: [{name: pbx, address: 'pbx.example.net:5039', user: aztarn, secret_env: PBX}]}\n", env)
	if errs := Check(c, env, 4); len(errs) != 0 {
		t.Fatal(errs)
	}
	if s, err := c.Correlation.Platforms[0].Secret(env); err != nil || s != hidden {
		t.Errorf("the secret was not read: %v", err)
	}
	if s := fmt.Sprintf("%+v %+v", *c, RedactedMap(c)); strings.Contains(s, hidden) {
		t.Error("the secret is in the configuration")
	}
}

// Only the size of the queue needs a restart.
//
// Requirements: 007/FR-023
func TestCorrelationReload(t *testing.T) {
	old := mustParse(t, "", testEnv(nil, nil))
	next := mustParse(t, "correlation: {enabled: false, window: 1m, max_bytes: 8MiB, queue: 2048, pairs_max_age: 1h, platforms: [{name: pbx}]}\n", testEnv(nil, nil))
	if r := RestartChanges(old, next); !slices.Equal(r, []string{"correlation.queue"}) {
		t.Errorf("these keys need a restart: %v", r)
	}
}

// Methods, headers and thresholds are changed where they are used (decision
// D23).
//
// Requirements: 007/FR-023
func TestMethodsAreNotConfiguration(t *testing.T) {
	for _, k := range []string{"methods", "headers", "threshold", "margin", "weights", "hosts"} {
		if _, err := Parse([]byte("correlation: {"+k+": 1}\n"), testEnv(nil, nil)); err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%q: %v", k, err)
		}
	}
}
