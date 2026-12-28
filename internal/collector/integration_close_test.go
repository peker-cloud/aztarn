// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package collector

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

const closeKey = "close-integration-key"

type closeEnv struct {
	rt   *Runtime
	conn net.Conn
	logs *syncBuf
	stop func()
}

// startClose serves a collector taking keyed HEP over TCP from 127.0.0.1,
// with a 1 s close grace and further configuration lines.
func startClose(t *testing.T, sink writeq.CallSink, extra ...string) *closeEnv {
	t.Helper()
	t.Setenv("AZTARN_IT_CLOSE_KEY", closeKey)
	cfg, path := testConfig(t, `hep:
  listen: {tcp: "127.0.0.1:19064"}
  sources:
    - {name: edge-proxy, addresses: [127.0.0.1/32], node_ids: [2001], key_env: AZTARN_IT_CLOSE_KEY}
timeouts: {close_grace: 1s}
shutdown: {timeout: 5s}
`+strings.Join(extra, "\n"))
	cfg.HEP.Listen.TCP = "127.0.0.1:0"
	e := &closeEnv{logs: &syncBuf{}}
	rt, err := New(cfg, path, e.logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	if sink != nil {
		rt.Queue.SetSink(sink)
	}
	e.rt = rt
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	<-rt.StartedC()
	_, tcp, _ := rt.HEP.Addrs()
	if e.conn, err = net.Dial("tcp", tcp.String()); err != nil {
		t.Fatal(err)
	}
	stopped := false
	e.stop = func() {
		if stopped {
			return
		}
		stopped = true
		e.conn.Close()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() {
		e.stop()
		if t.Failed() {
			t.Logf("collector logs:\n%s", e.logs.String())
		}
	})
	return e
}

// callMessages are the messages of an answered call ended by a BYE.
func callMessages(id string) []string {
	head := func(cseq string, toTag bool) string {
		h := "Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK-" + id + "-" + strings.Fields(cseq)[1] + "\r\n" +
			"From: <sip:5550001@example.com>;tag=a1\r\nTo: <sip:5550002@example.org>"
		if toTag {
			h += ";tag=b1"
		}
		return h + "\r\nCall-ID: " + id + "\r\nCSeq: " + cseq + "\r\nContent-Length: 0\r\n\r\n"
	}
	return []string{
		"INVITE sip:5550002@example.org SIP/2.0\r\n" + head("1 INVITE", false),
		"SIP/2.0 200 OK\r\n" + head("1 INVITE", true),
		"ACK sip:5550002@example.org SIP/2.0\r\n" + head("1 ACK", true),
		"BYE sip:5550002@example.org SIP/2.0\r\n" + head("2 BYE", true),
		"SIP/2.0 200 OK\r\n" + head("2 BYE", true),
	}
}

func (e *closeEnv) send(t *testing.T, msgs ...string) {
	t.Helper()
	var b bytes.Buffer
	at := time.Now()
	for i, m := range msgs {
		b.Write(hepSIP(t, closeKey, at.Add(time.Duration(i)*time.Millisecond), m))
	}
	if _, err := e.conn.Write(b.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func callRecords(s *writeq.MemSink) map[string]*writeq.CallRecord {
	out := map[string]*writeq.CallRecord{}
	for _, r := range s.Records() {
		if c, ok := r.(*writeq.CallRecord); ok {
			out[c.CallID] = c
		}
	}
	return out
}

func readyz(t *testing.T, rt *Runtime) (int, string) {
	t.Helper()
	resp, err := http.Get("http://" + rt.Observe.Addr().String() + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// Calls are written once when they end, with their raw messages; a
// message after the close becomes a late addition.
//
// Requirements: 002/FR-011, 002/FR-012, 002/FR-016
func TestCollectorClose(t *testing.T) {
	e := startClose(t, nil)
	ids := []string{"close-1@example.com", "close-2@example.com", "close-3@example.com"}
	for _, id := range ids {
		e.send(t, callMessages(id)...)
	}
	var recs map[string]*writeq.CallRecord
	if !within(15*time.Second, func() bool { recs = callRecords(e.rt.Sink); return len(recs) == 3 }) {
		t.Fatalf("%d of 3 calls written", len(recs))
	}
	for _, id := range ids {
		r := recs[id]
		if r == nil || r.CloseReason != assembly.CloseBye || r.Hops != 5 || r.Outcome == nil || *r.Outcome != "answered" {
			t.Fatalf("record of %s: %+v", id, r)
		}
		d, err := calldetail.DecodeDetail(calldetail.Block{DictID: r.DetailDictID, Data: r.Detail})
		if err != nil {
			t.Fatal(err)
		}
		if got := string(d.GetHops()[0].GetObservations()[0].GetRaw()); got != callMessages(id)[0] {
			t.Errorf("raw INVITE of %s changed:\n%q", id, got)
		}
	}
	if e.rt.Metrics.Gauge("collector_active_calls").Value() != 0 {
		t.Error("calls still active")
	}

	e.send(t, callMessages(ids[0])[3]) // the BYE again
	var late *writeq.LateAddition
	if !within(5*time.Second, func() bool {
		for _, r := range e.rt.Sink.Records() {
			if l, ok := r.(*writeq.LateAddition); ok {
				late = l
			}
		}
		return late != nil
	}) {
		t.Fatal("no late addition")
	}
	if late.CallUUID != recs[ids[0]].UUID || len(callRecords(e.rt.Sink)) != 3 {
		t.Errorf("late addition for %v; %d call records", late.CallUUID, len(callRecords(e.rt.Sink)))
	}
}

// With the sink down, /readyz names it and records wait in the queue;
// when it recovers, every call is stored exactly once.
//
// Requirements: 002/FR-015, 002/FR-023
func TestCollectorSinkDown(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	mem := writeq.NewMemSink(0)
	e := startClose(t, &writeq.SlowSink{Sink: mem, Fail: down.Load})
	for i := range 5 {
		e.send(t, callMessages("down-"+strconv.Itoa(i)+"@example.com")...)
	}
	if !within(15*time.Second, func() bool {
		code, body := readyz(t, e.rt)
		return code == 503 && strings.Contains(body, `"sink"`)
	}) {
		t.Fatal("/readyz did not report the sink")
	}
	if len(callRecords(mem)) != 0 {
		t.Fatal("written while the sink was down")
	}
	down.Store(false)
	if !within(45*time.Second, func() bool { return len(callRecords(mem)) == 5 }) {
		t.Fatalf("%d of 5 calls written after recovery", len(callRecords(mem)))
	}
	for _, r := range callRecords(mem) {
		if n := mem.Stored(r.Keys()[0]); n != 1 {
			t.Errorf("call %s stored %d times", r.CallID, n)
		}
	}
	if !within(5*time.Second, func() bool { code, _ := readyz(t, e.rt); return code == 200 }) {
		t.Error("/readyz not back to 200")
	}
}

// countSink counts call records and keeps nothing.
type countSink struct{ calls atomic.Int64 }

func (s *countSink) Write(_ context.Context, b []writeq.Record) error {
	for _, r := range b {
		if _, ok := r.(*writeq.CallRecord); ok {
			s.calls.Add(1)
		}
	}
	return nil
}
func (*countSink) Ready(context.Context) error { return nil }

// rssBytes is the resident set size of this process.
func rssBytes(t *testing.T) int64 {
	t.Helper()
	f, err := os.Open("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "VmRSS:"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			return kb << 10
		}
	}
	t.Fatal("no VmRSS")
	return 0
}

// 10,000 calls are written and their memory released (SC-003): the live
// heap after a forced GC returns within 10 % of its pre-burst level; RSS
// is logged (research R-18). The closed legs that correlation keeps for its
// window are not counted: they have their own bound (007 FR-021).
//
// Requirements: 002/FR-011, 002/FR-016
func TestCollectorBurst(t *testing.T) {
	sink := &countSink{}
	e := startClose(t, sink)
	// settle forces a GC and returns the live heap and the RSS.
	kept := e.rt.Metrics.Gauge("collector_correlation_bytes")
	settle := func() (int64, int64) {
		runtime.GC()
		debug.FreeOSMemory()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc) - int64(kept.Value()), rssBytes(t)
	}
	// The pre-burst level is that of a collector carrying traffic: 2,000
	// calls stay open throughout (answered, within timeouts.no_media),
	// and 1,000 more warm up encoders, pools and maps. At a cold start the
	// Go runtime's own span metadata after the burst peak alone exceeds
	// 10 % of the process, which is why the live heap is the measure.
	const open, warm = 2_000, 1_000
	for i := 0; i < open; i += 100 {
		var msgs []string
		for j := range 100 {
			msgs = append(msgs, callMessages("open-" + strconv.Itoa(i+j) + "@example.com")[:3]...)
		}
		e.send(t, msgs...)
	}
	if !within(30*time.Second, func() bool { return e.rt.Metrics.Gauge("collector_active_calls").Value() == open }) {
		t.Fatalf("%v of %d calls open", e.rt.Metrics.Gauge("collector_active_calls").Value(), open)
	}
	burst := func(prefix string, n int) {
		for i := 0; i < n; i += 100 {
			var msgs []string
			for j := range 100 {
				msgs = append(msgs, callMessages(prefix+strconv.Itoa(i+j)+"@example.com")...)
			}
			e.send(t, msgs...)
		}
	}
	burst("warm-", warm)
	if !within(30*time.Second, func() bool { return sink.calls.Load() == warm }) {
		t.Fatalf("%d of %d warm-up calls written", sink.calls.Load(), warm)
	}
	// What the findings so far keep of an open call is not of the burst.
	looks := e.rt.Metrics.Histogram("collector_analysis_seconds", "live")
	if !within(60*time.Second, func() bool { return looks.Count() >= open }) {
		t.Fatalf("%d looks at %d open calls", looks.Count(), open)
	}
	time.Sleep(3 * time.Second) //aztarn:allow-sleep lets the shards compact their maps after the warm-up
	base, baseRSS := settle()
	memLog := func(when string) {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		t.Logf("%s: heap in use %d KiB, idle not released %d KiB, stacks %d KiB, other sys %d KiB, goroutines %d", when,
			m.HeapInuse>>10, (m.HeapIdle-m.HeapReleased)>>10, m.StackInuse>>10, (m.Sys-m.HeapSys-m.StackSys)>>10, runtime.NumGoroutine())
	}
	memLog("baseline")

	const calls = 10_000
	burst("burst-", calls)
	if !within(60*time.Second, func() bool { return sink.calls.Load() == warm+calls }) {
		t.Fatalf("%d of %d calls written", sink.calls.Load()-warm, calls)
	}
	last := time.Now()
	var heap, rss int64
	if !within(60*time.Second, func() bool { heap, rss = settle(); return heap <= base+base/10 }) {
		t.Errorf("live heap %d KiB, pre-burst %d KiB, 60 s after the last close", heap>>10, base>>10)
	}
	memLog("after")
	t.Logf("kept to correlate %d KiB", int64(kept.Value())>>10)
	t.Logf("live heap %d → %d KiB, RSS %d → %d KiB (%v after the last close)", base>>10, heap>>10, baseRSS>>10, rss>>10, time.Since(last).Round(time.Second))
	if n := e.rt.Metrics.Gauge("collector_active_calls").Value(); n != open {
		t.Errorf("%v calls open after the burst, want %d", n, open)
	}
	if n := e.rt.Metrics.Counter("collector_drops_total", writeq.ReasonQueueFull).Value(); n != 0 {
		t.Errorf("%d records dropped", n)
	}
}

// A stop closes active calls with collector_shutdown and writes them
// within shutdown.timeout.
//
// Requirements: 002/FR-030
func TestCollectorStop(t *testing.T) {
	e := startClose(t, nil)
	for i := range 3 {
		e.send(t, callMessages("stop-" + strconv.Itoa(i) + "@example.com")[0])
	}
	if !within(5*time.Second, func() bool { return e.rt.Metrics.Gauge("collector_active_calls").Value() == 3 }) {
		t.Fatal("calls not active")
	}
	start := time.Now()
	e.stop()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("stop took %v", d)
	}
	recs := callRecords(e.rt.Sink)
	if len(recs) != 3 {
		t.Fatalf("%d of 3 calls written", len(recs))
	}
	for id, r := range recs {
		if r.CloseReason != assembly.CloseShutdown || r.Outcome != nil {
			t.Errorf("%s: reason %q outcome %v", id, r.CloseReason, r.Outcome)
		}
	}
	if n := e.rt.Metrics.Counter("collector_drops_total", writeq.ReasonShutdownTimeout).Value(); n != 0 {
		t.Errorf("%d records not written", n)
	}
}
