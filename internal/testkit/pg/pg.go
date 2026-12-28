// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pg

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// server is the process-wide PostgreSQL used by one test binary (one
// package). Main stops it after the tests.
type server struct {
	admin   string // DSN of the maintenance database
	stop    func()
	err     error
	skipped bool
}

var (
	once sync.Once
	srv  server
)

// Main runs the package's tests and then stops the server. Call it from
// TestMain: func TestMain(m *testing.M) { pg.Main(m) }.
func Main(m *testing.M) {
	code := m.Run()
	if srv.stop != nil {
		srv.stop()
	}
	os.Exit(code)
}

// New returns the DSN of a new, empty database that is dropped when the
// test ends. It skips the test with SkipReason when no option is available.
func New(t testing.TB) string {
	t.Helper()
	needServer(t)
	var b [6]byte
	_, _ = rand.Read(b[:])
	name := "aztarn_test_" + hex.EncodeToString(b[:])
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, srv.admin)
	if err != nil {
		t.Fatalf("pg: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("pg: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if c, err := pgx.Connect(ctx, srv.admin); err == nil {
			_, _ = c.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
			_ = c.Close(ctx)
		}
	})
	return withDatabase(srv.admin, name)
}

// needServer starts the shared server once, or skips the test.
func needServer(t testing.TB) {
	t.Helper()
	once.Do(start)
	if srv.skipped {
		t.Skip(SkipReason)
	}
	if srv.err != nil {
		t.Fatalf("pg: starting PostgreSQL: %v", srv.err)
	}
}

// withDatabase replaces the database of a URL or keyword/value DSN.
func withDatabase(dsn, db string) string {
	if u, err := url.Parse(dsn); err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") {
		u.Path = "/" + db
		return u.String()
	}
	var kept []string
	for _, f := range strings.Fields(dsn) {
		if !strings.HasPrefix(f, "dbname=") {
			kept = append(kept, f)
		}
	}
	return strings.Join(append(kept, "dbname="+db), " ")
}

func start() {
	srv.admin, srv.stop, srv.err = Start(false)
	if errors.Is(srv.err, ErrNone) {
		srv.skipped, srv.err = true, nil
	}
}

// ErrNone is returned by Start without a server to use.
var ErrNone = errors.New(SkipReason)

// Start starts a server, or uses the one of AZTARN_TEST_PG_DSN, and returns
// the DSN of its superuser; stop may be nil. A durable server writes to the
// disk as a production one does, for benchmarks; tests do not need that.
func Start(durable bool) (admin string, stop func(), err error) {
	c := Choose(OSEnv)
	switch c.Option {
	case DSN:
		return c.Detail, nil, waitReady(c.Detail, 10*time.Second)
	case Binaries:
		args := []string{"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"}
		if durable {
			args = nil
		}
		return startCluster(c.Detail, args)
	case Container:
		if durable {
			return startContainer(c.Detail, durableLife, nil)
		}
		return startContainer(c.Detail, testLife, []string{"-c", "fsync=off"})
	}
	return "", nil, ErrNone
}

func startCluster(bin string, args []string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "azpg")
	if err != nil {
		return "", nil, err
	}
	data := filepath.Join(dir, "data")
	if out, err := exec.Command(filepath.Join(bin, "initdb"), "-D", data, "-U", "postgres", "-A", "trust", "--no-sync").CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return "", nil, fmt.Errorf("initdb: %v: %s", err, out)
	}
	cmd := exec.Command(filepath.Join(bin, "postgres"), append([]string{"-D", data, "-k", dir, "-c", "listen_addresses="}, args...)...)
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	stop := func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
		os.RemoveAll(dir)
	}
	dsn := fmt.Sprintf("host=%s user=postgres dbname=postgres sslmode=disable", dir)
	if err := waitReady(dsn, 30*time.Second); err != nil {
		stop()
		return "", nil, err
	}
	return dsn, stop, nil
}

// A container ends by itself after its life, so that a test process that is
// killed leaves none behind.
const (
	testLife    = time.Hour
	durableLife = 6 * time.Hour // benchmarks
)

// expiresLabel marks the containers of the tests with the Unix time of
// their end.
const expiresLabel = "aztarn.test.expires"

// runArgs are the arguments that start a container for at most life.
func runArgs(now time.Time, life time.Duration, args []string) []string {
	return append([]string{
		"run", "-d", "--rm", "--label", fmt.Sprintf("%s=%d", expiresLabel, now.Add(life).Unix()),
		"-e", "POSTGRES_HOST_AUTH_METHOD=trust", "-p", "127.0.0.1::5432",
		"--entrypoint", "timeout", Image,
		"-s", "INT", strconv.Itoa(int(life.Seconds())), "docker-entrypoint.sh", "postgres",
	}, args...)
}

// expired returns the containers of a listing ("id expires" by line) that
// should have ended a minute ago or more.
func expired(listing string, now time.Time) []string {
	var ids []string
	for l := range strings.Lines(listing) {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		if at, err := strconv.ParseInt(f[1], 10, 64); err == nil && now.Unix() >= at+60 {
			ids = append(ids, f[0])
		}
	}
	return ids
}

// sweep removes the containers of earlier tests that are past their end. It
// looks at nothing without the label.
func sweep(engine string) {
	out, err := exec.Command(engine, "ps", "-a", "--filter", "label="+expiresLabel, "--format", `{{.ID}} {{.Label "`+expiresLabel+`"}}`).Output()
	if err != nil {
		return
	}
	for _, id := range expired(string(out), time.Now()) {
		_ = exec.Command(engine, "rm", "-f", "-v", id).Run()
	}
}

func startContainer(engine string, life time.Duration, args []string) (string, func(), error) {
	sweep(engine)
	out, err := exec.Command(engine, runArgs(time.Now(), life, args)...).Output()
	if err != nil {
		return "", nil, fmt.Errorf("%s run: %w", engine, err)
	}
	id := strings.TrimSpace(string(out))
	stop := func() { _ = exec.Command(engine, "stop", id).Run() }
	port, err := exec.Command(engine, "port", id, "5432/tcp").Output()
	if err != nil {
		stop()
		return "", nil, fmt.Errorf("%s port: %w", engine, err)
	}
	addr := strings.TrimSpace(strings.Split(string(port), "\n")[0])
	dsn := "postgres://postgres@" + addr + "/postgres?sslmode=disable"
	if err := waitReady(dsn, 60*time.Second); err != nil {
		stop()
		return "", nil, err
	}
	return dsn, stop, nil
}

// waitReady polls until the server accepts connections. It is test
// support code that waits for a real external process, so it uses real time.
func waitReady(dsn string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	var last error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		c, err := pgx.Connect(ctx, dsn)
		if err == nil {
			err = c.Ping(ctx)
			_ = c.Close(ctx)
		}
		cancel()
		if err == nil {
			return nil
		}
		last = err
		<-time.After(100 * time.Millisecond)
	}
	return errors.Join(errors.New("PostgreSQL did not become ready"), last)
}
