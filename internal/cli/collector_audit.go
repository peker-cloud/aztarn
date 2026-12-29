// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	cadmin "github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// runCollectorAccessRecord checks the chain of the access record (spec 004
// contracts/cli.md).
func runCollectorAccessRecord(_ context.Context, env *Env, args []string) int {
	return verifyRecord(env, args, "access-record", i18n.Key("cli.collector.access_record.usage"), accesslog.Dir, func(dir string) cadmin.Verification { return cadmin.Verification(accesslog.Verify(dir)) })
}

// runCollectorAudit checks that of the administrative record (008).
func runCollectorAudit(_ context.Context, env *Env, args []string) int {
	return verifyRecord(env, args, "audit", i18n.Key("cli.collector.audit.usage"), cadmin.AuditDir, cadmin.VerifyAudit)
}

// verifyRecord reads the files itself: they can be large, and the collector
// does not spend its time on them.
func verifyRecord(env *Env, args []string, name, usage, dir string, verify func(stateDir string) cadmin.Verification) int {
	if len(args) == 0 || args[0] != "verify" && args[0] != "-h" && args[0] != "--help" {
		fmt.Fprintln(env.Stderr, env.Loc.T(usage))
		return ExitUsage
	}
	fs := NewFlagSet(env, "collector "+name+" verify", usage)
	file := configFlags(env, fs)
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	if args[0] == "verify" {
		args = args[1:]
	}
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T(usage))
		return ExitUsage
	}
	c, ok := loadConfigFile(env, file())
	if !ok {
		return CollectorExitConfig
	}
	v := verify(c.State.Dir)
	switch dir := filepath.Join(c.State.Dir, dir); {
	case *asJSON:
		printJSON(env, v)
	case !v.Verified:
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.access_record.broken", v.Error, v.Records))
	case v.Files == 0:
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.access_record.none", dir))
	default:
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.collector.access_record.verified", dir, v.Files, v.Records))
	}
	if !v.Verified {
		return CollectorExitRuntime
	}
	return ExitOK
}
