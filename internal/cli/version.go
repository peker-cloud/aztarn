// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"fmt"
	"time"

	"github.com/peker-cloud/aztarn/internal/build"
	"github.com/peker-cloud/aztarn/internal/collector/config"
)

// printVersion shows the version and where its source code is: the address
// that the collector of this host is configured with, as its API and pages
// (005 FR-017a).
func printVersion(env *Env, args []string) int {
	fs := NewFlagSet(env, "version", "cli.version.usage")
	path := fs.String("config", "", env.Loc.T("cli.collector.flag.config"))
	if _, code, ok := ParseArgs(env, fs, args); !ok {
		return code
	}
	f, configured := defaultConfig(false, fileExists), ""
	if *path != "" {
		f = configFile{path: *path}
	}
	if *path != "" || fileExists(f.path) {
		c, err := config.LoadMode(f.path, f.standalone)
		if err != nil {
			fmt.Fprintln(env.Stderr, env.Loc.T("cli.version.config", f.path, err))
		} else {
			configured = c.Server.SourceURL
		}
	}
	made := build.Read()
	commit, date := env.Loc.T("cli.version.unknown"), env.Loc.T("cli.version.unknown")
	if made.Commit != "" {
		commit = made.Commit
	}
	if !made.Date.IsZero() {
		date = made.Date.UTC().Format(time.DateOnly)
	}
	for _, line := range []string{
		env.Loc.T("cli.version", version), env.Loc.T("cli.version.commit", commit), env.Loc.T("cli.version.date", date),
		env.Loc.T("cli.version.license", build.License), env.Loc.T("cli.version.source", made.SourceURL(configured, version)),
	} {
		fmt.Fprintln(env.Stdout, line)
	}
	return ExitOK
}
