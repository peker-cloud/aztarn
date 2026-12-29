// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"fmt"
)

// userCommands are those of an account, by what they are called.
var userCommands = map[string]string{
	"create-admin": "user_create_admin", "recover": "user_recover", "unlock": "user_unlock", "disable": "user_disable", "enable": "user_enable",
}

// runCollectorUser manages accounts from the server (spec 008
// contracts/configuration.md).
func runCollectorUser(ctx context.Context, env *Env, args []string) int {
	if len(args) > 0 {
		if args[0] == "list" {
			return runCollectorUserList(ctx, env, args[1:])
		}
		if cmd := userCommands[args[0]]; cmd != "" {
			return runCollectorUserChange(ctx, env, args[0], cmd, args[1:])
		}
	}
	fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.user.usage"))
	return ExitUsage
}

func runCollectorUserList(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector user list", "cli.collector.user.usage")
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.user.usage"))
		return ExitUsage
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: "user_list"})
	if code != ExitOK {
		return code
	}
	return show(env, "user_list", reply, *asJSON)
}

func runCollectorUserChange(ctx context.Context, env *Env, name, cmd string, args []string) int {
	fs, socket := socketFlag(env, "collector user "+name, "cli.collector.user.usage")
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.user.usage"))
		return ExitUsage
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: cmd, Name: pos[0]})
	if code != ExitOK {
		return code
	}
	return show(env, cmd, reply, *asJSON)
}
