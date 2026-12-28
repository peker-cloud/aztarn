// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// CollectorExitChanged: somebody else changed the definitions first.
const CollectorExitChanged = 10

// definitionsReply is admin.DefinitionsReply.
type definitionsReply struct {
	Document   *definitions.Document `json:"definitions"`
	Unreadable bool                  `json:"unreadable"`
	Kept       string                `json:"kept"`
	Effective  json.RawMessage       `json:"effective"`
}

// runCollectorDefinitions reads and changes the trunks and the rules (spec
// 006 contracts/configuration.md).
func runCollectorDefinitions(ctx context.Context, env *Env, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "show":
			return runDefinitionsShow(ctx, env, args[1:])
		case "check":
			return runDefinitionsCheck(env, args[1:])
		case "apply":
			return runDefinitionsApply(ctx, env, args[1:])
		case "reset":
			return runDefinitionsReset(ctx, env, args[1:])
		}
	}
	return definitionsUsage(env)
}

func definitionsUsage(env *Env) int {
	fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.definitions.usage"))
	return ExitUsage
}

func askDefinitions(ctx context.Context, env *Env, socket string, req AdminRequest) (*definitionsReply, int) {
	b, code := admin(ctx, env, socket, req)
	if code != ExitOK {
		return nil, code
	}
	var r definitionsReply
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, Fail(env, errcode.Wrap(errcode.CollectorAdminUnavailable, err, socket), CollectorExitRuntime)
	}
	return &r, ExitOK
}

func runDefinitionsShow(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector definitions show", "cli.collector.definitions.usage")
	effective := fs.Bool("effective", false, i18n.Key("cli.collector.definitions.flag.effective"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		return definitionsUsage(env)
	}
	r, code := askDefinitions(ctx, env, *socket, AdminRequest{Cmd: "definitions_show", Effective: *effective})
	if code != ExitOK {
		return code
	}
	if r.Unreadable {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.definitions.unreadable"))
	}
	var v any = r.Document
	if *effective {
		v = r.Effective
	}
	e := json.NewEncoder(env.Stdout)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(v); err != nil {
		return CollectorExitRuntime
	}
	return ExitOK
}

// readDefinitions reads a file, or the standard input with "-", and prints
// every value that is not accepted.
func readDefinitions(env *Env, path string) (*definitions.Document, bool) {
	var in io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.definitions.cannot_read", err))
			return nil, false
		}
		defer f.Close()
		in = f
	}
	b, err := io.ReadAll(io.LimitReader(in, definitions.MaxBytes+1))
	if err != nil {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.definitions.cannot_read", err))
		return nil, false
	}
	d, err := definitions.Parse(b)
	if err == nil {
		return d, true
	}
	Fail(env, err, CollectorExitRuntime)
	list, _ := errors.AsType[definitions.Errors](err)
	for i := range list {
		fmt.Fprintf(env.Stderr, "  %s: %s\n", cmp.Or(list[i].Path, "-"), list[i].Localized(env.Loc))
	}
	return nil, false
}

func runDefinitionsCheck(env *Env, args []string) int {
	fs := NewFlagSet(env, "collector definitions check", "cli.collector.definitions.usage")
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return definitionsUsage(env)
	}
	if _, ok := readDefinitions(env, pos[0]); !ok {
		return CollectorExitRuntime
	}
	fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.definitions.valid", pos[0]))
	return ExitOK
}

// sure shows what changes and asks, unless --yes says so already.
func sure(env *Env, yes bool, list []definitions.Difference) (code int, ok bool) {
	unset := env.Loc.T("cli.collector.definitions.unset")
	for _, d := range list {
		fmt.Fprintf(env.Stdout, "  %s: %s -> %s\n", d.Path, cmp.Or(d.Before, unset), cmp.Or(d.After, unset))
	}
	if yes {
		return ExitOK, true
	}
	if !operator.terminal() {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.definitions.needs_yes"))
		return ExitUsage, false
	}
	word := env.Loc.T("cli.collector.definitions.yes")
	fmt.Fprint(env.Stdout, env.Loc.T("cli.collector.definitions.ask", word))
	if s, err := operator.line(); err != nil || !slices.Contains([]string{word, "yes", "si"}, strings.ToLower(strings.TrimSpace(s))) {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.definitions.not_changed"))
		return CollectorExitRuntime, false
	}
	return ExitOK, true
}

func runDefinitionsApply(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector definitions apply", "cli.collector.definitions.usage")
	version := fs.Int64("version", 0, i18n.Key("cli.collector.definitions.flag.version"))
	yes := fs.Bool("yes", false, i18n.Key("cli.collector.definitions.flag.yes"))
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return definitionsUsage(env)
	}
	next, ok := readDefinitions(env, pos[0])
	if !ok {
		return CollectorExitRuntime
	}
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "version" })
	if !given {
		now, code := askDefinitions(ctx, env, *socket, AdminRequest{Cmd: "definitions_show"})
		if code != ExitOK {
			return code
		}
		if now.Unreadable {
			return Fail(env, errcode.New(errcode.DefinitionsUnreadable), CollectorExitRuntime)
		}
		*version = now.Document.Version
		list := definitions.Differences(now.Document, next)
		if len(list) == 0 {
			fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.definitions.same", *version))
			return ExitOK
		}
		if code, ok := sure(env, *yes, list); !ok {
			return code
		}
	}
	b, err := json.Marshal(next)
	if err != nil {
		return Fail(env, err, CollectorExitRuntime)
	}
	return changed(ctx, env, *socket, AdminRequest{Cmd: "definitions_apply", Version: version, Document: b})
}

func runDefinitionsReset(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector definitions reset", "cli.collector.definitions.usage")
	yes := fs.Bool("yes", false, i18n.Key("cli.collector.definitions.flag.yes"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		return definitionsUsage(env)
	}
	now, code := askDefinitions(ctx, env, *socket, AdminRequest{Cmd: "definitions_show"})
	if code != ExitOK {
		return code
	}
	if now.Unreadable {
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.definitions.unreadable"))
	}
	if code, ok := sure(env, *yes, definitions.Differences(now.Document, &definitions.Document{})); !ok {
		return code
	}
	return changed(ctx, env, *socket, AdminRequest{Cmd: "definitions_reset"})
}

func changed(ctx context.Context, env *Env, socket string, req AdminRequest) int {
	r, code := askDefinitions(ctx, env, socket, req)
	if code != ExitOK {
		return code
	}
	fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.definitions.done", r.Document.Version))
	if r.Kept != "" {
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.definitions.kept", r.Kept))
	}
	return ExitOK
}
