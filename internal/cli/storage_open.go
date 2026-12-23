// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// configFile is the configuration that a storage command reads.
type configFile struct {
	path       string
	standalone bool
}

// configFlags adds --config and --standalone. The returned function gives
// the file once the flags were read: on a host that only has the
// configuration of standalone mode, it is that one.
func configFlags(env *Env, fs *flag.FlagSet) func() configFile {
	path := fs.String("config", config.DefaultPath, env.Loc.T("cli.collector.flag.config"))
	standalone := fs.Bool("standalone", false, env.Loc.T("cli.storage.flag.standalone", config.StandalonePath))
	return func() configFile {
		named := false
		fs.Visit(func(f *flag.Flag) { named = named || f.Name == "config" })
		if named {
			return configFile{*path, *standalone}
		}
		return defaultConfig(*standalone, fileExists)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func defaultConfig(standalone bool, exists func(string) bool) configFile {
	if standalone || !exists(config.DefaultPath) && exists(config.StandalonePath) {
		return configFile{config.StandalonePath, true}
	}
	return configFile{config.DefaultPath, false}
}

// storedData is what the storage commands read.
type storedData interface {
	storage.Reader
	Measure(ctx context.Context) (map[storage.DayType]int64, error)
	DaySizes(ctx context.Context) (map[storage.TypeDay]int64, error)
}

func sqliteOptions(c *config.Config) sqlite.Options {
	return sqlite.FromConfig(func() *config.Config { return c }, clock.Real(), metrics.New())
}

// openStored opens the configured storage to read it, also while a
// collector runs. The returned function closes it.
func openStored(ctx context.Context, c *config.Config) (storedData, func(), error) {
	if c.Storage.Backend == config.BackendSQLite {
		r, err := sqlite.OpenReader(ctx, sqliteOptions(c))
		if err != nil {
			return nil, nil, err
		}
		return r, func() { _ = r.Close() }, nil // nothing was written
	}
	r := postgres.NewReader(postgresOptions(c))
	return r, r.Close, nil
}

// openMaintenance opens the configured storage for one maintenance run.
func openMaintenance(ctx context.Context, c *config.Config) (storage.Maintainer, func(), error) {
	if c.Storage.Backend == config.BackendSQLite {
		m, err := sqlite.OpenMaintenance(ctx, sqliteOptions(c))
		if err != nil {
			return nil, nil, err
		}
		return m, func() { _ = m.Close() }, nil // every step was committed
	}
	m, err := postgres.OpenMaintenance(ctx, postgresOptions(c))
	if err != nil {
		return nil, nil, err
	}
	return m, m.Close, nil
}

// noStoredData tells that storage.backend memory leaves nothing to read.
func noStoredData(env *Env, c *config.Config, name string) (int, bool) {
	if c.Storage.Backend != config.BackendMemory {
		return 0, false
	}
	fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.backend", name, c.Storage.Backend))
	return CollectorExitRuntime, true
}

// storageError gives an error of the storage its code.
func storageError(err error) error {
	if _, coded := errors.AsType[*errcode.Error](err); !coded && errors.Is(err, storage.ErrUnavailable) {
		return errcode.New(errcode.StorageUnreachable, err.Error())
	}
	return err
}

func loadConfigFile(env *Env, f configFile) (*config.Config, bool) {
	return LoadCollectorConfig(env, f.path, f.standalone)
}
