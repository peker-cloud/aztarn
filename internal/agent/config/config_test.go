// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const minimal = `
collector:
  addresses: ["collector.example.net:9060"]
capture:
  interfaces: [eth0]
`

func parse(t *testing.T, y string, env map[string]string) *Config {
	t.Helper()
	c, err := Parse([]byte(y), func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return c
}

// Requirements: 001/FR-026
func TestDefaults(t *testing.T) {
	c := parse(t, minimal, nil)
	checks := map[string][2]any{
		"identity.dir":                   {c.Identity.Dir, "/var/lib/aztarn/agent"},
		"capture.ring.blocks":            {c.Capture.Ring.Blocks, 4},
		"capture.ring.block_bytes":       {c.Capture.Ring.BlockBytes, Bytes(1 << 20)},
		"capture.fragments":              {c.Capture.Fragments, true},
		"capture.sip.ports":              {c.Capture.SIP.Ports, []int{5060}},
		"capture.sip.ws_ports":           {len(c.Capture.SIP.WSPorts), 0},
		"capture.rtp.port_ranges":        {c.Capture.RTP.PortRanges, []string{"10000-20000"}},
		"capture.rtp.max_header_bytes":   {c.Capture.RTP.MaxHeaderBytes, 72},
		"sip.non_invite.mode":            {c.SIP.NonInvite.Mode, "summary"},
		"dialog.timeouts.no_media":       {c.Dialog.Timeouts.NoMedia.D(), 5 * time.Minute},
		"dialog.timeouts.max_duration":   {c.Dialog.Timeouts.MaxDuration.D(), 24 * time.Hour},
		"limits.memory_soft":             {c.Limits.MemorySoft, Bytes(20 << 20)},
		"queue.max_bytes":                {c.Queue.MaxBytes, Bytes(8 << 20)},
		"instructions.capture.enabled":   {c.Instructions.Capture.Enabled, false},
		"instructions.live.enabled":      {c.Instructions.Live.Enabled, false},
		"instructions.capture.max_bytes": {c.Instructions.Capture.MaxBytes, Bytes(100 << 20)},
		"instructions.live.buffer_bytes": {c.Instructions.Live.BufferBytes, Bytes(1 << 20)},
		"status.socket":                  {c.Status.Socket, "/run/aztarn/agent.sock"},
		"log.level":                      {c.Log.Level, "info"},
		"rtp.in_progress.streams":        {c.RTP.InProgress.Streams, 64},
		"rtp.in_progress.enabled":        {c.RTP.InProgress.Enabled, true},
		"limits.full_length_fingerprint": {c.Limits.FullLengthFingerprint, 128},
	}
	for k, v := range checks {
		if !reflect.DeepEqual(v[0], v[1]) {
			t.Errorf("%s = %v, want %v", k, v[0], v[1])
		}
	}
	if errs := Validate(c, nil); len(errs) != 0 {
		t.Errorf("minimal configuration does not validate: %v", errs)
	}
}

// Requirements: 001/FR-026
func TestUnknownKeyRejected(t *testing.T) {
	_, err := Parse([]byte(minimal+"capture_extra: 1\n"), nil)
	if err == nil || !strings.Contains(err.Error(), "capture_extra") || !strings.Contains(err.Error(), "AZ-1040") {
		t.Errorf("err = %v", err)
	}
	_, err = Parse([]byte(minimal+"queue:\n  max_bytes: lots\n"), nil)
	if err == nil || !strings.Contains(err.Error(), "lots") {
		t.Errorf("bad size: err = %v", err)
	}
}

// Requirements: 001/FR-026
func TestEnvironmentOverrides(t *testing.T) {
	c := parse(t, minimal+"hep:\n  destinations:\n    - {name: homer-a, address: \"192.0.2.10:9060\"}\n", map[string]string{
		"AZTARN_AGENT_COLLECTOR_ADDRESSES":               "a.example.net:9060, b.example.net:9060",
		"AZTARN_AGENT_CAPTURE_SIP_PORTS":                 "5060,5080",
		"AZTARN_AGENT_QUEUE_MAX_BYTES":                   "4MiB",
		"AZTARN_AGENT_DIALOG_TIMEOUTS_NO_MEDIA":          "90s",
		"AZTARN_AGENT_INSTRUCTIONS_LIVE_ENABLED":         "true",
		"AZTARN_AGENT_ENROLLMENT_TOKEN":                  "tok",
		"AZTARN_AGENT_HEP_DESTINATIONS_HOMER_A_PASSWORD": "s3",
		"AZTARN_AGENT_CAPTURE_SIP_WS_PORTS":              "[]",
	})
	if !slices.Equal(c.Collector.Addresses, []string{"a.example.net:9060", "b.example.net:9060"}) ||
		!slices.Equal(c.Capture.SIP.Ports, []int{5060, 5080}) || c.Queue.MaxBytes != 4<<20 ||
		c.Dialog.Timeouts.NoMedia.D() != 90*time.Second || !c.Instructions.Live.Enabled ||
		c.Enrollment.Token != "tok" || c.HEP.Destinations[0].Password != "s3" {
		t.Errorf("overrides not applied: %+v", c)
	}
	d := c.HEP.Destinations[0]
	if d.Transport != "udp" || d.QueueBytes != 1<<20 || !slices.Equal(d.Send, []string{"sip", "rtcp"}) {
		t.Errorf("destination defaults: %+v", d)
	}
	if _, err := Parse([]byte(minimal), func(k string) string {
		if k == "AZTARN_AGENT_LIMITS_DIALOGS" {
			return "many"
		}
		return ""
	}); err == nil || !strings.Contains(err.Error(), "limits.dialogs") {
		t.Errorf("bad env value: %v", err)
	}
}

type fakeSystem struct {
	ifaces map[string][]string // name → lower interfaces
}

func (f fakeSystem) InterfaceExists(n string) bool { _, ok := f.ifaces[n]; return ok }
func (f fakeSystem) Lower(n string) []string       { return f.ifaces[n] }

// Requirements: 001/FR-005, 001/FR-026
func TestValidationRules(t *testing.T) {
	cases := []struct {
		name, yaml, key, code string
	}{
		{"no collector", "capture: {interfaces: [eth0]}\n", "collector.addresses", "AZ-1040"},
		{"bad address", "collector: {addresses: [nohost]}\ncapture: {interfaces: [eth0]}\n", "collector.addresses[0]", "AZ-1040"},
		{"no interfaces", "collector: {addresses: [\"c.example.net:9060\"]}\n", "capture.interfaces", "AZ-1040"},
		{"duplicate interface", "collector: {addresses: [\"c.example.net:9060\"]}\ncapture: {interfaces: [eth0, eth0]}\n", "capture.interfaces[1]", "AZ-1040"},
		{"sip in rtp range", minimal + "  sip: {ports: [10050]}\n", "capture.sip.ports[0]", "AZ-1040"},
		{"bad range", minimal + "  rtp: {port_ranges: [\"20000-10000\"]}\n", "capture.rtp.port_ranges[0]", "AZ-1040"},
		{"header bytes", minimal + "  rtp: {max_header_bytes: 8}\n", "capture.rtp.max_header_bytes", "AZ-1041"},
		{"block bytes", minimal + "  ring: {block_bytes: 100000}\n", "capture.ring.block_bytes", "AZ-1041"},
		{"rule cidr", minimal + "  exclude: [{cidr: 192.0.2.0/33}]\n", "capture.exclude[0].cidr", "AZ-1040"},
		{"empty rule", minimal + "  include: [{}]\n", "capture.include[0]", "AZ-1040"},
		{"mode", minimal + "sip: {non_invite: {mode: all}}\n", "sip.non_invite.mode", "AZ-1040"},
		{"custom headers", minimal + "sip: {custom_headers: [\"X Bad\"]}\n", "sip.custom_headers[0]", "AZ-1040"},
		{"full length", minimal + "limits: {full_length: 700}\n", "limits.full_length", "AZ-1041"},
		{"fingerprint share", minimal + "limits: {full_length: 64, full_length_fingerprint: 128}\n", "limits.full_length_fingerprint", "AZ-1041"},
		{"streams in progress", minimal + "rtp: {in_progress: {streams: 97}}\n", "rtp.in_progress.streams", "AZ-1041"},
		{"no stream in progress", minimal + "rtp: {in_progress: {streams: 0}}\n", "rtp.in_progress.streams", "AZ-1041"},
		{"batch interval", minimal + "batch: {interval: 20s}\n", "batch.interval", "AZ-1041"},
		{"hep transport", minimal + "hep: {destinations: [{name: h, address: \"192.0.2.1:9060\", transport: sctp}]}\n", "hep.destinations[0].transport", "AZ-1040"},
		{"hep ca without tls", minimal + "hep: {destinations: [{name: h, address: \"192.0.2.1:9060\", ca_file: /etc/ca.pem}]}\n", "hep.destinations[0].ca_file", "AZ-1040"},
		{"hep duplicate", minimal + "hep: {destinations: [{name: h, address: \"192.0.2.1:9060\"}, {name: h, address: \"192.0.2.2:9060\"}]}\n", "hep.destinations[1].name", "AZ-1040"},
		{"log level", minimal + "log: {level: loud}\n", "log.level", "AZ-1040"},
		{"socket path", minimal + "status: {socket: agent.sock}\n", "status.socket", "AZ-1040"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Parse([]byte(tc.yaml), nil)
			if err != nil {
				t.Fatal(err)
			}
			errs := Validate(c, nil)
			for _, e := range errs {
				if e.Key == tc.key && e.Code == tc.code {
					return
				}
			}
			t.Errorf("want %s %s, got %v", tc.code, tc.key, errs)
		})
	}

	sys := fakeSystem{ifaces: map[string][]string{"eth0": nil, "eth0.100": {"eth0"}, "bond0": {"eth1", "eth2"}, "eth1": nil}}
	c := parse(t, "collector: {addresses: [\"c.example.net:9060\"]}\ncapture: {interfaces: [eth0, eth0.100, eth9]}\n", nil)
	got := Validate(c, sys).Error()
	if !strings.Contains(got, "capture.interfaces[2]: interface eth9 does not exist") || !strings.Contains(got, "eth0.100 and its lower interface eth0") {
		t.Errorf("system checks:\n%s", got)
	}
	c.Capture.AllowOverlap = true
	if got := Validate(c, sys).Error(); strings.Contains(got, "lower interface") {
		t.Errorf("allow_overlap ignored: %s", got)
	}
}

// contracts returns those of the features that have keys of the agent.
func contracts(t *testing.T) (out []byte) {
	t.Helper()
	for _, spec := range []string{"001-capture-agent", "007-leg-correlation"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "specs", spec, "contracts", "configuration.md"))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, b...)
	}
	return out
}

// Every key has a reload class and a doc key, and the contract table
// lists exactly these keys, defaults and reload classes.
//
// Requirements: 001/FR-026
func TestKeysMatchContract(t *testing.T) {
	b := contracts(t)
	row := regexp.MustCompile("(?m)^\\| `([^`]+)`(?: / `([^`]+)`)? \\| ([^|]+) \\| (sighup|restart) \\|")
	contract := map[string][2]string{}
	for _, m := range row.FindAllStringSubmatch(string(b), -1) {
		for _, k := range []string{m[1], m[2]} {
			if k != "" {
				contract[strings.TrimSuffix(k, "[]")] = [2]string{strings.TrimSpace(m[3]), m[4]}
			}
		}
	}
	// capture.allow_overlap appears in the validation rules of the contract.
	contract["capture.allow_overlap"] = [2]string{"`false`", "restart"}

	c := Defaults()
	seen := map[string]bool{}
	for _, f := range Fields(c) {
		seen[f.Key] = true
		if f.Reload != "sighup" && f.Reload != "restart" {
			t.Errorf("%s: reload tag %q", f.Key, f.Reload)
		}
		if f.Tag.Get("doc") != "cfg.agent."+f.Key {
			t.Errorf("%s: doc tag %q", f.Key, f.Tag.Get("doc"))
		}
		want, ok := contract[f.Key]
		if !ok {
			t.Errorf("%s is not in contracts/configuration.md", f.Key)
			continue
		}
		if want[1] != f.Reload {
			t.Errorf("%s: reload %s, contract says %s", f.Key, f.Reload, want[1])
		}
		if def, ok := f.Tag.Lookup("default"); ok {
			if norm(want[0]) != norm(def) {
				t.Errorf("%s: default %q, contract says %s", f.Key, def, want[0])
			}
		}
	}
	for k := range contract {
		if !seen[k] {
			t.Errorf("contract key %s is not in Config", k)
		}
	}
}

// norm makes "`[5060]`", "`5060`" and "5060" comparable.
func norm(s string) string {
	return strings.NewReplacer("`", "", "[", "", "]", "", "\"", "", " ", "").Replace(s)
}

// Requirements: 001/FR-026
func TestRestartChangesAndRedaction(t *testing.T) {
	a := parse(t, minimal, nil)
	b := parse(t, minimal, nil)
	b.Limits.Dialogs = 10
	b.Queue.MaxBytes = 1 << 20 // sighup
	b.Capture.Interfaces = []string{"eth1"}
	if got := RestartChanges(a, b); !slices.Equal(got, []string{"capture.interfaces", "limits.dialogs"}) {
		t.Errorf("RestartChanges = %v", got)
	}
	a.Enrollment.Token = "secret-token"
	a.HEP.Destinations = []HEPDestination{{Name: "h", Password: "pw"}}
	r := Redacted(a)
	if r.Enrollment.Token != "(redacted)" || r.HEP.Destinations[0].Password != "(redacted)" || a.HEP.Destinations[0].Password != "pw" {
		t.Errorf("redaction: %+v / original %+v", r.HEP, a.HEP)
	}
	if _, ok := reflect.TypeFor[Config]().FieldByName("Enrollment"); !ok {
		t.Fatal("no Enrollment")
	}
}

// Requirements: 001/FR-026
func TestSizesAndRanges(t *testing.T) {
	for in, want := range map[string]Bytes{"65536": 65536, "64KiB": 65536, "8MiB": 8 << 20, "1GiB": 1 << 30, "12B": 12} {
		if got, err := ParseBytes(in); err != nil || got != want {
			t.Errorf("ParseBytes(%q) = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "-1", "1TB", "x"} {
		if _, err := ParseBytes(in); err == nil {
			t.Errorf("ParseBytes(%q) accepted", in)
		}
	}
	if Bytes(8<<20).String() != "8MiB" || Bytes(1000).String() != "1000" {
		t.Error("Bytes.String")
	}
	if r, err := ParsePortRange("5004"); err != nil || r != (PortRange{5004, 5004}) {
		t.Errorf("single port: %v %v", r, err)
	}
}
