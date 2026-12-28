// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package pg

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { Main(m) }

// Requirements: 012/FR-001
func TestTemporaryDatabasePerTest(t *testing.T) {
	ctx := context.Background()
	a, b := New(t), New(t)
	if a == b {
		t.Fatal("two calls returned the same database")
	}
	for _, dsn := range []string{a, b} {
		c, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := c.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'").Scan(&n); err != nil || n != 0 {
			t.Errorf("new database is not empty: %d %v", n, err)
		}
		if _, err := c.Exec(ctx, "CREATE TABLE t (x int)"); err != nil {
			t.Error(err)
		}
		_ = c.Close(ctx)
	}
}

// A test process that is killed never stops its container: the container
// ends by itself, and one without the label is not touched.
//
// Requirements: 012/FR-001
func TestContainerEndsByItself(t *testing.T) {
	c := Choose(OSEnv)
	if c.Option != Container {
		t.Skip("PostgreSQL does not run in a container here")
	}
	// Longer than the first start, which does not listen to signals.
	out, err := exec.Command(c.Detail, runArgs(time.Now(), 10*time.Second, nil)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	id := string(out[:12])
	t.Cleanup(func() { _ = exec.Command(c.Detail, "rm", "-f", "-v", id).Run() })
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); <-time.After(200 * time.Millisecond) {
		if exec.Command(c.Detail, "inspect", id).Run() != nil {
			return // --rm removed it
		}
	}
	t.Error("the container is still there")
}
