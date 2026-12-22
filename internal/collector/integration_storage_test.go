// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage && !integration

package collector

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

const killedWriter = "AZTARN_TEST_KILLED_WRITER"

func TestMain(m *testing.M) {
	if dsn := os.Getenv(killedWriter); dsn != "" {
		os.Exit(writeUntilKilled(dsn))
	}
	pg.Main(m)
}

// proxy stands between the collector and the database, and can take the
// network away.
type proxy struct {
	ln            net.Listener
	network, addr string

	mu    sync.Mutex
	down  bool
	conns map[net.Conn]bool
}

// newProxy returns the DSNs of r through a proxy.
func newProxy(t *testing.T, r pg.Roles) (*proxy, pg.Roles) {
	t.Helper()
	c, err := pgconn.ParseConfig(r.Admin)
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{conns: map[net.Conn]bool{}}
	p.network, p.addr = pgconn.NetworkAddress(c.Host, c.Port)
	if p.ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.ln.Close(); p.set(true) })
	go func() {
		for {
			in, err := p.ln.Accept()
			if err != nil {
				return
			}
			go p.serve(in)
		}
	}()
	through := func(dsn string) string {
		c, err := pgconn.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		u := url.URL{Scheme: "postgres", User: url.UserPassword(c.User, c.Password), Host: p.ln.Addr().String(), Path: "/" + c.Database, RawQuery: "sslmode=disable"}
		return u.String()
	}
	r.Writer, r.Reader, r.Maintenance = through(r.Writer), through(r.Reader), through(r.Maintenance)
	return p, r
}

func (p *proxy) serve(in net.Conn) {
	defer in.Close()
	out, err := net.Dial(p.network, p.addr)
	if err != nil {
		return
	}
	defer out.Close()
	p.mu.Lock()
	if p.down {
		p.mu.Unlock()
		return
	}
	p.conns[in], p.conns[out] = true, true
	p.mu.Unlock()
	go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
	_, _ = io.Copy(in, out)
	p.mu.Lock()
	delete(p.conns, in)
	delete(p.conns, out)
	p.mu.Unlock()
}

// set cuts every connection and refuses new ones, or allows them again.
func (p *proxy) set(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
	if down {
		for c := range p.conns {
			_ = c.Close()
		}
	}
}

// postgresConfig is testConfig with the database r.
func postgresConfig(t *testing.T, r pg.Roles) (*config.Config, string) {
	t.Helper()
	cfg, path := testConfig(t, "")
	t.Setenv("AZTARN_TEST_WRITER", r.Writer)
	t.Setenv("AZTARN_TEST_READER", r.Reader)
	t.Setenv("AZTARN_TEST_MAINTENANCE", r.Maintenance)
	cfg.Storage.Backend = config.BackendPostgres
	p := &cfg.Storage.Postgres
	p.Writer.DSNEnv, p.Reader.DSNEnv, p.Maintenance.DSNEnv = "AZTARN_TEST_WRITER", "AZTARN_TEST_READER", "AZTARN_TEST_MAINTENANCE"
	p.Roles.Writer, p.Roles.Reader = r.WriterRole, r.ReaderRole
	cfg.Timeouts.CloseGrace = config.Duration(200 * time.Millisecond)
	return cfg, path
}

func serve(t *testing.T, cfg *config.Config, path string) (*Runtime, *syncBuf, func()) {
	t.Helper()
	logs := &syncBuf{}
	rt, err := New(cfg, path, logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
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

func count(t *testing.T, dsn, sql string, args ...any) int {
	t.Helper()
	c, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	var n int
	if err := c.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Without its storage the collector ends with status 1 and opens no port.
//
// Requirements: 003/FR-034, 003/FR-036
func TestStorageAtStart(t *testing.T) {
	r := pg.NewRoles(t)
	refused := func(name string, code errcode.Code, change func(*config.Config)) {
		t.Helper()
		cfg, path := postgresConfig(t, r)
		change(cfg)
		// A port that is taken shows that no listener was tried first.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		cfg.Agents.Listen, cfg.Observe.Listen = ln.Addr().String(), ln.Addr().String()
		var stderr syncBuf
		exit := Run(t.Context(), &cli.Env{Stdout: io.Discard, Stderr: &stderr, Loc: i18n.For("en")}, cfg, path)
		if exit != cli.CollectorExitRuntime || !strings.Contains(stderr.String(), code.ID()) {
			t.Errorf("%s: exit %d\n%s", name, exit, stderr.String())
		}
		if p, _ := pgconn.ParseConfig(r.Writer); strings.Contains(stderr.String(), p.Password) {
			t.Errorf("%s: the password is in the log", name)
		}
	}
	refused("database down", errcode.StorageUnreachable, func(*config.Config) {
		t.Setenv("AZTARN_TEST_WRITER", "postgres://aztarn@127.0.0.1:1/aztarn?sslmode=disable")
	})
	refused("no maintenance credential", errcode.StorageMigrationsPending, func(c *config.Config) { c.Storage.Postgres.Maintenance.DSNEnv = "" })

	cfg, path := postgresConfig(t, r)
	_, logs, stop := serve(t, cfg, path)
	refused("second collector", errcode.StorageOtherWriter, func(*config.Config) {})
	stop()
	if !strings.Contains(logs.String(), "storage opened") {
		t.Errorf("log:\n%s", logs.String())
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

// While the database is away, the live view goes on, closed calls wait in
// the bounded queue and /readyz names the sink. Afterwards every call is
// stored once.
//
// Requirements: 003/FR-006, 003/FR-030, 003/FR-034
func TestStorageOutage(t *testing.T) {
	db := pg.NewRoles(t)
	p, through := newProxy(t, db)
	cfg, path := postgresConfig(t, through)
	rt, logs, stop := serve(t, cfg, path)
	sub, err := rt.Hub.Subscribe(live.Filter{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan string, 1000)
	go func() {
		for ev := range sub.C {
			seen <- string(ev.Type)
		}
	}()
	ready := func() (int, string) {
		resp, err := http.Get("http://" + rt.Observe.Addr().String() + "/readyz")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	stored := func() int { return count(t, db.Admin, "SELECT count(*) FROM calls.call") }
	const calls = 40
	send := func(phase string) {
		for i := range calls {
			busyCall(t, rt, phase+"-"+strconv.Itoa(i)+"@example.com")
		}
	}

	send("before")
	eventually(t, "calls stored before the outage", func() bool { return stored() == calls })
	st := rt.StatusView().Storage
	if want := storage.DateOf(time.Now()).Add(cfg.Storage.Maintenance.PrepareDays).String(); st.State != StorageReady || st.Schema != postgres.KnownSchema() ||
		st.PreparedUntil != want || st.Days[storage.TypeCall] != 1 || st.Bytes == nil || *st.Bytes == 0 {
		t.Errorf("status %+v, want days until %s", st, want)
	}

	diag, err := json.Marshal(rt.DiagView())
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := pgconn.ParseConfig(db.Writer); !strings.Contains(string(diag), `"backend":"postgres"`) || strings.Contains(string(diag), c.Password) {
		t.Error("the diagnostic bundle has no storage, or has a credential")
	}

	p.set(true)
	for len(seen) > 0 {
		<-seen
	}
	send("during")
	eventually(t, "calls waiting in the queue", func() bool { return rt.Queue.Failing() && rt.Queue.Len() >= calls })
	if code, body := ready(); code != http.StatusServiceUnavailable || !strings.Contains(body, "sink") {
		t.Errorf("/readyz during the outage: %d %s", code, body)
	}
	if len(seen) < calls {
		t.Errorf("%d live events during the outage", len(seen))
	}
	if st := rt.StatusView().Storage; st.State != StorageUnavailable {
		t.Errorf("status during the outage: %+v", st)
	}
	if n := rt.Metrics.Counter("collector_storage_retries_total", "unavailable").Value(); n == 0 {
		t.Error("no retry counted")
	}
	if l := logs.String(); !strings.Contains(l, "AZ-1160") || !strings.Contains(l, `"reason":"unavailable"`) {
		t.Errorf("no event with its reason:\n%s", l)
	}

	p.set(false)
	send("after")
	eventually(t, "every call stored", func() bool { return stored() == 3*calls })
	eventually(t, "ready again", func() bool { code, _ := ready(); return code == http.StatusOK })
	stop()
	if n := count(t, db.Admin, "SELECT count(DISTINCT call_id) FROM calls.call"); n != 3*calls || stored() != n {
		t.Errorf("%d different calls in %d rows, want %d", n, stored(), 3*calls)
	}
	if n := count(t, db.Admin, "SELECT count(*) FROM calls.call_detail WHERE block IS NOT NULL"); n != 3*calls {
		t.Errorf("%d details", n)
	}
	if n := count(t, db.Admin, "SELECT coalesce(sum(count), 0) FROM calls.minute_aggregate"); n != 3*calls {
		t.Errorf("the aggregates count %d calls", n)
	}
	if n := rt.Metrics.Counter("collector_drops_total", writeq.ReasonQueueFull).Value() + rt.Metrics.Counter("collector_drops_total", writeq.ReasonShutdownTimeout).Value(); n != 0 {
		t.Errorf("%d records dropped", n)
	}
}

const killBatch = 500

func killedCall(batch, i int) *writeq.CallRecord {
	now := time.Now()
	r := &writeq.CallRecord{Day: storage.DateOf(now), CallID: strconv.Itoa(batch), CloseReason: "bye", FirstAt: now, LastAt: now, Nodes: []string{"edge-a"}, Detail: make([]byte, 4096)}
	binary.BigEndian.PutUint32(r.UUID[0:], uint32(batch))
	binary.BigEndian.PutUint32(r.UUID[4:], uint32(i))
	return r
}

func writeBatch(ctx context.Context, w storage.Writer, n int) error {
	batch := make([]writeq.Record, killBatch)
	for i := range batch {
		batch[i] = killedCall(n, i)
	}
	return w.Write(ctx, batch)
}

func writerOptions(dsn string) postgres.Options {
	return postgres.Options{DSN: func(postgres.Role) (string, error) { return dsn, nil }}
}

// writeUntilKilled is the child process: it writes batches and prints the
// number of each one that was confirmed.
func writeUntilKilled(dsn string) int {
	ctx := context.Background()
	w, err := postgres.OpenWriter(ctx, writerOptions(dsn))
	for n := 0; err == nil; n++ {
		if err = writeBatch(ctx, w, n); err == nil {
			fmt.Println(n)
		}
	}
	fmt.Println(err)
	return 1
}

// A killed process leaves each batch whole or absent, and the batch it was
// writing can be written again.
//
// Requirements: 003/FR-006
func TestStorageProcessKilled(t *testing.T) {
	db := pg.NewRoles(t)
	s, err := postgres.Open(t.Context(), postgres.Options{
		DSN: func(r postgres.Role) (string, error) {
			return map[postgres.Role]string{postgres.RoleWriter: db.Writer, postgres.RoleReader: db.Reader, postgres.RoleMaintenance: db.Maintenance}[r], nil
		},
		WriterRole: db.WriterRole, ReaderRole: db.ReaderRole,
	}, postgres.StartOptions{Maintain: true, Days: []storage.Date{storage.DateOf(time.Now()), storage.DateOf(time.Now()).Add(1)}})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	for round := range 5 {
		var cmd *exec.Cmd
		last := ""
		// The lock of the previous process may take a moment to go.
		eventually(t, "the child writes", func() bool {
			cmd = exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), killedWriter+"="+db.Writer)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			lines := bufio.NewScanner(out)
			for lines.Scan() {
				if last = lines.Text(); last == "2" {
					// A different moment of the next batch each time.
					time.Sleep(time.Duration(round) * 7 * time.Millisecond) //aztarn:allow-sleep picks the moment of the kill
					_ = cmd.Process.Kill()
				}
			}
			_ = cmd.Wait()
			_, err = strconv.Atoi(last)
			return err == nil
		})
		confirmed, _ := strconv.Atoi(last)
		eventually(t, "the session of the child ended", func() bool {
			return count(t, db.Admin, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name = 'aztarn writer'") == 0
		})
		if n := count(t, db.Admin, "SELECT count(*) FROM (SELECT FROM calls.call GROUP BY call_id HAVING count(*) <> $1) x", killBatch); n != 0 {
			t.Errorf("round %d: %d batches are not whole", round, n)
		}
		if n := count(t, db.Admin, "SELECT count(DISTINCT call_id) FROM calls.call"); n < confirmed+1 {
			t.Errorf("round %d: %d batches stored, %d were confirmed", round, n, confirmed+1)
		}
		w, err := postgres.OpenWriter(t.Context(), writerOptions(db.Writer))
		if err != nil {
			t.Fatal(err)
		}
		for n := range confirmed + 2 {
			if err := writeBatch(t.Context(), w, n); err != nil {
				t.Fatal(err)
			}
		}
		w.Close()
		if n := count(t, db.Admin, "SELECT count(*) FROM (SELECT FROM calls.call GROUP BY call_id HAVING count(*) <> $1) x", killBatch); n != 0 {
			t.Errorf("round %d: written again, %d batches are not whole", round, n)
		}
		eventually(t, "the lock is free", func() bool {
			return count(t, db.Admin, "SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())") == 0
		})
	}
}

// The running service prepares and drops days, and does so with or without
// the maintenance credential: without it a separate command does the work.
//
// Requirements: 003/FR-013, 003/FR-030, 003/FR-033, 003/FR-037
func TestStorageMaintenance(t *testing.T) {
	r := pg.NewRoles(t)
	cfg, path := postgresConfig(t, r)
	today := storage.DateOf(time.Now())
	old := today.Add(-20)
	m, err := postgres.OpenMaintenance(t.Context(), postgres.FromConfig(func() *config.Config { return cfg }, config.HostEnv(), clock.Real(), metrics.New()))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err := m.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := m.Prepare(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	state := func(typ storage.DayType, d storage.Date) (s string) {
		days, err := m.Days(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range days {
			if x.Type == typ && x.Day == d {
				s = string(x.State)
			}
		}
		return s
	}
	rt, logs, stop := serve(t, cfg, path)
	// 20 days: the detail has expired, the calls have not.
	if a, b := state(storage.TypeDetail, old), state(storage.TypeCall, old); a != "dropped" || b != "prepared" {
		t.Errorf("after the start: detail %s, calls %s", a, b)
	}
	if n := count(t, r.Admin, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name = 'aztarn maintenance'"); n != 1 { // the test's own
		t.Errorf("%d maintenance connections while nothing is due", n-1)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	y := strings.Replace(string(b), "{backend: memory}", "{backend: memory, retention: {calls: 10d, details: 10d}}", 1)
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Reload(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "calls dropped after the reload", func() bool { return state(storage.TypeCall, old) == "dropped" })
	if !strings.Contains(logs.String(), `"type":"call","day":"`+old.String()+`"`) {
		t.Errorf("the drop is not in the log:\n%s", logs.String())
	}
	eventually(t, "last maintenance in the status", func() bool {
		l := rt.StatusView().Storage.LastMaintenance
		return l != nil && l.Result == storage.JobOK
	})
	stop()

	// The service has no maintenance credential: it only watches.
	if err := m.Prepare(t.Context(), today.Add(-60)); err != nil {
		t.Fatal(err)
	}
	cfg, path = postgresConfig(t, r)
	cfg.Storage.Postgres.Maintenance.DSNEnv = ""
	t.Setenv("AZTARN_TEST_MAINTENANCE", "")
	rt, _, stop = serve(t, cfg, path)
	defer stop()
	eventually(t, "overdue maintenance recorded", func() bool {
		return slices.ContainsFunc(rt.Events.Recent(0), func(e observe.Event) bool {
			return e.Type == observe.EventMaintenanceOverdue && e.Reason == "expired_days"
		})
	})
	if s := state(storage.TypeCall, today.Add(-60)); s != "prepared" {
		t.Errorf("the service changed the day: %s", s)
	}

	// The command gets the credential on its own and works meanwhile. Its
	// user reads no other credential.
	dir := t.TempDir()
	file, conf := filepath.Join(dir, "dsn"), filepath.Join(dir, "collector.yaml")
	y = fmt.Sprintf("storage:\n  postgres:\n    writer: {dsn_env: AZTARN_TEST_UNSET}\n    reader: {dsn_env: AZTARN_TEST_UNSET}\n    roles: {writer: %s, reader: %s}\n  disk: {max_bytes: 1GiB}\n", r.WriterRole, r.ReaderRole)
	if err := errors.Join(os.WriteFile(file, []byte(r.Maintenance), 0o600), os.WriteFile(conf, []byte(y), 0o600)); err != nil {
		t.Fatal(err)
	}
	var out, stderr syncBuf
	exit := cli.Main(t.Context(), &cli.Env{Stdout: &out, Stderr: &stderr, Loc: i18n.For("en")}, []string{"storage", "maintain", "--maintenance-dsn-file", file, "--config", conf})
	if exit != cli.ExitOK || !strings.Contains(out.String(), "Dropped: call of "+today.Add(-60).String()) || state(storage.TypeCall, today.Add(-60)) != "dropped" {
		t.Errorf("exit %d\n%s%s", exit, out.String(), stderr.String())
	}
}
