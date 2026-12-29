// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"fmt"
)

// runCollectorAPIToken manages the tokens of the API (spec 004
// contracts/cli.md).
func runCollectorAPIToken(ctx context.Context, env *Env, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "create":
			return runCollectorAPITokenCreate(ctx, env, args[1:])
		case "list":
			return runCollectorAPITokenList(ctx, env, args[1:])
		case "revoke":
			return runCollectorAPITokenRevoke(ctx, env, args[1:])
		case "renew":
			return runCollectorAPITokenRenew(ctx, env, args[1:])
		case "set-permissions":
			return runCollectorAPITokenPermissions(ctx, env, args[1:])
		case "set-owner":
			return runCollectorAPITokenOwner(ctx, env, args[1:])
		}
	}
	fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.api_token.usage"))
	return ExitUsage
}

func runCollectorAPITokenCreate(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector api-token create", "cli.collector.api_token.usage")
	req := AdminRequest{Cmd: "api_token_create"}
	list := func(to *[]string) func(string) error {
		return func(v string) error { *to = append(*to, v); return nil }
	}
	fs.StringVar(&req.Name, "name", "", env.Loc.T("cli.collector.api_token.flag.name"))
	fs.Func("permission", env.Loc.T("cli.collector.api_token.flag.permission"), list(&req.Permissions))
	fs.StringVar(&req.Owner, "owner", "", env.Loc.T("cli.collector.api_token.flag.owner"))
	fs.Func("tenant", env.Loc.T("cli.collector.api_token.flag.tenant"), list(&req.Tenants))
	fs.Func("trunk", env.Loc.T("cli.collector.api_token.flag.trunk"), list(&req.Trunks))
	fs.Func("node", env.Loc.T("cli.collector.api_token.flag.node"), list(&req.Nodes))
	fs.StringVar(&req.TTL, "ttl", "", env.Loc.T("cli.collector.api_token.flag.ttl"))
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.api_token.usage"))
		return ExitUsage
	}
	reply, code := admin(ctx, env, *socket, req)
	if code != ExitOK {
		return code
	}
	return show(env, req.Cmd, reply, *asJSON)
}

func runCollectorAPITokenList(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector api-token list", "cli.collector.api_token.usage")
	all := fs.Bool("all", false, env.Loc.T("cli.collector.api_token.flag.all"))
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: "api_token_list", All: *all})
	if code != ExitOK {
		return code
	}
	return show(env, "api_token_list", reply, *asJSON)
}

func runCollectorAPITokenRenew(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector api-token renew", "cli.collector.api_token.usage")
	ttl := fs.String("ttl", "", env.Loc.T("cli.collector.api_token.flag.ttl"))
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.api_token.usage"))
		return ExitUsage
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: "api_token_renew", ID: pos[0], TTL: *ttl})
	if code != ExitOK {
		return code
	}
	return show(env, "api_token_renew", reply, *asJSON)
}

func runCollectorAPITokenPermissions(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector api-token set-permissions", "cli.collector.api_token.usage")
	req := AdminRequest{Cmd: "api_token_set_permissions"}
	fs.Func("permission", env.Loc.T("cli.collector.api_token.flag.permission.set"), func(v string) error { req.Permissions = append(req.Permissions, v); return nil })
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 || len(req.Permissions) == 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.api_token.usage"))
		return ExitUsage
	}
	req.ID = pos[0]
	reply, code := admin(ctx, env, *socket, req)
	if code != ExitOK {
		return code
	}
	return show(env, req.Cmd, reply, *asJSON)
}

func runCollectorAPITokenOwner(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector api-token set-owner", "cli.collector.api_token.usage")
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 2 || pos[1] == "" {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.api_token.usage"))
		return ExitUsage
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: "api_token_set_owner", ID: pos[0], Owner: pos[1]})
	if code != ExitOK {
		return code
	}
	return show(env, "api_token_set_owner", reply, *asJSON)
}

func runCollectorAPITokenRevoke(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector api-token revoke", "cli.collector.api_token.usage")
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.api_token.usage"))
		return ExitUsage
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: "api_token_revoke", ID: pos[0]})
	if code != ExitOK {
		return code
	}
	return show(env, "api_token_revoke", reply, false)
}
