// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/peker-cloud/aztarn/internal/anonymize"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Exit codes of `aztarn anonymize` (spec 012 contracts/cli.md).
const (
	AnonExitInput     = 2
	AnonExitPool      = 3
	AnonExitSurvivors = 4
	AnonExitMapping   = 5
)

func init() {
	Register(Command{Name: "anonymize", Short: i18n.Key("cli.anonymize.short"), Run: runAnonymize})
}

func runAnonymize(_ context.Context, env *Env, args []string) int {
	o := anonymize.Defaults()
	o.ToolVersion = Version()
	fs := NewFlagSet(env, "anonymize", "cli.anonymize.usage")
	fs.StringVar(&o.RTPPayload, "rtp-payload", o.RTPPayload, env.Loc.T("cli.anonymize.flag.rtp_payload"))
	fs.StringVar(&o.TimeShift, "time-shift", o.TimeShift, env.Loc.T("cli.anonymize.flag.time_shift"))
	fs.BoolVar(&o.ScrubAgents, "scrub-agents", false, env.Loc.T("cli.anonymize.flag.scrub_agents"))
	fs.StringVar(&o.MappingOut, "mapping", "", env.Loc.T("cli.anonymize.flag.mapping"))
	fs.StringVar(&o.MappingIn, "mapping-in", "", env.Loc.T("cli.anonymize.flag.mapping_in"))
	fs.StringVar(&o.IdentifiersFile, "identifiers", "", env.Loc.T("cli.anonymize.flag.identifiers"))
	fs.BoolVar(&o.Verify, "verify", true, env.Loc.T("cli.anonymize.flag.verify"))
	fs.IntVar(&o.MaxIPv4, "max-ipv4", anonymize.MaxIPv4, env.Loc.T("cli.anonymize.flag.max_ipv4"))
	fs.StringVar(&o.ReportPath, "report", "", env.Loc.T("cli.anonymize.flag.report"))
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	usage := func(detail string) int {
		return Fail(env, errcode.Wrap(errcode.CLIUsage, errors.New(detail), "anonymize"), ExitUsage)
	}
	switch {
	case len(pos) != 2:
		return usage("expected <input> <output>")
	case o.RTPPayload != "zero" && o.RTPPayload != "drop" && o.RTPPayload != "keep":
		return usage("--rtp-payload must be zero, drop or keep")
	case o.TimeShift != "epoch" && o.TimeShift != "none":
		return usage("--time-shift must be epoch or none")
	case o.MaxIPv4 < 1 || o.MaxIPv4 > anonymize.MaxIPv4:
		return usage(fmt.Sprintf("--max-ipv4 must be between 1 and %d", anonymize.MaxIPv4))
	}
	o.Input, o.Output = pos[0], pos[1]
	if o.RTPPayload == "keep" {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.anonymize.warn_keep"))
	}
	rep, err := anonymize.Run(o)
	switch {
	case err == nil:
	case errcode.Is(err, errcode.InputUnparseable):
		return Fail(env, err, AnonExitInput)
	case errcode.Is(err, errcode.AnonIPv4PoolExhausted):
		return Fail(env, err, AnonExitPool)
	case errcode.Is(err, errcode.AnonSurvivors):
		return Fail(env, err, AnonExitSurvivors)
	case errcode.Is(err, errcode.AnonMappingInRepo):
		return Fail(env, err, AnonExitMapping)
	default:
		return Fail(env, err, ExitUsage)
	}
	n := 0
	for _, v := range rep.Identifiers {
		n += v
	}
	fmt.Fprintln(env.Stdout, env.Loc.T("cli.anonymize.done", rep.Packets-rep.FramesDropped, o.Output, n))
	return ExitOK
}
