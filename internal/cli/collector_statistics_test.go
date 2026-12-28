// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Requirements: 006/FR-020
func TestStatisticsRecompute(t *testing.T) {
	cli.SetRecomputeAgain(time.Millisecond)
	e := newTokenEnv(t)
	e.group = "statistics"
	busy, written := 2, map[string]int{}
	e.recompute = func(_ context.Context, day storage.Date, part int, dry bool) (quality.Recomputed, error) {
		switch day.String() {
		case "2026-12-01":
			return quality.Recomputed{}, quality.ErrNoCalls
		case "2026-12-03":
			return quality.Recomputed{}, quality.ErrNotComplete
		case "2026-12-04":
			return quality.Recomputed{}, errcode.New(errcode.StorageUnreachable, "x")
		}
		if part == 2 && busy > 0 {
			busy--
			return quality.Recomputed{Next: part}, quality.ErrBusy
		}
		if !dry {
			written[day.String()]++
		}
		return quality.Recomputed{Calls: 10, Rows: 1, Next: (part + 1) % 4}, nil
	}
	out, _ := e.run("en", cli.CollectorExitSkipped, "recompute", "--from", "2026-12-01", "--to", "2026-12-03", "--dry-run")
	contains(t, out, "2026-12-01  not computed: the calls of this day are not stored\n", "2026-12-02  40 calls, 4 rows of difference would be written\n", "2026-12-03  not computed: calls of this day can still arrive\n")
	if len(written) != 0 || strings.Contains(e.audited(), "statistics") {
		t.Errorf("a dry run writes: %v, %s", written, e.audited())
	}
	busy = 2
	out, errOut := e.run("es", 0, "recompute", "--from", "2026-12-02", "--to", "2026-12-02")
	contains(t, out, "2026-12-02  40 llamadas, 4 filas de diferencia escritas\n")
	if n := strings.Count(errOut, "en espera"); n != 1 || written["2026-12-02"] != 4 {
		t.Errorf("told %d times that it waits, %v", n, written)
	}
	if n := strings.Count(e.audited(), `"action":"statistics.recompute","target":"2026-12-02","result":"ok"`); n != 1 {
		t.Errorf("%d records:\n%s", n, e.audited())
	}
	_, errOut = e.run("en", cli.CollectorExitRuntime, "recompute", "--from", "2026-12-04", "--to", "2026-12-04")
	contains(t, errOut, "AZ-1201")
	for _, args := range [][]string{{}, {"x"}, {"recompute"}, {"recompute", "--from", "2026-12-02"}, {"recompute", "--from", "2026-12-02", "--to", "2026-12-01"}, {"recompute", "--from", "1", "--to", "2"}} {
		e.run("en", cli.ExitUsage, args...)
	}
	e.audit.err = errcode.New(errcode.CollectorAuditUnwritable, "x")
	n := written["2026-12-02"]
	if e.run("en", cli.CollectorExitAudit, "recompute", "--from", "2026-12-02", "--to", "2026-12-02"); written["2026-12-02"] != n {
		t.Error("it changed something without a record")
	}
	e.audit.err = nil
	e.peer = admin.Peer{User: "somebody", Group: true}
	e.run("en", cli.CollectorExitDenied, "recompute", "--from", "2026-12-02", "--to", "2026-12-02")
	contains(t, e.audited(), `"action":"statistics.recompute","target":"2026-12-02","result":"refused","code":"AZ-1151"`)
}
