// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command aztarn is the single Aztarn binary.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	_ "github.com/peker-cloud/aztarn/internal/agent" // sets cli.AgentRun on Linux
	"github.com/peker-cloud/aztarn/internal/cli"
	_ "github.com/peker-cloud/aztarn/internal/collector" // sets cli.CollectorRun
	"github.com/peker-cloud/aztarn/internal/i18n"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	env := &cli.Env{Stdout: os.Stdout, Stderr: os.Stderr, Loc: i18n.Default()}
	code := cli.Main(ctx, env, os.Args[1:])
	stop()
	os.Exit(code)
}
