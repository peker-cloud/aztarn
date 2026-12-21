// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/replay"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// Exit codes of `aztarn replay` (spec 012 contracts/cli.md).
const (
	ReplayExitInput       = 2
	ReplayExitConnect     = 3
	ReplayExitRejected    = 4
	ReplayExitUnavailable = 6
)

func init() {
	Register(Command{Name: "replay", Short: i18n.Key("cli.replay.short"), Run: runReplay})
}

func runReplay(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "replay", "cli.replay.usage")
	iface := fs.String("iface", "", env.Loc.T("cli.replay.flag.iface"))
	hepURL := fs.String("hep", "", env.Loc.T("cli.replay.flag.hep"))
	hepRTP := fs.Bool("hep-rtp", false, env.Loc.T("cli.replay.flag.hep_rtp"))
	nodeID := fs.Uint("hep-node-id", 0, env.Loc.T("cli.replay.flag.hep_node_id"))
	nodeName := fs.String("hep-node-name", "", env.Loc.T("cli.replay.flag.hep_node_name"))
	password := fs.String("hep-password", "", env.Loc.T("cli.replay.flag.hep_password"))
	agent := fs.String("agent", "", env.Loc.T("cli.replay.flag.agent"))
	tlsCA := fs.String("tls-ca", "", env.Loc.T("cli.replay.flag.tls_ca"))
	tlsCert := fs.String("tls-cert", "", env.Loc.T("cli.replay.flag.tls_cert"))
	tlsKey := fs.String("tls-key", "", env.Loc.T("cli.replay.flag.tls_key"))
	speed := fs.String("speed", "1", env.Loc.T("cli.replay.flag.speed"))
	loop := fs.Int("loop", 1, env.Loc.T("cli.replay.flag.loop"))
	rateScale := fs.Int("rate-scale", 1, env.Loc.T("cli.replay.flag.rate_scale"))
	synthPath := fs.String("synth", "", env.Loc.T("cli.replay.flag.synth"))
	synthCalls := fs.Int("synth-calls", 100, env.Loc.T("cli.replay.flag.synth_calls"))
	synthCPS := fs.Float64("synth-cps", 10, env.Loc.T("cli.replay.flag.synth_cps"))
	seed := fs.Uint64("seed", 0, env.Loc.T("cli.replay.flag.seed"))
	startAt := fs.String("start-at", "", env.Loc.T("cli.replay.flag.start_at"))
	stats := fs.Bool("stats", false, env.Loc.T("cli.replay.flag.stats"))
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	usage := func(detail string) int {
		return Fail(env, errcode.Wrap(errcode.CLIUsage, errors.New(detail), "replay"), ExitUsage)
	}
	sinks := 0
	for _, s := range []string{*iface, *hepURL, *agent} {
		if s != "" {
			sinks++
		}
	}
	if sinks != 1 {
		return usage("exactly one of --iface, --hep or --agent is required")
	}
	if (len(pos) == 1) == (*synthPath != "") || len(pos) > 1 {
		return usage("give either one capture file or --synth")
	}
	o := replay.Options{Loop: *loop, RateScale: *rateScale, Queue: 1024}
	var err error
	if o.Speed, err = replay.ParseSpeed(*speed); err != nil {
		return usage(err.Error())
	}
	if *loop < 1 || *rateScale < 1 {
		return usage("--loop and --rate-scale must be at least 1")
	}
	var start time.Time
	if *startAt != "" {
		if start, err = time.Parse(time.RFC3339, *startAt); err != nil {
			return usage("--start-at must be RFC 3339")
		}
	}

	var open replay.Opener
	if *synthPath != "" {
		p, err := synth.LoadProfile(*synthPath)
		if err != nil {
			return usage(err.Error())
		}
		if *seed != 0 {
			p.Seed = *seed
		}
		frames, _ := synth.Generate(p, synth.Options{Calls: *synthCalls, CPS: *synthCPS})
		open = replay.Synthetic(frames)
	} else {
		open = replay.PcapFile(pos[0])
	}

	var sink replay.Sink
	switch {
	case *agent != "":
		sink, err = replay.NewAgentSink(*agent)
	case *iface != "":
		sink, err = replay.NewIfaceSink(*iface)
	default:
		var cfg *tls.Config
		if cfg, err = tlsConfig(*tlsCA, *tlsCert, *tlsKey); err != nil {
			return usage(err.Error())
		}
		sink, err = replay.NewHEPSink(replay.HEPOptions{
			URL: *hepURL, NodeID: uint32(*nodeID), NodeName: *nodeName, Password: *password,
			WithRTP: *hepRTP, TLS: cfg, StartAt: start,
		})
	}
	if err != nil {
		return replayFail(env, err)
	}
	st, err := replay.Run(ctx, open, sink, o)
	if err != nil {
		return replayFail(env, err)
	}
	if *stats {
		b, _ := yaml.Marshal(st)
		env.Stdout.Write(b)
	}
	return ExitOK
}

func replayFail(env *Env, err error) int {
	switch {
	case errcode.Is(err, errcode.InputUnparseable):
		return Fail(env, err, ReplayExitInput)
	case errcode.Is(err, errcode.ReplaySinkConnect):
		return Fail(env, err, ReplayExitConnect)
	case errcode.Is(err, errcode.ReplaySinkRejected):
		return Fail(env, err, ReplayExitRejected)
	case errcode.Is(err, errcode.ReplaySinkUnavailable):
		return Fail(env, err, ReplayExitUnavailable)
	}
	return Fail(env, errcode.Wrap(errcode.CLIUsage, err, "replay"), ExitUsage)
}

// tlsConfig builds the client TLS configuration from --tls-ca, --tls-cert
// and --tls-key; nil means system roots and no client certificate.
func tlsConfig(caFile, certFile, keyFile string) (*tls.Config, error) {
	if caFile == "" && certFile == "" && keyFile == "" {
		return nil, nil
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("--tls-ca %s has no PEM certificate", caFile)
		}
	}
	if (certFile == "") != (keyFile == "") {
		return nil, errors.New("--tls-cert and --tls-key go together")
	}
	if certFile != "" {
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, err
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}
