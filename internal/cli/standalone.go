// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

func init() {
	Register(Command{Name: "standalone", Short: i18n.Key("cli.standalone.short"), Run: runStandalone})
}

// standaloneMode is the collector with local storage (spec 003 R-22).
var standaloneMode = mode{name: "standalone", path: config.StandalonePath, standalone: true, usage: "cli.standalone.usage", runUsage: "cli.standalone.usage"}

// runStandalone runs or checks the collector with other defaults. The
// commands of a running one are those of `aztarn collector`.
func runStandalone(ctx context.Context, env *Env, args []string) int {
	switch {
	case len(args) == 0:
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.standalone.usage"))
		return ExitUsage
	case isHelp(args[0]):
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.standalone.usage"))
		return ExitOK
	case args[0] == "run":
		return runCollectorRun(ctx, env, args[1:], standaloneMode)
	case strings.HasPrefix(args[0], "-"):
		return runCollectorCheckConfig(env, args, standaloneMode)
	}
	return Fail(env, errcode.New(errcode.CLIUnknownCommand, "standalone "+args[0]), ExitUsage)
}
