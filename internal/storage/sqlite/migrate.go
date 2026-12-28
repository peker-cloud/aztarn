// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

//go:embed migrations
var embedded embed.FS

// opsFamily is ops.db; the other families have one file per day.
const opsFamily = "ops"

// families name the files of each data type.
var families = map[storage.DayType]string{
	storage.TypeCall:          "calls",
	storage.TypeDetail:        "details",
	storage.TypeMinute:        "aggregates",
	storage.TypeNonInvite:     "noninvite",
	storage.TypeNonInviteTx:   "noninvitetx",
	storage.TypeQualityMinute: "quality",
	storage.TypeFindingAck:    "acknowledgements",
	storage.TypeLegLink:       "links",
}

// migration is one numbered SQL file.
//
// The schema version of a storage is that of ops.db. A migration of a day
// file therefore comes with one of ops.db, which may be empty: a command of
// another version then stops at ops.db and leaves the day files alone. A
// migration of a day file only adds tables or columns, so it takes no time
// when the file is opened (R-08). An index over rows that exist goes after
// freshMark.
type migration struct {
	version int
	name    string
	sql     string
	// fresh is the part for files that this program creates.
	fresh string
}

// freshMark begins the part of a migration for new files only.
const freshMark = "\n-- Only in new files."

// loadMigrations reads migrations/FAMILY/NNNN_name.sql, numbered from 1
// without gaps.
func loadMigrations(f fs.FS) (map[string][]migration, error) {
	out := map[string][]migration{}
	list := []string{opsFamily}
	for _, name := range families {
		list = append(list, name)
	}
	for _, family := range list {
		files, err := fs.Glob(f, "migrations/"+family+"/*.sql")
		if err != nil {
			return nil, err
		}
		slices.Sort(files)
		for i, p := range files {
			num, name, _ := strings.Cut(strings.TrimSuffix(path.Base(p), ".sql"), "_")
			v, err := strconv.Atoi(num)
			if err != nil || v != i+1 {
				return nil, fmt.Errorf("migration %s: expected number %d", p, i+1)
			}
			b, err := fs.ReadFile(f, p)
			if err != nil {
				return nil, err
			}
			text, fresh, _ := strings.Cut(string(b), freshMark)
			if fresh != "" {
				fresh = freshMark + fresh // begins as a comment
			}
			out[family] = append(out[family], migration{version: v, name: name, sql: text, fresh: fresh})
		}
	}
	for family, l := range out {
		if len(l) > len(out[opsFamily]) {
			return nil, fmt.Errorf("migration %d of %s: ops has none with this number", len(l), family)
		}
	}
	return out, nil
}

func userVersion(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, sql string, args ...any) *sql.Row
},
) (v int, err error) {
	err = q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return v, err
}

// migrate applies the pending migrations of a file, each in one transaction
// with its version, and returns their number. A file that is newer than this
// program is left as it is (AZ-1202).
func migrate(ctx context.Context, db *sql.DB, family string, list []migration, now time.Time) (applied int, err error) {
	fresh := false
	for {
		v, err := userVersion(ctx, db)
		switch {
		case err != nil:
			return applied, err
		case v > len(list):
			return applied, errcode.New(errcode.StorageSchemaNewer, v, len(list))
		case v == len(list):
			return applied, nil
		}
		fresh = fresh || v == 0
		done, err := migrateOne(ctx, db, family, list, fresh, now)
		if err != nil {
			return applied, errcode.Wrap(errcode.StorageMigrationFailed, err, v+1)
		}
		if done {
			applied++
		}
	}
}

// migrateOne applies the next migration; false when another process did.
func migrateOne(ctx context.Context, db *sql.DB, family string, list []migration, fresh bool, now time.Time) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }() // nothing to do after a commit
	v, err := userVersion(ctx, tx)
	if err != nil || v >= len(list) {
		return false, err
	}
	m := list[v]
	if fresh {
		m.sql += m.fresh
	}
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return false, err
	}
	if family == opsFamily {
		if _, err := tx.ExecContext(ctx, "INSERT INTO schema_version (version, name, applied_at, binary_version) VALUES (?, ?, ?, ?)", m.version, m.name, now.UnixMicro(), storage.BinaryVersion()); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(m.version)); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// KnownSchema is the schema version of this program.
func KnownSchema() int {
	m, err := loadMigrations(embedded)
	if err != nil {
		panic(err) // embedded files; covered by a test
	}
	return len(m[opsFamily])
}

// classify maps an error to those of the storage interface: whatever a file
// answers, it can be tried again.
func classify(err error) error {
	if err == nil || errors.Is(err, storage.ErrUnavailable) || errors.Is(err, storage.ErrInvalid) || errors.Is(err, storage.ErrPaused) || errors.Is(err, storage.ErrDayDropped) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if _, coded := errors.AsType[*errcode.Error](err); coded {
		return err
	}
	return fmt.Errorf("%w: %w", storage.ErrUnavailable, err)
}
