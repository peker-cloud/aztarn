// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// CollectorExitSkipped: some days were not computed again.
const CollectorExitSkipped = 11

// recomputeAgain is how long the command waits when the collector is busy
// with the calls that arrive. Tests replace it.
var recomputeAgain = time.Second

// statisticsReply is admin.StatisticsReply.
type statisticsReply struct {
	Calls  int    `json:"calls"`
	Rows   int    `json:"rows"`
	Next   int    `json:"next"`
	Reason string `json:"reason"`
}

var recomputeReasons = map[string]string{
	"not_complete":  i18n.Key("cli.collector.statistics.not_complete"),
	"no_calls":      i18n.Key("cli.collector.statistics.no_calls"),
	"no_statistics": i18n.Key("cli.collector.statistics.no_statistics"),
}

// runCollectorStatistics computes the statistics of days again (spec 006
// contracts/configuration.md).
func runCollectorStatistics(ctx context.Context, env *Env, args []string) int {
	usage := func() int {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.collector.statistics.usage"))
		return ExitUsage
	}
	if len(args) == 0 || args[0] != "recompute" {
		return usage()
	}
	fs, socket := socketFlag(env, "collector statistics recompute", "cli.collector.statistics.usage")
	from := fs.String("from", "", i18n.Key("cli.collector.statistics.flag.from"))
	to := fs.String("to", "", i18n.Key("cli.collector.statistics.flag.to"))
	dry := fs.Bool("dry-run", false, i18n.Key("cli.collector.statistics.flag.dry_run"))
	if code, ok := ParseFlags(env, fs, args[1:]); !ok {
		return code
	}
	first, err1 := writeq.ParseDate(*from)
	last, err2 := writeq.ParseDate(*to)
	if fs.NArg() > 0 || err1 != nil || err2 != nil || last < first {
		return usage()
	}
	code := ExitOK
	for d := first; d <= last; d = d.Add(1) {
		sum, exit := recomputeDay(ctx, env, *socket, d, *dry)
		if exit != ExitOK {
			return exit
		}
		switch key, skipped := recomputeReasons[sum.Reason]; {
		case skipped:
			fmt.Fprintf(env.Stdout, "%s  %s\n", d, env.Loc.T(key))
			code = CollectorExitSkipped
		case *dry:
			fmt.Fprintf(env.Stdout, "%s  %s\n", d, env.Loc.T("cli.collector.statistics.would", sum.Calls, sum.Rows))
		default:
			fmt.Fprintf(env.Stdout, "%s  %s\n", d, env.Loc.T("cli.collector.statistics.done", sum.Calls, sum.Rows))
		}
	}
	return code
}

// recomputeDay asks for one part of a day after the other.
func recomputeDay(ctx context.Context, env *Env, socket string, d writeq.Date, dry bool) (sum statisticsReply, code int) {
	told := false
	for {
		b, code := admin(ctx, env, socket, AdminRequest{Cmd: "statistics_recompute", Day: d.String(), Part: sum.Next, DryRun: dry})
		if code != ExitOK {
			return sum, code
		}
		var r statisticsReply
		if err := json.Unmarshal(b, &r); err != nil {
			return sum, Fail(env, errcode.Wrap(errcode.CollectorAdminUnavailable, err, socket), CollectorExitRuntime)
		}
		sum.Calls += r.Calls
		sum.Rows += r.Rows
		sum.Next, sum.Reason = r.Next, r.Reason
		if r.Reason == "busy" {
			if !told {
				fmt.Fprintf(env.Stderr, "%s  %s\n", d, env.Loc.T("cli.collector.statistics.busy"))
				told = true
			}
			select {
			case <-time.After(recomputeAgain):
				continue
			case <-ctx.Done():
				return sum, CollectorExitRuntime
			}
		}
		if r.Reason != "" || r.Next == 0 {
			return sum, ExitOK
		}
	}
}
