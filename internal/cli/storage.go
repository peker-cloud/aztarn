// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ladder"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

func init() {
	Register(Command{Name: "storage", Short: i18n.Key("cli.storage.short"), Run: runStorage})
	storage.SetBinaryVersion(version)
}

func isHelp(arg string) bool {
	return slices.Contains([]string{"-h", "--help", "-help", "help"}, arg)
}

// pending is a command of spec 003 whose phase is not implemented yet: it
// answers -h and otherwise says so and fails.
func pending(env *Env, name, usageKey string, args []string) int {
	if len(args) > 0 && isHelp(args[0]) {
		fmt.Fprintln(env.Stdout, env.Loc.T(usageKey))
		return ExitOK
	}
	fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.not_implemented", name))
	return CollectorExitRuntime
}

func runStorage(ctx context.Context, env *Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.usage"))
		return ExitUsage
	}
	if isHelp(args[0]) {
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.storage.usage"))
		return ExitOK
	}
	switch args[0] {
	case "check":
		return runStorageCheck(ctx, env, args[1:])
	case "days":
		return runStorageDays(ctx, env, args[1:])
	case "call":
		return runStorageCall(ctx, env, args[1:])
	case "maintain":
		return runStorageMaintain(ctx, env, args[1:])
	case "rehydrate":
		return pending(env, "storage rehydrate", "cli.storage.rehydrate.usage", args[1:])
	}
	return Fail(env, errcode.New(errcode.CLIUnknownCommand, "storage "+args[0]), ExitUsage)
}

// StorageExitNotFound is the exit code of a call that is not stored.
const StorageExitNotFound = 8

func postgresOptions(c *config.Config) postgres.Options {
	return postgres.FromConfig(func() *config.Config { return c }, config.HostEnv(), clock.Real(), metrics.New())
}

func maintenanceConfigured(c *config.Config) bool {
	m := &c.Storage.Postgres.Maintenance
	return m.DSNEnv != "" || m.DSNFile != ""
}

// maintenanceFlag adds --maintenance-dsn-file, for every command that needs
// the maintenance credential. The returned function applies it: the file
// replaces what the configuration names (FR-037).
func maintenanceFlag(env *Env, fs *flag.FlagSet) func(*config.Config) {
	file := fs.String("maintenance-dsn-file", "", env.Loc.T("cli.storage.flag.maintenance"))
	return func(c *config.Config) {
		if *file != "" {
			m := &c.Storage.Postgres.Maintenance
			m.DSNEnv, m.DSNFile = "", *file
		}
	}
}

func printJSON(env *Env, v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return Fail(env, err, CollectorExitRuntime)
	}
	fmt.Fprintln(env.Stdout, string(b))
	return ExitOK
}

// StorageCheck is the answer of `aztarn storage check --json`.
type StorageCheck struct {
	Backend string `json:"backend"`
	OK      bool   `json:"ok"`
	// Schema is the version that this program needs.
	Schema int                   `json:"schema"`
	Roles  []postgres.RoleReport `json:"roles"` // empty with SQLite
	Files  *StorageCheckFiles    `json:"files,omitempty"`
	Disk   StorageCheckDisk      `json:"disk"`
}

// StorageCheckFiles is the data directory of SQLite.
type StorageCheckFiles struct {
	Dir    string `json:"dir"`
	Schema int    `json:"schema"`
	Error  string `json:"error,omitempty"`
}

// StorageCheckDisk holds the configured limits and what can be measured
// from here.
type StorageCheckDisk struct {
	Path       string `json:"path,omitempty"`
	MinFreePct int    `json:"min_free_pct"`
	MaxBytes   int64  `json:"max_bytes,omitempty"`
	Bytes      *int64 `json:"bytes,omitempty"` // stored now
	Error      string `json:"error,omitempty"`
}

func runStorageCheck(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "storage check", "cli.storage.check.usage")
	file := configFlags(env, fs)
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	maint := maintenanceFlag(env, fs)
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.check.usage"))
		return ExitUsage
	}
	c, ok := loadConfigFile(env, file())
	if !ok {
		return CollectorExitConfig
	}
	if code, none := noStoredData(env, c, "storage check"); none {
		return code
	}
	maint(c)
	d := &c.Storage.Disk
	rep := StorageCheck{
		Backend: c.Storage.Backend, OK: true, Roles: []postgres.RoleReport{},
		Disk: StorageCheckDisk{Path: c.Storage.DiskPath(), MinFreePct: d.MinFreePct, MaxBytes: int64(d.MaxBytes)},
	}
	if p := rep.Disk.Path; p != "" {
		if _, err := os.Stat(p); err != nil {
			rep.Disk.Error, rep.OK = err.Error(), false
		}
	}
	if c.Storage.Backend == config.BackendSQLite {
		checkFiles(ctx, c, &rep)
	} else {
		checkRoles(ctx, c, &rep)
	}
	if *asJSON {
		printJSON(env, rep)
	} else {
		fmt.Fprint(env.Stdout, renderStorageCheck(env.Loc, &rep, maintenanceConfigured(c)))
	}
	if !rep.OK {
		return CollectorExitRuntime
	}
	return ExitOK
}

// checkFiles opens the data directory without migrating it.
func checkFiles(ctx context.Context, c *config.Config, rep *StorageCheck) {
	f := &StorageCheckFiles{Dir: c.Storage.SQLite.Dir}
	rep.Files, rep.Schema = f, sqlite.KnownSchema()
	r, err := sqlite.OpenReader(ctx, sqliteOptions(c))
	if err == nil {
		defer func() { _ = r.Close() }() // nothing was written
		rep.Disk.Bytes = storedBytes(ctx, r)
		f.Schema, err = r.Version(ctx)
	}
	if err != nil {
		f.Error, rep.OK = err.Error(), false
	}
}

// checkRoles connects with each role.
func checkRoles(ctx context.Context, c *config.Config, rep *StorageCheck) {
	o := postgresOptions(c)
	rep.Schema = postgres.KnownSchema()
	roles := []postgres.Role{postgres.RoleWriter, postgres.RoleReader}
	if maintenanceConfigured(c) {
		roles = append(roles, postgres.RoleMaintenance)
	}
	for _, r := range roles {
		rr := postgres.CheckRole(ctx, o, r)
		rep.Roles = append(rep.Roles, rr)
		rep.OK = rep.OK && rr.Connected && rr.Error == "" && len(rr.Rights) == 0 && rr.Schema == rep.Schema
		if r == postgres.RoleReader && rr.Connected {
			reader := postgres.NewReader(o)
			rep.Disk.Bytes = storedBytes(ctx, reader)
			reader.Close()
		}
	}
}

// storedBytes is nil when the size could not be measured.
func storedBytes(ctx context.Context, r storedData) *int64 {
	sizes, err := r.Measure(ctx)
	if err != nil {
		return nil
	}
	var n int64
	for _, b := range sizes {
		n += b
	}
	return &n
}

func renderStorageCheck(loc i18n.Localizer, r *StorageCheck, maintenance bool) string {
	var b strings.Builder
	line := func(key string, args ...any) { b.WriteString(loc.T("cli.storage.check."+key, args...) + "\n") }
	for _, x := range r.Roles {
		if !x.Connected {
			line("role_down", x.Role, x.Error)
			continue
		}
		line("role", x.Role, x.User, x.Schema, r.Schema)
		if x.Error != "" {
			line("role_error", x.Error)
		}
		for _, d := range x.Rights {
			line("role_right", d)
		}
		switch {
		case x.Error != "":
		case x.Schema < r.Schema:
			line("pending", r.Schema-x.Schema)
		case x.Schema > r.Schema:
			line("newer")
		}
	}
	switch f := r.Files; {
	case f != nil && f.Error != "":
		line("files_error", f.Dir, f.Error)
	case f != nil:
		line("files", f.Dir, f.Schema, r.Schema)
	case !maintenance:
		line("no_maintenance")
	}
	if r.Disk.Bytes != nil {
		line("size", *r.Disk.Bytes>>20)
	}
	if r.Disk.Path != "" {
		line("disk_path", r.Disk.Path, r.Disk.MinFreePct)
	}
	if r.Disk.Error != "" {
		line("role_error", r.Disk.Error)
	}
	if r.Disk.MaxBytes > 0 {
		line("disk_max", r.Disk.MaxBytes>>20)
	}
	if r.OK {
		line("ok")
	} else {
		line("not_ok")
	}
	return b.String()
}

// StoredCallView is the answer of `aztarn storage call --json`.
type StoredCallView struct {
	State      storage.State   `json:"state"`
	Archived   bool            `json:"archived"`
	Rehydrated bool            `json:"rehydrated"`
	Call       *storageCallRow `json:"call,omitempty"`
	Hops       []StoredHop     `json:"hops"`
	// Unreadable names the schema and dictionary of a detail that this
	// version cannot read.
	Unreadable string `json:"unreadable,omitempty"`
}

// storageCallRow is the summary without the stored block, which is shown
// as hops.
type storageCallRow struct {
	*storage.CallRow
	UUID         string    `json:"call_uuid"`
	Detail       *struct{} `json:"detail,omitempty"`
	DetailDictID *struct{} `json:"detail_dict_id,omitempty"`
}

// StoredHop is one line of the ladder.
type StoredHop struct {
	AtUS     int64  `json:"at_us"`
	Src      string `json:"src"`
	Dst      string `json:"dst"`
	Message  string `json:"message"`
	OffsetUS int64  `json:"offset_us"`
	Late     bool   `json:"late"`
}

// parseUUID accepts the 8-4-4-4-12 form, and the same without hyphens.
func parseUUID(s string) (u writeq.UUID, err error) {
	h := strings.ReplaceAll(s, "-", "")
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != len(u) || len(s) != len(h) && !strings.EqualFold(s, writeq.UUID(b).String()) {
		return u, errors.New("not a UUID")
	}
	return writeq.UUID(b), nil
}

func runStorageCall(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "storage call", "cli.storage.call.usage")
	file := configFlags(env, fs)
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	pos, code, ok := ParseArgs(env, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.call.usage"))
		return ExitUsage
	}
	id, err := parseUUID(pos[0])
	if err != nil {
		return Fail(env, errcode.Wrap(errcode.CLIUsage, fmt.Errorf("%q: %w", pos[0], err), "storage call"), ExitUsage)
	}
	c, ok := loadConfigFile(env, file())
	if !ok {
		return CollectorExitConfig
	}
	if code, none := noStoredData(env, c, "storage call"); none {
		return code
	}
	r, done, err := openStored(ctx, c)
	if err != nil {
		return Fail(env, storageError(err), CollectorExitRuntime)
	}
	defer done()
	sc, err := r.ReadCall(ctx, storage.CallRef{UUID: id})
	if err != nil {
		return Fail(env, storageError(err), CollectorExitRuntime)
	}
	if sc.State == storage.StateNotFound {
		if *asJSON {
			printJSON(env, StoredCallView{State: sc.State, Hops: []StoredHop{}})
		} else {
			fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.call.not_found", id.String()))
		}
		return StorageExitNotFound
	}
	if *asJSON {
		return printJSON(env, storedCallView(sc))
	}
	fmt.Fprint(env.Stdout, renderStoredCall(env.Loc, sc))
	return ExitOK
}

func storedCallView(sc *storage.StoredCall) StoredCallView {
	v := StoredCallView{
		State: sc.State, Archived: sc.Archived, Rehydrated: sc.Rehydrated, Unreadable: sc.Version, Hops: []StoredHop{},
		Call: &storageCallRow{CallRow: &sc.Row, UUID: sc.Row.UUID.String()},
	}
	number := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n } // "" is 0
	for _, l := range ladder.Stored(sc.Detail, sc.Additions) {
		v.Hops = append(v.Hops, StoredHop{AtUS: number(l.At), Src: l.Src, Dst: l.Dst, Message: l.Message, OffsetUS: number(l.OffsetUS), Late: l.Late})
	}
	return v
}

// renderStoredCall shows the summary and the ladder. Unknown values are
// shown as "-", never as zero.
func renderStoredCall(loc i18n.Localizer, sc *storage.StoredCall) string {
	var b strings.Builder
	line := func(key string, args ...any) { b.WriteString(loc.T("cli.storage.call."+key, args...) + "\n") }
	str := func(s *string) string {
		if s == nil {
			return "-"
		}
		return ladder.Printable(*s)
	}
	ms := func(n *int64) string {
		if n == nil {
			return "-"
		}
		return (time.Duration(*n) * time.Millisecond).String()
	}
	list := func(l []string) string {
		if len(l) == 0 {
			return "-"
		}
		return ladder.Printable(strings.Join(l, ", "))
	}
	r := &sc.Row
	fmt.Fprintf(&b, "call %s\n", r.UUID)
	line("call_id", ladder.Printable(r.CallID))
	line("parties", str(r.Caller), str(r.Callee))
	line("times", r.FirstAt.UTC().Format(time.RFC3339Nano), r.LastAt.UTC().Format(time.RFC3339Nano))
	line("durations", ms(r.SetupMS), ms(r.DurationMS))
	line("result", str(r.Outcome), ladder.Printable(r.CloseReason), str(r.ReleasedBy))
	line("nodes", list(r.Nodes), list(r.Codecs))
	if r.Partial {
		line("partial")
	}
	if sc.Archived {
		line("archived")
	}
	if sc.Rehydrated {
		line("rehydrated")
	}
	switch sc.State {
	case storage.StateDetailExpired:
		line("detail_expired")
	case storage.StateDetailTooLarge:
		line("detail_too_large")
	case storage.StateDetailUnreadable:
		var schema, dict int
		_, _ = fmt.Sscanf(sc.Version, "schema %d, dictionary %d", &schema, &dict)
		b.WriteString(errcode.New(errcode.StorageDetailUnreadable, schema, dict).Localized(loc) + "\n")
	}
	if lines := ladder.Stored(sc.Detail, sc.Additions); len(lines) > 0 {
		b.WriteByte('\n')
		for _, l := range lines {
			l.Write(&b)
		}
	}
	return b.String()
}
