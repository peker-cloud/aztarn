// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/testkit/s3"
)

// kept is a storage that keeps the rows of one table in memory.
type kept struct {
	storage.Rehydrator
	rows   [][]any
	change func(row []any)
}

func (k *kept) ReadDay(_ context.Context, _ *storage.DayTable, _ storage.Date, _ bool, fn func([]any) error) error {
	for _, r := range k.rows {
		if err := fn(r); err != nil {
			return err
		}
	}
	return nil
}

// asMaintainer gives the rows to an upload.
type asMaintainer struct {
	storage.Maintainer
	rows *kept
}

func (m asMaintainer) ReadDay(ctx context.Context, t *storage.DayTable, d storage.Date, sorted bool, fn func([]any) error) error {
	return m.rows.ReadDay(ctx, t, d, sorted, fn)
}

func (k *kept) Load(_ context.Context, _ *storage.DayTable, next func() ([]any, error)) error {
	for {
		row, err := next()
		if err != nil || row == nil {
			return err
		}
		row = slices.Clone(row)
		if k.change != nil {
			k.change(row)
		}
		k.rows = append(k.rows, row)
	}
}

func (k *kept) Read(ctx context.Context, t *storage.DayTable, fn func([]any) error) error {
	return k.ReadDay(ctx, t, 0, false, fn)
}

// A day that was archived before a table got its newer columns comes back
// with them absent, and its checksum still finds any other difference.
//
// Requirements: 003/FR-020, 006/FR-036, 008/FR-014
func TestOlderArchive(t *testing.T) {
	for name, versions := range map[string]int{"calls": 2, "minute_aggregates": 1, "non_invite_aggregates": 0} {
		table := tableNamed(name)
		older := table.Older()
		if len(older) != versions {
			t.Fatalf("%s has %d earlier versions, want %d", name, len(older), versions)
		}
		for _, old := range older {
			t.Run(fmt.Sprintf("%s with %d columns", name, len(old.Columns)), func(t *testing.T) { olderArchive(t, table, old) })
		}
	}
}

func olderArchive(t *testing.T, table, old *storage.DayTable) {
	for _, c := range table.Columns[len(old.Columns):] {
		if c.Added == 0 || !c.Nullable {
			t.Errorf("%s: a new column goes last, is marked as added and can be absent", c.Name)
		}
	}
	srv := s3.New(t)
	u := uploaderFor(t, srv.URL)
	from := &kept{}
	for n := range 50 {
		from.rows = append(from.rows, rowOf(old, n, 0))
	}
	e, _, err := u.table(t.Context(), asMaintainer{rows: from}, old, 20000)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	a := &cfg.Storage.Archive
	a.Endpoint, a.Region, a.Bucket, a.PathStyle = srv.URL, s3.Region, s3.BucketName, true
	a.ReadAccessKeyEnv, a.ReadSecretKeyEnv = "S3_R", "S3_RS"
	down, err := NewDownloader(cfg, config.Env{Getenv: func(k string) string {
		return map[string]string{"S3_R": s3.ReaderKey, "S3_RS": s3.ReaderSecret}[k]
	}}, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	last := len(table.Columns) - 1
	text := slices.IndexFunc(table.Columns, func(c storage.Column) bool { return c.Kind == storage.ColText })
	for name, tc := range map[string]struct {
		change func([]any)
		ok     bool
	}{
		"as it was":                  {nil, true},
		"another value":              {func(r []any) { r[text] = "other" }, false},
		"a value in a newer column":  {func(r []any) { r[last] = "[]" }, false},
		"a value in the last before": {func(r []any) { r[len(old.Columns)-1] = nil }, false},
	} {
		to := &kept{change: tc.change}
		r := &Rehydration{Day: 20000, Store: to, From: down, TempDir: t.TempDir(), Clock: clock.Real()}
		err := r.table(t.Context(), table, &e, &storage.Rehydrated{})
		if tc.ok && (err != nil || len(to.rows) != 50 || len(to.rows[0]) != last+1 || to.rows[0][last] != nil) {
			t.Errorf("%s: %v, %d rows", name, err, len(to.rows))
		}
		if !tc.ok && !errcode.Is(err, errcode.StorageArchiveMismatch) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
