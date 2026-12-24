// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
)

// Requirements: 004/FR-030
func TestAccessRecordVerify(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "collector.yaml")
	if err := os.WriteFile(cfg, fmt.Appendf(nil, "state: {dir: %q}\nstorage: {backend: memory}\n", dir), 0o600); err != nil {
		t.Fatal(err)
	}
	verify := func(want int, more ...string) string {
		t.Helper()
		code, out, errOut := run(t, "en", append([]string{"collector", "access-record", "verify", "--config", cfg}, more...)...)
		if code != want {
			t.Fatalf("exit %d, want %d: %s%s", code, want, out, errOut)
		}
		return out
	}
	if out := verify(ExitOK); !strings.Contains(out, "No access records in") {
		t.Errorf("%s", out)
	}
	l, err := accesslog.Open(accesslog.Options{
		StateDir: dir, Retention: func() time.Duration { return 24 * time.Hour }, MaxBytes: func() int64 { return 32 << 20 },
		Clock: clock.NewFake(time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)), Metrics: metrics.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := l.Write(accesslog.Record{ID: fmt.Sprint("r", i), Action: accesslog.Search, Result: accesslog.OK}); err != nil {
			t.Fatal(err)
		}
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	l.Run(stopped) // closes the file
	if out := verify(ExitOK); !strings.Contains(out, "1 files, 3 records") {
		t.Errorf("%s", out)
	}
	files, _ := filepath.Glob(filepath.Join(dir, accesslog.Dir, "*.jsonl"))
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files[0], []byte(strings.Replace(string(b), `"r1"`, `"r7"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := verify(CollectorExitRuntime); !strings.Contains(out, filepath.Base(files[0])+":3") {
		t.Errorf("%s", out)
	}
	var v accesslog.Verification
	if err := json.Unmarshal([]byte(verify(CollectorExitRuntime, "--json")), &v); err != nil || v.Verified || v.Error == "" {
		t.Errorf("%+v %v", v, err)
	}
	for _, args := range [][]string{{}, {"list"}, {"verify", "more"}} {
		if code, _, errOut := run(t, "en", append([]string{"collector", "access-record"}, args...)...); code != ExitUsage || !strings.HasPrefix(errOut, "Usage: aztarn collector access-record") {
			t.Errorf("%v: %d %s", args, code, errOut)
		}
	}
	if code, out, _ := run(t, "es", "collector", "access-record", "-h"); code != ExitOK || !strings.HasPrefix(out, "Uso: aztarn collector access-record") {
		t.Errorf("%d %s", code, out)
	}
}
