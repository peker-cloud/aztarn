// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"fmt"
	"slices"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

func init() {
	Register(Command{Name: "storage", Short: i18n.Key("cli.storage.short"), Run: runStorage})
}

func isHelp(arg string) bool {
	return slices.Contains([]string{"-h", "--help", "-help", "help"}, arg)
}

// pending is a command of spec 003 whose phase is not implemented yet: it
// answers -h and otherwise says so and fails.
func pending(env *Env, name, usageKey string, args []string) int {
	if len(args) > 0 && isHelp(args[0]) {
		fmt.Fprintln(env.Stdout, env.Loc.T(usageKey))
		return ExitOK
	}
	fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.not_implemented", name))
	return CollectorExitRuntime
}

func runStorage(_ context.Context, env *Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.usage"))
		return ExitUsage
	}
	if isHelp(args[0]) {
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.storage.usage"))
		return ExitOK
	}
	switch args[0] {
	case "check":
		return pending(env, "storage check", "cli.storage.check.usage", args[1:])
	case "days":
		return pending(env, "storage days", "cli.storage.days.usage", args[1:])
	case "call":
		return pending(env, "storage call", "cli.storage.call.usage", args[1:])
	case "maintain":
		return pending(env, "storage maintain", "cli.storage.maintain.usage", args[1:])
	case "rehydrate":
		return pending(env, "storage rehydrate", "cli.storage.rehydrate.usage", args[1:])
	}
	return Fail(env, errcode.New(errcode.CLIUnknownCommand, "storage "+args[0]), ExitUsage)
}
