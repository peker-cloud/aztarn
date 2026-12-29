// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Exit codes of `aztarn collector` (spec 002 contracts/cli.md).
const (
	CollectorExitRuntime    = 1
	CollectorExitConfig     = 2
	CollectorExitNotRunning = 5
	CollectorExitDenied     = 6
	CollectorExitLimit      = 7
	CollectorExitUnknown    = 8
	CollectorExitAudit      = 9
)

// AdminRequest is one request to the collector's admin socket.
type AdminRequest struct {
	Cmd     string `json:"cmd"`
	Node    string `json:"node,omitempty"`
	TTL     string `json:"ttl,omitempty"`
	Address string `json:"address,omitempty"`
	// Of API tokens.
	ID          string   `json:"id,omitempty"`
	Name        string   `json:"name,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	Nodes       []string `json:"nodes,omitempty"`
	All         bool     `json:"all,omitempty"`
	Tenants     []string `json:"tenants,omitempty"`
	Trunks      []string `json:"trunks,omitempty"`
	Owner       string   `json:"owner,omitempty"`
	// Of the definitions of trunks and rules.
	Version   *int64          `json:"version,omitempty"`
	Document  json.RawMessage `json:"definitions,omitempty"`
	Effective bool            `json:"effective,omitempty"`
	// Of the statistics.
	Day    string `json:"day,omitempty"`
	Part   int    `json:"part,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
	// Of who may sign in with a token.
	To string `json:"to,omitempty"`
}

// Collector entry points provided by internal/collector, which sets them
// from its own files so this package does not import the runtime.
var (
	CollectorRun func(ctx context.Context, env *Env, cfg *config.Config, path string) int
	// CollectorAdmin sends one request to the admin socket and returns the
	// JSON reply, or an *errcode.Error with the code of the reply.
	CollectorAdmin func(ctx context.Context, socket string, req AdminRequest) ([]byte, error)
	// CollectorPrint renders a reply for people; nil prints the JSON.
	CollectorPrint func(env *Env, cmd string, reply []byte) int
)

// mode is a way to run the collector: its name, its configuration file and
// whether the defaults are those of standalone mode.
type mode struct {
	name, path      string
	standalone      bool
	usage, runUsage string // catalog keys
}

var collectorMode = mode{name: "collector", path: config.DefaultPath, usage: "cli.collector.usage", runUsage: "cli.collector.run.usage"}

func init() {
	Register(Command{Name: "collector", Short: i18n.Key("cli.collector.short"), Run: runCollector})
}

func runCollector(ctx context.Context, env *Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.usage"))
		return ExitUsage
	}
	switch args[0] {
	case "-h", "--help", "-help", "help":
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.usage"))
		return ExitOK
	case "run":
		return runCollectorRun(ctx, env, args[1:], collectorMode)
	case "status":
		return runCollectorStatus(ctx, env, args[1:])
	case "token":
		if len(args) > 1 && args[1] == "create" {
			return runCollectorTokenCreate(ctx, env, args[2:])
		}
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.token.usage"))
		return ExitUsage
	case "api-token":
		return runCollectorAPIToken(ctx, env, args[1:])
	case "user":
		return runCollectorUser(ctx, env, args[1:])
	case "sign-in":
		return runCollectorSignIn(ctx, env, args[1:])
	case "statistics":
		return runCollectorStatistics(ctx, env, args[1:])
	case "alerts":
		return runCollectorAlerts(ctx, env, args[1:])
	case "integration-file":
		return runIntegrationFile(env, args[1:])
	case "definitions":
		return runCollectorDefinitions(ctx, env, args[1:])
	case "access-record":
		return runCollectorAccessRecord(ctx, env, args[1:])
	case "audit":
		return runCollectorAudit(ctx, env, args[1:])
	case "agent":
		if len(args) > 1 {
			switch args[1] {
			case "list":
				return runCollectorAgentList(ctx, env, args[2:])
			case "revoke":
				return runCollectorAgentRevoke(ctx, env, args[2:])
			}
		}
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.agent.usage"))
		return ExitUsage
	}
	if strings.HasPrefix(args[0], "-") {
		return runCollectorCheckConfig(env, args, collectorMode)
	}
	return Fail(env, errcode.New(errcode.CLIUnknownCommand, "collector "+args[0]), ExitUsage)
}

// LoadCollectorConfig loads and validates the configuration, printing
// every error with its key path. ok is false when it is invalid.
func LoadCollectorConfig(env *Env, path string, standalone bool) (*config.Config, bool) {
	c, err := config.LoadMode(path, standalone)
	if err != nil {
		printCollectorConfigErrors(env, path, err)
		return nil, false
	}
	if errs := config.Check(c, config.HostEnv(), 0); len(errs) > 0 {
		printCollectorConfigErrors(env, path, errs)
		return nil, false
	}
	return c, true
}

func printCollectorConfigErrors(env *Env, path string, err error) {
	list, _ := errors.AsType[config.Errors](err)
	if len(list) == 0 {
		Fail(env, errcode.Wrap(errcode.CollectorConfigInvalid, err, path, "cannot be read"), CollectorExitConfig)
		return
	}
	for _, e := range list {
		code := errcode.CollectorConfigInvalid
		if e.Code == config.CodeRange {
			code = errcode.CollectorConfigRange
		}
		fmt.Fprintln(env.Stderr, errcode.New(code, e.Key, e.Msg).Error())
	}
}

func runCollectorCheckConfig(env *Env, args []string, m mode) int {
	fs := NewFlagSet(env, m.name, m.usage)
	check := fs.Bool("check-config", false, i18n.Key("cli.collector.flag.check_config"))
	path := fs.String("config", m.path, i18n.Key("cli.collector.flag.config"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if !*check || fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T(m.usage))
		return ExitUsage
	}
	if _, ok := LoadCollectorConfig(env, *path, m.standalone); !ok {
		return CollectorExitConfig
	}
	fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.config_valid", *path))
	return ExitOK
}

func runCollectorRun(ctx context.Context, env *Env, args []string, m mode) int {
	fs := NewFlagSet(env, m.name+" run", m.runUsage)
	path := fs.String("config", m.path, i18n.Key("cli.collector.flag.config"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	c, ok := LoadCollectorConfig(env, *path, m.standalone)
	if !ok {
		return CollectorExitConfig
	}
	if CollectorRun == nil {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.unsupported"))
		return CollectorExitRuntime
	}
	return CollectorRun(ctx, env, c, *path)
}

func socketFlag(env *Env, fsName, usage string) (*flag.FlagSet, *string) {
	fs := NewFlagSet(env, fsName, usage)
	return fs, fs.String("socket", config.Defaults().Admin.Socket, i18n.Key("cli.collector.flag.socket"))
}

// admin sends req and maps errors to the exit codes of contracts/cli.md.
func admin(ctx context.Context, env *Env, socket string, req AdminRequest) ([]byte, int) {
	if CollectorAdmin == nil {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.unsupported"))
		return nil, CollectorExitRuntime
	}
	reply, err := CollectorAdmin(ctx, socket, req)
	if err == nil {
		return reply, ExitOK
	}
	exit := CollectorExitRuntime
	if e, ok := errors.AsType[*errcode.Error](err); ok {
		switch e.Code.Number {
		case errcode.CollectorAdminUnavailable.Number:
			exit = CollectorExitNotRunning
		case errcode.CollectorAdminDenied.Number:
			exit = CollectorExitDenied
		case errcode.CollectorTokenLimit.Number, errcode.APITokenLimit.Number, errcode.AccountsLimit.Number, errcode.LastAdministrator.Number:
			exit = CollectorExitLimit
		case errcode.CollectorNodeUnknown.Number, errcode.APITokenUnknown.Number, errcode.APITokenNoRenewal.Number, errcode.AccountUnknown.Number, errcode.AlertNotFound.Number:
			exit = CollectorExitUnknown
		case errcode.CollectorAuditUnwritable.Number:
			exit = CollectorExitAudit
		case errcode.DefinitionsChanged.Number:
			exit = CollectorExitChanged
		}
	}
	return nil, Fail(env, err, exit)
}

func show(env *Env, cmd string, reply []byte, asJSON bool) int {
	if asJSON || CollectorPrint == nil {
		fmt.Fprintln(env.Stdout, string(reply))
		return ExitOK
	}
	return CollectorPrint(env, cmd, reply)
}

func runCollectorStatus(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector status", "cli.collector.status.usage")
	asJSON := fs.Bool("json", false, i18n.Key("cli.collector.flag.json"))
	diag := fs.Bool("diag", false, i18n.Key("cli.collector.status.flag.diag"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if *asJSON && *diag {
		return Fail(env, errcode.Wrap(errcode.CLIUsage, errors.New("--json and --diag exclude each other"), "collector status"), ExitUsage)
	}
	cmd := "status"
	if *diag {
		cmd = "diag"
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: cmd})
	if code != ExitOK {
		return code
	}
	return show(env, cmd, reply, *asJSON || *diag)
}

func runCollectorTokenCreate(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector token create", "cli.collector.token.usage")
	node := fs.String("node", "", i18n.Key("cli.collector.token.flag.node"))
	ttl := fs.String("ttl", "", i18n.Key("cli.collector.token.flag.ttl"))
	address := fs.String("address", "", i18n.Key("cli.collector.token.flag.address"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: "token_create", Node: *node, TTL: *ttl, Address: *address})
	if code != ExitOK {
		return code
	}
	return show(env, "token_create", reply, false)
}

func runCollectorAgentList(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector agent list", "cli.collector.agent.usage")
	asJSON := fs.Bool("json", false, i18n.Key("cli.collector.flag.json"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: "agent_list"})
	if code != ExitOK {
		return code
	}
	return show(env, "agent_list", reply, *asJSON)
}

func runCollectorAgentRevoke(ctx context.Context, env *Env, args []string) int {
	fs, socket := socketFlag(env, "collector agent revoke", "cli.collector.agent.usage")
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.agent.usage"))
		return ExitUsage
	}
	reply, code := admin(ctx, env, *socket, AdminRequest{Cmd: "agent_revoke", Node: pos[0]})
	if code != ExitOK {
		return code
	}
	return show(env, "agent_revoke", reply, false)
}
