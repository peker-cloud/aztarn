// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/storage"
)

// Requirements: 003/FR-020
func FuzzManifest(f *testing.F) {
	f.Add(manifestText())
	f.Add(manifestText("v1/calls/", "../"))
	f.Add([]byte(`{"v":1,"types":null}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := parseManifest(b, manifestDay)
		if err != nil {
			return
		}
		if len(b) > maxManifest || m.V != Version {
			t.Error("accepted")
		}
		for name, e := range m.Types {
			for _, x := range e.Files {
				if !strings.HasPrefix(x.Key, root+name+"/day=2026-12-20/part-") || strings.Contains(x.Key, "..") {
					t.Errorf("key %q", x.Key)
				}
			}
		}
	})
}

// A file can be anything: it gives an error or rows, and takes a bounded
// amount of memory.
//
// Requirements: 003/FR-020
func FuzzParquet(f *testing.F) {
	for i := range storage.DayTables {
		f.Add(byte(i), fileOf(f, &storage.DayTables[i], 5, 40, []string{"zstd", "none"}[i%2], maxGroup))
	}
	f.Fuzz(func(t *testing.T, i byte, b []byte) {
		if len(b) > 64<<10 {
			return
		}
		table := &storage.DayTables[int(i)%len(storage.DayTables)]
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		rows := 0
		_ = readFile(bytes.NewReader(b), int64(len(b)), table, func(row []any) error { // an error is as good as rows
			if rows++; len(row) != len(table.Columns) {
				t.Errorf("%d columns", len(row))
			}
			if rows == 10_000 {
				return bytes.ErrTooLarge
			}
			return nil
		})
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; n > 1<<30 {
			t.Errorf("%d MiB allocated for %d bytes", n>>20, len(b))
		}
	})
}
