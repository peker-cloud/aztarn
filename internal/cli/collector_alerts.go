// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/integrations"
)

// runCollectorAlerts lists what is active and tests a destination (spec 009
// contracts/configuration.md).
func runCollectorAlerts(ctx context.Context, env *Env, args []string) int {
	const usage = "cli.collector.alerts.usage"
	fail := func() int {
		fmt.Fprintln(env.Stderr, env.Loc.T(usage))
		return ExitUsage
	}
	if len(args) == 0 || args[0] != "list" && args[0] != "test" {
		return fail()
	}
	fs, socket := socketFlag(env, "collector alerts "+args[0], usage)
	asJSON := fs.Bool("json", false, i18n.Key("cli.collector.flag.json"))
	pos, code, ok := ParseArgs(env, fs, args[1:])
	if !ok {
		return code
	}
	if args[0] == "list" {
		if len(pos) != 0 {
			return fail()
		}
		b, code := admin(ctx, env, *socket, AdminRequest{Cmd: "alert_list"})
		if code != ExitOK {
			return code
		}
		return show(env, "alert_list", b, *asJSON)
	}
	if len(pos) != 1 {
		return fail()
	}
	b, code := admin(ctx, env, *socket, AdminRequest{Cmd: "alert_test", Name: pos[0]})
	if code != ExitOK {
		return code
	}
	if code := show(env, "alert_test", b, *asJSON); code != ExitOK {
		return code
	}
	var r struct{ Delivered bool }
	if json.Unmarshal(b, &r) != nil || !r.Delivered {
		return CollectorExitRuntime
	}
	return ExitOK
}

// runIntegrationFile writes a dashboard or the template. The collector does
// not have to run.
func runIntegrationFile(env *Env, args []string) int {
	fs := NewFlagSet(env, "collector integration-file", "cli.collector.integration_file.usage")
	public := fs.String("url", "", i18n.Key("cli.collector.integration_file.flag.url"))
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) == 0 {
		for _, f := range integrations.Files() {
			fmt.Fprintf(env.Stdout, "%-24s %s\n", f.Name, env.Loc.T(f.Text))
		}
		return ExitOK
	}
	f, known := integrations.Find(pos[0])
	if !known || len(pos) > 1 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.integration_file.usage"))
		return ExitUsage
	}
	b, err := f.Render(env.Loc, *public)
	if err == nil {
		_, err = env.Stdout.Write(b)
	}
	if err != nil {
		return CollectorExitRuntime
	}
	return ExitOK
}
