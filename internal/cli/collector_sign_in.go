// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"fmt"
	"strings"
)

// runCollectorSignIn shows or changes what a token opens in the web
// interface (spec 008 contracts/configuration.md).
func runCollectorSignIn(ctx context.Context, env *Env, args []string) int {
	usage := func() int {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.sign_in.usage"))
		return ExitUsage
	}
	if len(args) == 0 || args[0] != "tokens" {
		return usage()
	}
	fs, socket := socketFlag(env, "collector sign-in tokens", "cli.collector.sign_in.usage")
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	pos, code, ok := ParseArgs(env, fs, args[1:])
	if !ok {
		return code
	}
	req := AdminRequest{Cmd: "sign_in_tokens"}
	switch {
	case len(pos) == 1 && (pos[0] == "until-first-admin" || pos[0] == "monitoring" || pos[0] == "always"):
		req.To = strings.ReplaceAll(pos[0], "-", "_")
	case len(pos) > 0:
		return usage()
	}
	reply, code := admin(ctx, env, *socket, req)
	if code != ExitOK {
		return code
	}
	return show(env, req.Cmd, reply, *asJSON)
}
