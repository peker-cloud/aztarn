// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
)

const reloadCall = "INVITE sip:bob@example.org SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK-@@\r\n" +
	"From: <sip:alice@example.com>;tag=a\r\nTo: <sip:bob@example.org>\r\nCall-ID: @@@example.com\r\nCSeq: 1 INVITE\r\nContent-Length: 0\r\n\r\n"

// A reload applies the sighup keys to a running collector without
// dropping the calls in progress: a rotated HEP key, a new source, caps,
// timeouts, thresholds and the log level. Restart keys keep their value.
//
// Requirements: 002/FR-031
func TestReloadAppliesWithoutDroppingCalls(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "hep.key")
	writeKey := func(k string) {
		if err := os.WriteFile(keyFile, []byte(k+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeKey("first-key")
	sources := "hep:\n  listen: {tcp: '127.0.0.1:19064'}\n  sources:\n    - {name: edge-proxy, addresses: [127.0.0.1/32], key_file: '" + filepath.ToSlash(keyFile) + "'}\n"
	cfg, path := testConfig(t, sources)
	cfg.HEP.Listen.TCP = "127.0.0.1:0"
	base, _ := os.ReadFile(path)
	var logs syncBuf
	rt, err := New(cfg, path, &logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case <-rt.StartedC():
	case err := <-done:
		t.Fatalf("not started: %v\n%s", err, logs.String())
	}
	_, tcp, _ := rt.HEP.Addrs()
	conn, err := net.Dial("tcp", tcp.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	send := func(key, id string) {
		if _, err := conn.Write(hepSIP(t, key, time.Now(), strings.ReplaceAll(reloadCall, "@@", id))); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(what string, cond func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !cond(); {
			if time.Now().After(end) {
				t.Fatalf("%s\n%s", what, logs.String())
			}
			time.Sleep(5 * time.Millisecond) //aztarn:allow-sleep polls a collector running on real sockets
		}
	}
	calls := func() int {
		rows, _ := rt.Hub.Query(nil, access.Everything(), 10)
		return len(rows)
	}
	refused := func() uint64 { return rt.Metrics.Counter("collector_hep_refused_total", "hep_wrong_key").Value() }
	send("first-key", "one")
	wait("first call not assembled", func() bool { return calls() == 1 })

	// The key rotates; the open connection and the call stay.
	writeKey("second-key")
	next := strings.Replace(string(base), "assembly: {shards: 1}", "assembly: {shards: 1, dedup_window: 3s}", 1) +
		"agents: {listen: ':9999', max_connections: 7}\nlimits: {active_calls: 50}\ntimeouts: {unanswered: 1s}\n" +
		"clock: {offset_threshold: 80ms}\nlog: {level: debug}\nobserve: {ready_queue_pct: 60}\n"
	next = strings.Replace(next, "observe: {listen: '127.0.0.1:19062'}\n", "", 1)
	if err := os.WriteFile(path, []byte(next), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := rt.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if calls() != 1 {
		t.Fatal("the reload dropped a call")
	}
	if got.Agents.Listen != cfg.Agents.Listen || got.Observe.Listen != cfg.Observe.Listen {
		t.Errorf("restart keys changed: %s %s", got.Agents.Listen, got.Observe.Listen)
	}
	for _, key := range []string{"agents.listen", "observe.listen", "hep.listen.tcp"} {
		if !strings.Contains(logs.String(), `"code":"AZ-1142","key":"`+key+`"`) {
			t.Errorf("no AZ-1142 line for %s", key)
		}
	}
	if rt.level.Level() != slog.LevelDebug || rt.Config().Observe.ReadyQueuePct != 60 || rt.StatusView().Calls.Cap != 50 {
		t.Errorf("level %v, config %+v", rt.level.Level(), rt.Config().Observe)
	}
	send("first-key", "refused")
	wait("the previous key is still accepted", func() bool { return refused() == 1 })
	send("second-key", "two")
	wait("the new key is not accepted", func() bool {
		rows, _ := rt.Hub.Query(liveQuery(t, "callid:*two@*"), access.Everything(), 10)
		return len(rows) == 1
	})
	// The new unanswered timeout closes both calls, also the older one.
	wait("the new timeout does not apply to open calls", func() bool { return calls() == 0 })

	// An unreadable key refuses the reload as a whole.
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Reload(); err == nil || rt.Config() != got {
		t.Errorf("reload without the key file: %v", err)
	}
	send("second-key", "three")
	wait("the running key was lost", func() bool { return calls() == 1 })
}

// The flow index follows limits.active_calls.
//
// Requirements: 002/FR-031
func TestReloadFlowCap(t *testing.T) {
	cfg, path := testConfig(t, "limits: {active_calls: 1}\n")
	rt, err := New(cfg, path, &syncBuf{}, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	add := func(port uint16) bool {
		return rt.Router.Flows().Add(netip.AddrPortFrom(netip.MustParseAddr("192.0.2.10"), port), 0)
	}
	for p := range uint16(4) {
		if !add(10000 + p) {
			t.Fatal("index full below four endpoints per call")
		}
	}
	if add(10004) {
		t.Fatal("index above its cap")
	}
	y, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(y), "active_calls: 1", "active_calls: 2", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Reload(); err != nil {
		t.Fatal(err)
	}
	if !add(10004) {
		t.Error("the raised cap does not apply")
	}
}
