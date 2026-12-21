// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Exit codes of `aztarn agent` (spec 001 contracts/cli.md).
const (
	AgentExitRuntime    = 1
	AgentExitConfig     = 2
	AgentExitKernel     = 3
	AgentExitEnroll     = 4
	AgentExitNotRunning = 5
	AgentExitDenied     = 6
)

// Agent entry points that later phases of spec 001 provide. They are
// variables so the capture runtime, which only builds on Linux, can set
// them from its own file.
var (
	AgentRun    func(ctx context.Context, env *Env, cfg *config.Config, path string) int
	AgentEnroll func(ctx context.Context, env *Env, cfg *config.Config, collector, token string) int
)

func init() {
	Register(Command{Name: "agent", Short: i18n.Key("cli.agent.short"), Run: runAgent})
}

func runAgent(ctx context.Context, env *Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.agent.usage"))
		return ExitUsage
	}
	switch args[0] {
	case "-h", "--help", "-help", "help":
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.agent.usage"))
		return ExitOK
	case "run":
		return runAgentRun(ctx, env, args[1:])
	case "enroll":
		return runAgentEnroll(ctx, env, args[1:])
	case "status":
		return runAgentStatus(ctx, env, args[1:])
	}
	if strings.HasPrefix(args[0], "-") {
		return runCheckConfig(env, args)
	}
	return Fail(env, errcode.New(errcode.CLIUnknownCommand, "agent "+args[0]), ExitUsage)
}

// loadAgentConfig loads and validates the configuration, printing every
// problem with its key path. ok is false when the configuration is
// invalid.
func loadAgentConfig(env *Env, path string, sys config.System) (*config.Config, bool) {
	c, err := config.Load(path)
	if err != nil {
		printConfigErrors(env, path, err)
		return nil, false
	}
	if errs := config.Validate(c, sys); len(errs) > 0 {
		printConfigErrors(env, path, errs)
		return nil, false
	}
	return c, true
}

func printConfigErrors(env *Env, path string, err error) {
	list, _ := errors.AsType[config.Errors](err)
	if len(list) == 0 {
		Fail(env, errcode.Wrap(errcode.AgentConfigInvalid, err, path, "cannot be read"), AgentExitConfig)
		return
	}
	for _, e := range list {
		code := errcode.AgentConfigInvalid
		if e.Code == errcode.AgentConfigRange.ID() {
			code = errcode.AgentConfigRange
		}
		fmt.Fprintln(env.Stderr, errcode.New(code, e.Key, e.Msg).Error())
	}
}

func runCheckConfig(env *Env, args []string) int {
	fs := NewFlagSet(env, "agent", "cli.agent.usage")
	check := fs.Bool("check-config", false, env.Loc.T("cli.agent.flag.check_config"))
	path := fs.String("config", config.DefaultPath, env.Loc.T("cli.agent.flag.config"))
	noSystem := fs.Bool("no-system", false, env.Loc.T("cli.agent.flag.no_system"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if !*check || fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.agent.usage"))
		return ExitUsage
	}
	var sys config.System = config.HostSystem{}
	if *noSystem {
		sys = nil
	}
	if _, ok := loadAgentConfig(env, *path, sys); !ok {
		return AgentExitConfig
	}
	fmt.Fprintln(env.Stdout, env.Loc.T("cli.agent.config_valid", *path))
	return ExitOK
}

func runAgentRun(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "agent run", "cli.agent.run.usage")
	path := fs.String("config", config.DefaultPath, env.Loc.T("cli.agent.flag.config"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	c, ok := loadAgentConfig(env, *path, config.HostSystem{})
	if !ok {
		return AgentExitConfig
	}
	if AgentRun == nil {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.agent.unsupported"))
		return AgentExitRuntime
	}
	return AgentRun(ctx, env, c, *path)
}

func runAgentEnroll(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "agent enroll", "cli.agent.enroll.usage")
	path := fs.String("config", config.DefaultPath, env.Loc.T("cli.agent.flag.config"))
	collector := fs.String("collector", "", env.Loc.T("cli.agent.enroll.flag.collector"))
	token := fs.String("token", "", env.Loc.T("cli.agent.enroll.flag.token"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if *collector == "" || *token == "" {
		return Fail(env, errcode.Wrap(errcode.CLIUsage, errors.New("--collector and --token are required"), "agent enroll"), ExitUsage)
	}
	// Enrollment needs only the identity directory; the rest of the file
	// may not exist yet on a new node.
	c := config.Defaults()
	if _, err := os.Stat(*path); err == nil {
		var ok bool
		if c, ok = loadAgentConfig(env, *path, nil); !ok {
			return AgentExitConfig
		}
	}
	if AgentEnroll == nil {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.agent.unsupported"))
		return AgentExitEnroll
	}
	return AgentEnroll(ctx, env, c, *collector, *token)
}

func runAgentStatus(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "agent status", "cli.agent.status.usage")
	asJSON := fs.Bool("json", false, env.Loc.T("cli.agent.status.flag.json"))
	diag := fs.Bool("diag", false, env.Loc.T("cli.agent.status.flag.diag"))
	socket := fs.String("socket", config.Defaults().Status.Socket, env.Loc.T("cli.agent.status.flag.socket"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if *asJSON && *diag {
		return Fail(env, errcode.Wrap(errcode.CLIUsage, errors.New("--json and --diag exclude each other"), "agent status"), ExitUsage)
	}
	cmd := "status"
	if *diag {
		cmd = "diag"
	}
	line, err := queryStatus(ctx, *socket, cmd)
	switch {
	case errors.Is(err, syscall.EACCES) || errors.Is(err, os.ErrPermission):
		return Fail(env, errcode.Wrap(errcode.AgentStatusDenied, err, *socket), AgentExitDenied)
	case err != nil:
		return Fail(env, errcode.Wrap(errcode.AgentStatusUnavailable, err, *socket), AgentExitNotRunning)
	}
	if *asJSON || *diag {
		fmt.Fprintln(env.Stdout, string(line))
		return ExitOK
	}
	return printStatus(env, line)
}

// queryStatus sends one request to the status socket and returns the
// response line (contracts/cli.md, status socket).
func queryStatus(ctx context.Context, path, cmd string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	if _, err := fmt.Fprintf(conn, "{\"v\":1,\"cmd\":%q}\n", cmd); err != nil {
		return nil, err
	}
	line, err := bufio.NewReaderSize(conn, 1<<20).ReadBytes('\n')
	if err != nil && !(errors.Is(err, io.EOF) && len(line) > 0) {
		return nil, err
	}
	return []byte(strings.TrimSpace(string(line))), nil
}
