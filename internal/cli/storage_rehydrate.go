// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	cadmin "github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/conf"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/archive"
	"github.com/peker-cloud/aztarn/internal/storage/maintain"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// StorageExitNoSpace is the exit code of a day that does not fit.
const StorageExitNoSpace = 11

func runStorageRehydrate(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "storage rehydrate", "cli.storage.rehydrate.usage")
	names := fs.String("types", "", env.Loc.T("cli.storage.rehydrate.flag.types", strings.Join(config.ArchiveTypes, ", ")))
	var ttl time.Duration
	fs.Func("ttl", env.Loc.T("cli.storage.rehydrate.flag.ttl"), func(s string) (err error) {
		ttl, err = conf.ParseDuration(s)
		if err == nil && ttl <= 0 {
			err = errors.New("must be more than 0")
		}
		return err
	})
	file := configFlags(env, fs)
	maint := maintenanceFlag(env, fs)
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.rehydrate.usage"))
		return ExitUsage
	}
	day, err := storage.ParseDate(pos[0])
	if err != nil {
		return Fail(env, errcode.Wrap(errcode.CLIUsage, fmt.Errorf("%q is not a day such as 2026-12-20", pos[0]), "storage rehydrate"), ExitUsage)
	}
	var types []storage.DayType
	if *names != "" {
		for n := range strings.SplitSeq(*names, ",") {
			t, ok := maintain.ArchiveTypes[strings.TrimSpace(n)]
			if !ok {
				return Fail(env, errcode.Wrap(errcode.CLIUsage, fmt.Errorf("%q is not one of %s", n, strings.Join(config.ArchiveTypes, ", ")), "storage rehydrate"), ExitUsage)
			}
			types = append(types, t)
		}
	}
	f := file()
	c, err := config.LoadMode(f.path, f.standalone)
	if err != nil {
		printCollectorConfigErrors(env, f.path, err)
		return CollectorExitConfig
	}
	if code, none := noStoredData(env, c, "storage rehydrate"); none {
		return code
	}
	maint(c)
	check := *c
	check.Storage.Archive.Enabled = false // the write credentials are not needed
	if errs := config.CheckMaintenance(&check, config.HostEnv()); len(errs) > 0 {
		printCollectorConfigErrors(env, f.path, errs)
		return CollectorExitConfig
	}
	return rehydrate(ctx, env, c, day, types, cmp.Or(ttl, c.Storage.Retention.Rehydrated.D()))
}

// openRehydrator opens the configured storage to bring a day back, and the
// directory for the downloads.
func openRehydrator(ctx context.Context, c *config.Config, d storage.Date) (r storage.Rehydrator, temp string, done func(), err error) {
	if c.Storage.Backend == config.BackendSQLite {
		r, err := sqlite.OpenRehydrator(ctx, sqliteOptions(c), d)
		if err != nil {
			return nil, "", nil, err
		}
		return r, r.Dir(), func() {}, nil
	}
	p, err := postgres.OpenRehydrator(ctx, postgresOptions(c), d)
	if err != nil {
		return nil, "", nil, err
	}
	temp, remove, err := archive.Temp(cmp.Or(c.Storage.Archive.SpoolDir, c.State.Dir))
	if err != nil {
		return nil, "", nil, errors.Join(err, p.Close())
	}
	return p, temp, func() { _ = remove() }, nil // the next one removes what is left
}

func rehydrate(ctx context.Context, env *Env, c *config.Config, d storage.Date, types []storage.DayType, ttl time.Duration) int {
	from, err := archive.NewDownloader(c, config.HostEnv(), clock.Real())
	if err != nil {
		return failRehydrate(env, errcode.Wrap(errcode.StorageNotArchived, err, d))
	}
	store, temp, done, err := openRehydrator(ctx, c, d)
	if err != nil {
		return failRehydrate(env, storageError(err))
	}
	defer done()
	closed := false
	closeStore := func() error {
		if closed {
			return nil
		}
		closed = true
		return store.Close()
	}
	defer func() { _ = closeStore() }() // after an error, which was reported

	// Without the record nothing is brought back (FR-033).
	target := d.String()
	if types != nil {
		target += " " + typeNames(types)
	}
	sink, err := cadmin.OpenAudit(c.State.Dir)
	if err != nil {
		return failRehydrate(env, errcode.Wrap(errcode.CollectorAuditUnwritable, err, err.Error()))
	}
	if err := sink.Write(cadmin.Record{At: clock.Real().Now(), Actor: actor(), Action: cadmin.ActionStorageRehydrate, Target: target, Result: cadmin.ResultOK}); err != nil {
		return failRehydrate(env, err)
	}

	r := archive.Rehydration{Day: d, Types: types, TTL: ttl, Store: store, From: from, TempDir: temp, Limits: maintain.DiskLimits(c), Clock: clock.Real()}
	if p := c.Storage.DiskPath(); p != "" {
		r.Free = func() (storage.Volume, error) { return storage.FreeSpace(p) }
	}
	res, err := r.Run(ctx)
	if err = errors.Join(err, closeStore()); err != nil {
		return failRehydrate(env, storageError(err))
	}
	say := func(key string, args ...any) {
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.storage.rehydrate."+key, args...))
	}
	if len(res.Stored) > 0 {
		say("stored", d, typeNames(res.Stored))
	}
	if len(res.Missing) > 0 {
		say("missing", d, typeNames(res.Missing))
	}
	for _, x := range res.Types {
		say("loaded", typeNames([]storage.DayType{x.Type}), d, x.Rows)
	}
	if len(res.Types) > 0 {
		say("until", d, res.ExpiresAt.Format(time.RFC3339))
	}
	return ExitOK
}

// typeNames are the names of storage.archive.types.
func typeNames(types []storage.DayType) string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(maintain.ArchiveTypes)) {
		if slices.Contains(types, maintain.ArchiveTypes[n]) {
			out = append(out, n)
		}
	}
	return strings.Join(out, ", ")
}

func failRehydrate(env *Env, err error) int {
	exit := CollectorExitRuntime
	switch {
	case errcode.Is(err, errcode.CollectorAuditUnwritable):
		exit = CollectorExitAudit
	case errcode.Is(err, errcode.StorageNotArchived):
		exit = StorageExitNotFound
	case errcode.Is(err, errcode.StorageNoSpace):
		exit = StorageExitNoSpace
	}
	return Fail(env, err, exit)
}
