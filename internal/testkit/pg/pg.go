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
	once.Do(start)
	if srv.skipped {
		t.Skip(SkipReason)
	}
	if srv.err != nil {
		t.Fatalf("pg: starting PostgreSQL: %v", srv.err)
	}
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
	c := Choose(OSEnv)
	switch c.Option {
	case None:
		srv.skipped = true
	case DSN:
		srv.admin = c.Detail
		srv.err = waitReady(srv.admin, 10*time.Second)
	case Binaries:
		srv.admin, srv.stop, srv.err = startCluster(c.Detail)
	case Container:
		srv.admin, srv.stop, srv.err = startContainer(c.Detail)
	}
}

func startCluster(bin string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "azpg")
	if err != nil {
		return "", nil, err
	}
	data := filepath.Join(dir, "data")
	if out, err := exec.Command(filepath.Join(bin, "initdb"), "-D", data, "-U", "postgres", "-A", "trust", "--no-sync").CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return "", nil, fmt.Errorf("initdb: %v: %s", err, out)
	}
	cmd := exec.Command(filepath.Join(bin, "postgres"), "-D", data, "-k", dir, "-c", "listen_addresses=",
		"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off")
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

func startContainer(engine string) (string, func(), error) {
	out, err := exec.Command(engine, "run", "-d", "--rm", "-e", "POSTGRES_HOST_AUTH_METHOD=trust",
		"-p", "127.0.0.1::5432", Image, "-c", "fsync=off").Output()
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
