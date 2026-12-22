// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"

	"github.com/peker-cloud/aztarn/internal/agent/clocksync"
	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/ratelog"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture/afpacket"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

func init() { cli.AgentRun = runLinux }

func kernelRelease() string {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return ""
	}
	return unix.ByteSliceToString(u.Release[:])
}

// runLinux is `aztarn agent run`: kernel check, identity, sockets, then
// the pipeline, sender and clock goroutines until SIGTERM.
func runLinux(ctx context.Context, env *cli.Env, cfg *config.Config, path string) int {
	log := slog.New(ratelog.New(slog.NewJSONHandler(env.Stderr, nil), clock.Real()))
	if rel := kernelRelease(); !KernelAtLeast(rel, 3, 2) {
		return cli.Fail(env, errcode.New(errcode.AgentKernelTooOld, rel), cli.AgentExitKernel)
	}
	if len(cfg.Collector.Addresses) == 0 {
		return cli.Fail(env, errcode.Wrap(errcode.AgentConfigInvalid, ErrNoCollector, "collector.addresses", "is empty"), cli.AgentExitConfig)
	}
	tlsCfg, nodeID, err := transport.LoadTLS(cfg.Identity.Dir, cfg.Collector.ServerName)
	if err != nil {
		if errors.Is(err, transport.ErrNotEnrolled) {
			fmt.Fprintln(env.Stderr, env.Loc.T("cli.agent.not_enrolled", cfg.Identity.Dir))
		} else {
			fmt.Fprintln(env.Stderr, err)
		}
		return cli.AgentExitEnroll
	}
	ApplyLimits(cfg)

	// Open every socket with the filter attached before binding.
	link := filter.LinkEthernet
	prog, err := filter.Compile(FilterConfig(cfg, link, nil))
	var raw []bpf.RawInstruction
	if err == nil {
		raw, err = filter.Assemble(prog)
	}
	if err != nil {
		return cli.Fail(env, errcode.Wrap(errcode.AgentSocketSetup, err, "filter"), cli.AgentExitRuntime)
	}
	var sources []Source
	for i, name := range cfg.Capture.Interfaces {
		s := afpacket.NewReopening(afpacket.Options{
			Iface: name, Index: i, Blocks: cfg.Capture.Ring.Blocks, BlockBytes: int(cfg.Capture.Ring.BlockBytes),
			Promiscuous: cfg.Capture.Promiscuous, Filter: raw,
		})
		sources = append(sources, s)
	}

	bootID := NewBootID()
	reg := metrics.New()
	rt, err := NewRuntime(cfg, Deps{
		Log: log, Registry: reg, Sources: sources, Link: link,
		TLS: transport.Config{
			TLS: tlsCfg, NodeID: nodeID, BootID: bootID, AgentVersion: cli.Version(),
			Capture: cfg.Instructions.Capture.Enabled, Live: cfg.Instructions.Live.Enabled,
		},
		ReadKernel: clocksync.ReadKernel,
	}, nodeID, bootID)
	if err != nil {
		return cli.Fail(env, err, cli.AgentExitRuntime)
	}
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	go func() {
		for range hup {
			if c, err := Reload(path, log, cfg); err != nil {
				log.Error("reload", "error", err)
			} else {
				cfg = c
			}
		}
	}()
	log.Info("agent started", "node_id", nodeID, "boot_id", bootID, "interfaces", cfg.Capture.Interfaces)
	if err := rt.Run(ctx); err != nil {
		return cli.Fail(env, err, cli.AgentExitRuntime)
	}
	return cli.ExitOK
}
