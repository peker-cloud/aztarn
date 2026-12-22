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
	"sync/atomic"
	"syscall"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"

	"github.com/peker-cloud/aztarn/internal/agent/clocksync"
	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/privs"
	"github.com/peker-cloud/aztarn/internal/agent/ratelog"
	"github.com/peker-cloud/aztarn/internal/agent/status"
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
	// The last lines actually logged (after rate limiting) are kept in
	// memory for the diag bundle.
	level := new(slog.LevelVar)
	level.Set(LogLevel(cfg.Log.Level))
	logRing := ratelog.NewRing(slog.NewJSONHandler(env.Stderr, &slog.HandlerOptions{Level: level}))
	log := slog.New(ratelog.New(logRing, clock.Real()))
	if err := privs.CheckKernel(kernelRelease()); err != nil {
		return cli.Fail(env, err, cli.AgentExitKernel)
	}
	if len(cfg.Collector.Addresses) == 0 {
		return cli.Fail(env, errcode.Wrap(errcode.AgentConfigInvalid, ErrNoCollector, "collector.addresses", "is empty"), cli.AgentExitConfig)
	}
	if cfg.Enrollment.Token != "" && !enroll.Exists(cfg.Identity.Dir) {
		if err := EnrollUntilDone(ctx, cfg, log, enrollClient()); err != nil {
			if errors.Is(err, enroll.ErrToken) {
				fmt.Fprintln(env.Stderr, env.Loc.T("cli.agent.enroll.bad_token"))
				return cli.AgentExitEnroll
			}
			return cli.Fail(env, err, cli.AgentExitEnroll)
		}
	}
	if err := enroll.CheckPerms(cfg.Identity.Dir); err != nil {
		return cli.Fail(env, err, cli.AgentExitEnroll)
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
	renewer, err := enroll.NewRenewer(cfg.Identity.Dir, tlsCfg)
	if err != nil {
		return cli.Fail(env, err, cli.AgentExitEnroll)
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
		if err := s.Open(); err != nil {
			log.Warn("capture", "interface", name, "error", err) // retried by the reader
		}
		sources = append(sources, s)
	}
	// The status socket is created before the privileges go: its group
	// may need them.
	statusLn, statusGID, err := status.Listen(cfg.Status.Socket, cfg.Status.Group)
	if err != nil {
		// The agent captures without it; `aztarn agent status` reports
		// AZ-1050.
		log.Error("status socket", "code", errcode.AgentStatusUnavailable.ID(), "path", cfg.Status.Socket, "error", err)
	}
	// Every socket is open: keep only CAP_NET_RAW from here on.
	rep, err := privs.Drop(cfg.Run.User)
	if err != nil {
		for _, s := range sources {
			s.Close()
		}
		if statusLn != nil {
			statusLn.Close()
		}
		return cli.Fail(env, err, cli.AgentExitRuntime)
	}
	log.Info("privileges", "uid", rep.UID, "gid", rep.GID, "user_switched", rep.UserSwitched, "bounding_set_reduced", rep.BoundingReduced)

	bootID := NewBootID()
	reg := metrics.New()
	rt, err := NewRuntime(cfg, Deps{
		Level: level,
		Log:   log, Registry: reg, Sources: sources, Link: link,
		TLS: transport.Config{
			TLS: tlsCfg, NodeID: nodeID, BootID: bootID, AgentVersion: cli.Version(),
			Renew: renewer,
			OnRenew: func(err error) {
				if err != nil {
					log.Error("certificate renewal", "error", err)
				} else {
					log.Info("certificate renewed", "not_after", renewer.Current().NotAfter)
				}
			},
		},
		ReadKernel: clocksync.ReadKernel,
	}, nodeID, bootID)
	if err != nil {
		return cli.Fail(env, err, cli.AgentExitRuntime)
	}
	// The configuration in effect, replaced on SIGHUP and read by diag.
	var current atomic.Pointer[config.Config]
	current.Store(cfg)
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	go func() {
		for range hup {
			if c, err := Reload(path, log, current.Load()); err != nil {
				log.Error("reload", "error", err)
			} else {
				current.Store(c)
				rt.Reload(c)
			}
		}
	}()
	if statusLn != nil {
		srv := &status.Server{
			Authorize: status.PeerCheck(statusGID),
			Handle: func(cmd string) (any, error) {
				if cmd == status.CmdDiag {
					return status.BuildDiag(status.DiagSource{
						Version: cli.Version(), Kernel: kernelRelease(),
						Config: current.Load, Status: rt.Status, Logs: logRing.Lines,
					}), nil
				}
				return rt.Status(), nil
			},
		}
		go func() {
			if err := srv.Serve(ctx, statusLn); err != nil {
				log.Error("status socket", "code", errcode.AgentStatusUnavailable.ID(), "error", err)
			}
		}()
	}
	log.Info("agent started", "node_id", nodeID, "boot_id", bootID, "interfaces", cfg.Capture.Interfaces)
	if err := rt.Run(ctx); err != nil {
		return cli.Fail(env, err, cli.AgentExitRuntime)
	}
	return cli.ExitOK
}
