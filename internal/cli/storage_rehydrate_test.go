// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/contracttest"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
	"github.com/peker-cloud/aztarn/internal/testkit/s3"
)

// Requirements: 003/FR-015, 003/FR-020, 003/FR-025, 003/FR-033
func TestStorageRehydrateCommand(t *testing.T) {
	b := s3.NewBucket(t)
	dir, conf := installation(t)
	put(t, filepath.Join(dir, "hep.key"), "a shared key")
	b0, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	base := strings.Replace(string(b0), "max_bytes: 1GiB", "max_bytes: 1GiB, min_free_pct: 1", 1)
	arch := fmt.Sprintf("archive: {enabled: true, endpoint: %q, region: %s, bucket: %s, prefix: %s, path_style: true, access_key_env: T_W, secret_key_env: T_WS, read_access_key_env: T_R, read_secret_key_env: T_RS}", b.Endpoint, b.Region, b.Name, b.Prefix)
	put(t, conf, strings.Replace(base, "backend: sqlite,", "backend: sqlite, "+arch+",", 1))
	for k, v := range map[string]string{"T_W": b.WriterKey, "T_WS": b.WriterSecret, "T_R": b.ReaderKey, "T_RS": b.ReaderSecret} {
		t.Setenv(k, v)
	}
	c, err := config.Load(conf)
	if err != nil {
		t.Fatal(err)
	}
	day := storage.DateOf(time.Now()) - 40 // past the retention of calls and details
	s, err := sqlite.Open(t.Context(), sqlite.FromConfig(func() *config.Config { return c }, clock.Real(), metrics.New()), sqlite.StartOptions{Days: []storage.Date{day}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), contracttest.Batch(t, 0, day)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	audit := func() string {
		files, _ := filepath.Glob(filepath.Join(dir, "state", "audit", "*.jsonl"))
		var out strings.Builder
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			out.Write(b)
		}
		return out.String()
	}

	want(t, ExitOK, "Archived: "+day.String(), "en", "storage", "maintain", "--config", conf)
	rehydrate := func(exit int, text, lang string, more ...string) string {
		t.Helper()
		return want(t, exit, text, lang, append([]string{"storage", "rehydrate", "--config", conf}, more...)...)
	}
	rehydrate(ExitUsage, "Usage", "en")
	rehydrate(ExitUsage, "AZ-", "en", "yesterday")
	rehydrate(ExitUsage, "AZ-", "en", day.String(), "--types", "calls,other")
	rehydrate(ExitUsage, "", "en", day.String(), "--ttl", "0s")
	rehydrate(StorageExitNotFound, "AZ-1230", "en", (day - 1).String())
	if a := audit(); strings.Count(a, "\n") != 1 || !strings.Contains(a, `"storage_rehydrate"`) {
		t.Errorf("audit after one request that began: %s", a)
	}

	full := strings.Replace(base, "max_bytes: 1GiB", "max_bytes: 1KiB", 1)
	noSpace := filepath.Join(dir, "full.yaml")
	put(t, noSpace, strings.Replace(full, "backend: sqlite,", "backend: sqlite, "+arch+",", 1))
	want(t, StorageExitNoSpace, "AZ-1232", "en", "storage", "rehydrate", day.String(), "--config", noSpace)

	// Without the record nothing is brought back.
	dirOf := filepath.Join(dir, "state", "audit")
	if err := os.Rename(dirOf, dirOf+"-was"); err != nil {
		t.Fatal(err)
	}
	put(t, dirOf, "a file where the directory belongs")
	rehydrate(CollectorExitAudit, "AZ-1152", "en", day.String())
	if err := os.Remove(dirOf); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dirOf+"-was", dirOf); err != nil {
		t.Fatal(err)
	}

	// The write credentials are not needed.
	t.Setenv("T_W", "")
	rehydrate(ExitOK, "Cargado: details de "+day.String(), "es", day.String(), "--types", "details", "--ttl", "2d")
	if out := rehydrate(ExitOK, "Loaded: calls of "+day.String()+", 2 rows", "en", day.String()); !strings.Contains(out, "stay as they are: details, minute_aggregates") {
		t.Errorf("stored types: %s", out)
	}
	t.Setenv("T_W", b.WriterKey)
	want(t, ExitOK, "read back until", "en", "storage", "days", "--config", conf)

	t.Setenv("T_R", "")
	plain := filepath.Join(dir, "plain.yaml")
	put(t, plain, base)
	want(t, StorageExitNotFound, "no read credentials", "en", "storage", "rehydrate", day.String(), "--config", plain)
}
