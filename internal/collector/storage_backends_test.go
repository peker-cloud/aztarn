// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// testDB is an empty storage of one kind. The checks that take one hold for
// every kind: integration_disk_test.go runs them on PostgreSQL and
// standalone_test.go on SQLite.
type testDB struct {
	// config is testConfig with this storage.
	config func(t *testing.T) (*config.Config, string)
	// open opens it without a collector, with today and d prepared.
	open func(t *testing.T, cfg *config.Config, d storage.Date) (storage.Writer, func())
	size func(t *testing.T, cfg *config.Config) int64
	// sum adds expr over the rows of a table that fulfil where, also while
	// a collector runs.
	sum func(t *testing.T, expr, table, where string) int
}

func serve(t *testing.T, cfg *config.Config, path string) (*Runtime, *syncBuf, func()) {
	t.Helper()
	logs := &syncBuf{}
	rt, err := New(cfg, path, logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	rt.volume = halfFree
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	select {
	case <-rt.StartedC():
	case err := <-done:
		cancel()
		t.Fatalf("not started: %v\n%s", err, logs.String())
	}
	stop := sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(stop)
	return rt, logs, stop
}

// eventually waits longer than waitUntil: a retry can take several
// seconds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(45 * time.Second); !cond(); {
		if time.Now().After(end) {
			t.Fatalf("not reached: %s", what)
		}
		time.Sleep(50 * time.Millisecond) //aztarn:allow-sleep waits for a real database
	}
}

func routeSIP(t *testing.T, rt *Runtime, src, dst, raw string) {
	t.Helper()
	it, err := ingest.NewSIP(ingest.SourceAgent, "edge-a", time.Now().UnixNano(), netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst), agentv1.Transport_TRANSPORT_UDP, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Router.Route(context.Background(), it); err != nil {
		t.Fatal(err)
	}
}

// busyCall routes a call that ends at once with 486.
func busyCall(t *testing.T, rt *Runtime, id string) {
	t.Helper()
	routeInvite(t, rt, id)
	const a, b = "192.0.2.10:5060", "198.51.100.20:5060"
	head := "Via: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-" + id + "\r\nFrom: <sip:5550001@example.com>;tag=f\r\nTo: <sip:5550002@example.org>;tag=t\r\nCall-ID: " + id + "\r\n"
	routeSIP(t, rt, b, a, "SIP/2.0 486 Busy Here\r\n"+head+"CSeq: 1 INVITE\r\nContent-Length: 0\r\n\r\n")
	routeSIP(t, rt, a, b, "ACK sip:5550002@example.org SIP/2.0\r\n"+head+"CSeq: 1 ACK\r\nContent-Length: 0\r\n\r\n")
}

func killedCall(batch, i int) *writeq.CallRecord {
	now := time.Now()
	r := &writeq.CallRecord{Day: storage.DateOf(now), CallID: strconv.Itoa(batch), CloseReason: "bye", FirstAt: now, LastAt: now, Nodes: []string{"edge-a"}, Detail: make([]byte, 4096)}
	binary.BigEndian.PutUint32(r.UUID[0:], uint32(batch))
	binary.BigEndian.PutUint32(r.UUID[4:], uint32(i))
	return r
}

// halfFree stands for the volume of the test machine, which may have less
// free space than the limit.
func halfFree(string) (storage.Volume, error) { return storage.Volume{Free: 500, Total: 1000}, nil }

func readyBody(t *testing.T, rt *Runtime) string {
	t.Helper()
	resp, err := http.Get("http://" + rt.Observe.Addr().String() + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func eventsOf(rt *Runtime, typ observe.EventType) (out []observe.Event) {
	for _, e := range rt.Events.Recent(0) {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// At the free-space threshold nothing is written: the condition is
// reported, live calls go on, the full queue drops its oldest records, and
// writes resume by themselves.
func checkDiskFull(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	cfg.Storage.Disk.Path, cfg.Storage.Disk.MinFreePct = t.TempDir(), 10 // not that of the environment
	cfg.WriteQ.MaxBytes = 16 << 10
	var free atomic.Uint64
	rt, err := New(cfg, path, &syncBuf{}, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	rt.volume = func(p string) (storage.Volume, error) {
		if p != cfg.Storage.Disk.Path {
			t.Errorf("measured %s", p)
		}
		return storage.Volume{Free: free.Load(), Total: 1000}, nil
	}
	free.Store(500)
	stop := serveRuntime(t, rt)
	stored := func() int { return db.sum(t, "1", "call", "true") }
	busyCall(t, rt, "before@example.com")
	eventually(t, "a call stored", func() bool { return stored() == 1 })
	sub, err := rt.Hub.Subscribe(nil, access.Everything())
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan struct{}, 10_000)
	go func() {
		for range sub.C {
			seen <- struct{}{}
		}
	}()

	free.Store(95) // 9.5 %
	eventually(t, "writes paused", func() bool { return rt.disk.Paused() })
	const calls = 60
	for i := range calls {
		busyCall(t, rt, "paused-"+strconv.Itoa(i)+"@example.com")
	}
	full := rt.Metrics.Counter("collector_drops_total", writeq.ReasonQueueFull)
	eventually(t, "the oldest records dropped", func() bool { return full.Value() > 0 })
	eventually(t, "a refused batch", func() bool {
		return rt.Metrics.Counter("collector_storage_retries_total", "paused").Value() > 0
	})
	if n := stored(); n != 1 {
		t.Errorf("%d calls stored while writes are paused", n)
	}
	if b := readyBody(t, rt); !strings.Contains(b, `"storage_paused"`) || strings.Contains(b, `"sink"`) {
		t.Errorf("/readyz: %s", b)
	}
	if len(seen) < calls {
		t.Errorf("%d live events while writes are paused", len(seen))
	}
	if e := eventsOf(rt, observe.EventStoragePaused); len(e) != 1 || e[0].Value != 9.5 || e[0].Threshold != 10 {
		t.Errorf("AZ-1210: %+v", e)
	}
	if e := eventsOf(rt, observe.EventSinkFailing); len(e) != 0 {
		t.Errorf("AZ-1160: %+v", e)
	}
	if st := rt.StatusView().Storage; st.State != StoragePaused || *st.FreePct != 9.5 || st.MinFreePct != 10 {
		t.Errorf("status %+v", st)
	}

	free.Store(200)
	start := time.Now()
	eventually(t, "writes resumed", func() bool { return rt.Queue.Len() == 0 && stored() > 1 })
	if d := time.Since(start); d > time.Minute {
		t.Errorf("writes resumed after %s", d)
	}
	if b := readyBody(t, rt); strings.Contains(b, "storage_paused") {
		t.Errorf("/readyz after the pause: %s", b)
	}
	stop()
}

// The size limit pauses writes; a shorter retention, applied by a reload,
// drops the days that are now expired and writes resume without a restart.
func checkDiskReload(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	old := storage.DateOf(time.Now()).Add(-6)
	size := fillDay(t, db, cfg, old)
	cfg.Storage.Disk.MaxBytes = config.Bytes(size)
	rt, err := New(cfg, path, &syncBuf{}, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	rt.volume = halfFree
	stop := serveRuntime(t, rt)
	defer stop()
	if e := eventsOf(rt, observe.EventStoragePaused); len(e) != 1 || e[0].Unit != "bytes" || e[0].Threshold != float64(size) {
		t.Fatalf("AZ-1210 at the start: %+v", e)
	}
	busyCall(t, rt, "waiting@example.com")
	eventually(t, "the call waits", func() bool { return rt.Queue.Len() > 0 })
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	y := strings.Replace(string(b), "{backend: memory}", "{backend: memory, disk: {max_bytes: "+strconv.FormatInt(size, 10)+"}, retention: {details: 2d}}", 1)
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Reload(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	eventually(t, "the call stored", func() bool {
		return db.sum(t, "1", "call", "call_id = 'waiting@example.com'") == 1
	})
	if d := time.Since(start); d > time.Minute {
		t.Errorf("writes resumed after %s", d)
	}
	if e := eventsOf(rt, observe.EventEarlyDrop); len(e) != 0 {
		t.Errorf("early drops: %+v", e)
	}
}

// With early dropping on, the service drops the oldest day itself.
func checkDiskEarlyDrop(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	old := storage.DateOf(time.Now()).Add(-6)
	size := fillDay(t, db, cfg, old)
	cfg.Storage.Disk.MaxBytes = config.Bytes(size)
	cfg.Storage.Disk.EarlyDrop, cfg.Storage.Disk.EarlyDropMinDays = true, 1
	rt, err := New(cfg, path, &syncBuf{}, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	rt.volume = halfFree
	stop := serveRuntime(t, rt)
	defer stop()
	eventually(t, "writes resumed", func() bool { return !rt.disk.Paused() })
	e := eventsOf(rt, observe.EventEarlyDrop)
	if len(e) != 1 || e[0].Subject != "detail "+old.String() || e[0].Threshold != float64(size) || e[0].Value < e[0].Threshold {
		t.Errorf("AZ-1214: %+v", e)
	}
	if n := db.sum(t, "1", "storage_day", "day = '"+old.String()+"' AND type = 'detail' AND drop_reason = 'early'"); n != 1 {
		t.Error("the reason is not in the days")
	}
	if n := db.sum(t, "1", "call", "true"); n != 100 {
		t.Errorf("%d rows, want 100: only the detail had to go", n)
	}
}

// fillDay stores 100 calls with large details in d and returns the size of
// everything stored.
func fillDay(t *testing.T, db *testDB, cfg *config.Config, d storage.Date) int64 {
	t.Helper()
	w, done := db.open(t, cfg, d)
	for i := range 100 {
		r := killedCall(1, i)
		r.Day, r.FirstAt, r.LastAt = d, d.Time().Add(time.Hour), d.Time().Add(time.Hour)
		r.Detail = make([]byte, 64<<10)
		_, _ = rand.Read(r.Detail)
		if err := w.Write(t.Context(), []writeq.Record{r}); err != nil {
			t.Fatal(err)
		}
	}
	done()
	return db.size(t, cfg)
}

// A complete non-INVITE transaction of a HEP source is stored when the key
// is on, and the counts per minute are the same as without it.
func checkStoreNonInvite(t *testing.T, db *testDB) {
	counts := map[bool]int{}
	for _, on := range []bool{false, true} {
		cfg, path := db.config(t)
		cfg.NonInvite.StoreFull = on
		rt, err := New(cfg, path, &syncBuf{}, clock.Real())
		if err != nil {
			t.Fatal(err)
		}
		rt.volume = halfFree
		stop := serveRuntime(t, rt)
		const a, b = "192.0.2.10:5060", "198.51.100.20:5060"
		id := "options-" + strconv.FormatBool(on) + "@example.com"
		head := "Via: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-" + id + "\r\nFrom: <sip:5550001@example.com>;tag=f\r\nTo: <sip:5550002@example.org>\r\nCall-ID: " + id + "\r\nCSeq: 1 OPTIONS\r\nContent-Length: 0\r\n\r\n"
		for _, m := range [][3]string{{a, b, "OPTIONS sip:example.org SIP/2.0\r\n"}, {b, a, "SIP/2.0 200 OK\r\n"}, {a, b, "OPTIONS sip:example.org SIP/2.0\r\n"}} {
			it, err := ingest.NewSIP(ingest.SourceHEP, "hep-a", time.Now().UnixNano(), netip.MustParseAddrPort(m[0]), netip.MustParseAddrPort(m[1]), agentv1.Transport_TRANSPORT_UDP, []byte(m[2]+head))
			if err != nil {
				t.Fatal(err)
			}
			if err := rt.Router.Route(context.Background(), it); err != nil {
				t.Fatal(err)
			}
		}
		stop() // flushes the counts of the open minute
		sum := db.sum(t, "count", "non_invite_aggregate", "true")
		counts[on] = sum - counts[false]
		want := 0
		if on {
			want = 1
		}
		if n := db.sum(t, "1", "non_invite_tx", "method = 'OPTIONS' AND final_status = 200 AND messages = 2 AND end_at IS NOT NULL AND length(block) > 0"); n != want {
			t.Errorf("store_full %v: %d transactions, want %d", on, n, want)
		}
	}
	if counts[false] != 3 || counts[true] != 3 {
		t.Errorf("messages counted: %v, want 3 each", counts)
	}
}

// serveRuntime runs rt until stop is called.
func serveRuntime(t *testing.T, rt *Runtime) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	select {
	case <-rt.StartedC():
	case err := <-done:
		cancel()
		t.Fatalf("not started: %v", err)
	}
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}
	t.Cleanup(stop)
	return stop
}
