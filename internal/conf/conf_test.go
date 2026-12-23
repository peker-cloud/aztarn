// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package conf

import (
	"errors"
	"testing"
	"time"
)

type sample struct {
	Listen string `yaml:"listen" default:":9060" reload:"restart" doc:"x"`
	Limits struct {
		Calls int      `yaml:"calls" default:"20000" reload:"sighup" doc:"x"`
		Grace Duration `yaml:"grace" default:"32s" reload:"sighup" doc:"x"`
		Cert  Duration `yaml:"cert" default:"90d" reload:"sighup" doc:"x"`
		Queue Bytes    `yaml:"queue" default:"256MiB" reload:"sighup" doc:"x"`
		Conf  float64  `yaml:"conf" default:"0.3" reload:"sighup" doc:"x"`
	} `yaml:"limits"`
	Names []string          `yaml:"names" reload:"restart" doc:"x"`
	Tags  map[string]string `yaml:"tags" reload:"sighup" doc:"x"`
}

var schema = Schema{EnvPrefix: "AZTARN_TEST_", InvalidCode: "AZ-1140"}

// Requirements: 002/FR-031
func TestDefaultsEnvAndKeys(t *testing.T) {
	var c sample
	schema.ApplyDefaults(&c)
	if c.Listen != ":9060" || c.Limits.Calls != 20000 || c.Limits.Grace.D() != 32*time.Second ||
		c.Limits.Cert.D() != 90*24*time.Hour || c.Limits.Queue != 256<<20 || c.Limits.Conf != 0.3 {
		t.Fatalf("defaults: %+v", c)
	}
	f := schema.Fields(&c)
	if f[1].Key != "limits.calls" || f[1].Env != "AZTARN_TEST_LIMITS_CALLS" || f[0].Reload != "restart" {
		t.Fatalf("fields: %+v", f[:2])
	}
	env := map[string]string{"AZTARN_TEST_LIMITS_CALLS": "5", "AZTARN_TEST_NAMES": "a, b", "AZTARN_TEST_LIMITS_GRACE": "soon"}
	errs := schema.ApplyEnv(&c, func(k string) string { return env[k] })
	if c.Limits.Calls != 5 || len(c.Names) != 2 || c.Names[1] != "b" {
		t.Errorf("env not applied: %+v", c)
	}
	if len(errs) != 1 || errs[0].Key != "limits.grace" || errs[0].Code != "AZ-1140" {
		t.Errorf("env errors = %v", errs)
	}
}

// Requirements: 002/FR-031
func TestDecodeRefusesUnknownKeys(t *testing.T) {
	var c sample
	schema.ApplyDefaults(&c)
	err := schema.Decode([]byte("limits:\n  callz: 3\n"), &c)
	var errs Errors
	if !errors.As(err, &errs) || errs[0].Key != "(file)" || errs[0].Code != "AZ-1140" {
		t.Fatalf("err = %v", err)
	}
	if err := schema.Decode([]byte("limits:\n  calls: 7\n  grace: 10s\n"), &c); err != nil || c.Limits.Calls != 7 {
		t.Fatalf("decode: %v %+v", err, c)
	}
}

// Requirements: 002/FR-031
func TestKeepRestartKeys(t *testing.T) {
	var old, cur sample
	schema.ApplyDefaults(&old)
	schema.ApplyDefaults(&cur)
	cur.Listen, cur.Limits.Calls = ":9999", 10
	if got := schema.RestartChanges(&old, &cur); len(got) != 1 || got[0] != "listen" {
		t.Fatalf("changes = %v", got)
	}
	if got := schema.KeepRestartKeys(&old, &cur); len(got) != 1 || cur.Listen != ":9060" || cur.Limits.Calls != 10 {
		t.Fatalf("kept %v, config %+v", got, cur)
	}
}

// Requirements: 002/FR-031
func TestHostPortAndSizes(t *testing.T) {
	for _, tc := range []struct {
		a     string
		empty bool
		ok    bool
	}{{"collector.example.com:9060", false, true}, {":9060", true, true}, {":9060", false, false}, {"192.0.2.1:0", false, false}, {"192.0.2.1", false, false}} {
		if err := HostPort(tc.a, tc.empty); (err == nil) != tc.ok {
			t.Errorf("HostPort(%q, %v) = %v", tc.a, tc.empty, err)
		}
	}
	if b, err := ParseBytes("64KiB"); err != nil || b != 64<<10 || b.String() != "64KiB" {
		t.Errorf("ParseBytes = %v %v", b, err)
	}
	if _, err := ParseDuration("-1d"); err == nil {
		t.Error("negative days accepted")
	}
}

// Requirements: 003/FR-031
func TestTagsFromText(t *testing.T) {
	var c sample
	set := func(v string) Errors {
		return schema.ApplyEnv(&c, func(k string) string { return map[string]string{"AZTARN_TEST_TAGS": v}[k] })
	}
	if errs := set("class=calls, team=voice="); len(errs) > 0 || len(c.Tags) != 2 || c.Tags["class"] != "calls" || c.Tags["team"] != "voice=" {
		t.Errorf("%v %v", c.Tags, errs)
	}
	for _, v := range []string{"class", "=x", "a=1,a=2"} {
		if errs := set(v); len(errs) != 1 || errs[0].Key != "tags" {
			t.Errorf("%q: %v", v, errs)
		}
	}
}
