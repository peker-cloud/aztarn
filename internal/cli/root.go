// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package cli is the command-line entry point of the single aztarn binary.
// Features add subcommands with Register from an init function in this
// package; each command owns its flags and exit codes.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"sync"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// version is set at build time with
// -ldflags "-X github.com/peker-cloud/aztarn/internal/cli.version=<v>".
var version = "dev"

// Version returns the binary's version string.
func Version() string { return version }

// Exit codes shared by every command. Commands may define more codes of
// their own, documented in their contract.
const (
	ExitOK    = 0
	ExitUsage = 1
)

// Env is what a command gets to talk to the outside world.
type Env struct {
	Stdout io.Writer
	Stderr io.Writer
	Loc    i18n.Localizer
}

// Command is one subcommand.
type Command struct {
	Name  string // as typed on the command line
	Short string // catalog key of the one-line description
	// Run executes the command with the arguments after its name and
	// returns the process exit code.
	Run func(ctx context.Context, env *Env, args []string) int
}

var (
	mu       sync.RWMutex
	commands = map[string]Command{}
)

// Register adds a subcommand. It panics on a duplicate name.
func Register(c Command) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := commands[c.Name]; dup {
		panic("cli: command registered twice: " + c.Name)
	}
	commands[c.Name] = c
}

func sorted() []Command {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Command, 0, len(commands))
	for _, c := range commands {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Main runs the binary with args (without the program name) and returns the
// exit code.
func Main(ctx context.Context, env *Env, args []string) int {
	if len(args) == 0 {
		printUsage(env, env.Stderr)
		return ExitUsage
	}
	switch args[0] {
	case "-h", "--help", "-help", "help":
		printUsage(env, env.Stdout)
		return ExitOK
	case "--version", "-version", "version":
		return printVersion(env, args[1:])
	}
	mu.RLock()
	c, ok := commands[args[0]]
	mu.RUnlock()
	if !ok {
		return Fail(env, errcode.New(errcode.CLIUnknownCommand, args[0]), ExitUsage)
	}
	return c.Run(ctx, env, args[1:])
}

func printUsage(env *Env, w io.Writer) {
	fmt.Fprintln(w, env.Loc.T("cli.usage"))
	fmt.Fprintln(w)
	fmt.Fprintln(w, env.Loc.T("cli.commands"))
	for _, c := range sorted() {
		fmt.Fprintf(w, "  %-12s %s\n", c.Name, env.Loc.T(c.Short))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, env.Loc.T("cli.help_hint"))
}

// Fail prints err on stderr as "AZ-NNNN: <English text>" (or the plain error
// when it carries no code) and returns exit.
func Fail(env *Env, err error, exit int) int {
	var e *errcode.Error
	if errors.As(err, &e) {
		fmt.Fprintln(env.Stderr, e.Error())
	} else {
		fmt.Fprintln(env.Stderr, err.Error())
	}
	return exit
}

// NewFlagSet returns a flag set for a command whose parse errors are
// reported as AZ-2100 and whose -h output is localized. The usage of a flag
// can be a catalog key: it is looked up only for -h, so a service does not
// load the catalog for it.
func NewFlagSet(env *Env, name, usageKey string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {
		fmt.Fprintln(env.Stdout, env.Loc.T(usageKey))
		fs.SetOutput(env.Stdout)
		fs.VisitAll(func(f *flag.Flag) { f.Usage = env.Loc.T(f.Usage) })
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
	}
	return fs
}

// ParseFlags parses args with fs. It returns (exit, false) when the command
// must stop: after -h (exit 0) or on a usage error (exit 1, AZ-2100).
func ParseFlags(env *Env, fs *flag.FlagSet, args []string) (int, bool) {
	err := fs.Parse(args)
	switch {
	case err == nil:
		return ExitOK, true
	case errors.Is(err, flag.ErrHelp):
		fs.Usage()
		return ExitOK, false
	default:
		return Fail(env, errcode.Wrap(errcode.CLIUsage, err, fs.Name()), ExitUsage), false
	}
}

// ParseArgs parses flags that may come before, between or after the
// positional arguments, and returns the positional arguments. It stops
// like ParseFlags after -h or on a usage error.
func ParseArgs(env *Env, fs *flag.FlagSet, args []string) ([]string, int, bool) {
	var pos []string
	for {
		if code, ok := ParseFlags(env, fs, args); !ok {
			return nil, code, false
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, ExitOK, true
		}
		if rest[0] == "--" {
			return append(pos, rest[1:]...), ExitOK, true
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}
