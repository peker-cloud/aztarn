// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/maintain"
)

// StorageExitRunning is the exit code of a maintenance run while another
// one is in progress.
const StorageExitRunning = 10

func runStorageMaintain(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "storage maintain", "cli.storage.maintain.usage")
	file := configFlags(env, fs)
	maint := maintenanceFlag(env, fs)
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.maintain.usage"))
		return ExitUsage
	}
	f := file()
	c, err := config.LoadMode(f.path, f.standalone)
	if err != nil {
		printCollectorConfigErrors(env, f.path, err)
		return CollectorExitConfig
	}
	if code, none := noStoredData(env, c, "storage maintain"); none {
		return code
	}
	maint(c)
	if errs := config.CheckMaintenance(c, config.HostEnv()); len(errs) > 0 {
		printCollectorConfigErrors(env, f.path, errs)
		return CollectorExitConfig
	}
	m, done, err := openMaintenance(ctx, c)
	if errcode.Is(err, errcode.StorageOtherWriter) {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.maintain.in_use", c.Storage.SQLite.Dir))
		return StorageExitRunning
	}
	if err != nil {
		return Fail(env, storageError(err), CollectorExitRuntime)
	}
	defer done()
	// Drops and failed steps go to the log, as in the service (FR-014).
	log, reg := slog.New(slog.NewJSONHandler(env.Stderr, nil)), metrics.New()
	r := maintain.Runner{
		Policy: func() storage.Policy { return maintain.PolicyOf(c) }, Clock: clock.Real(), Log: log, Metrics: reg,
		// Every event is logged: the service's log keeps one per minute.
		Events:  func(e observe.Event) { observe.NewEventLog(log, clock.Real(), reg).Add(e) },
		Archive: maintain.UploaderOf(func() *config.Config { return c }, config.HostEnv(), clock.Real(), reg),
	}
	if c.Storage.Disk.EarlyDrop {
		r.Disk = diskGuard(c, m, log, reg)
	}
	res, err := r.Run(ctx, m)
	fmt.Fprint(env.Stdout, renderMaintenance(env.Loc, &res, err == nil))
	switch {
	case errors.Is(err, maintain.ErrRunning):
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.maintain.running"))
		return StorageExitRunning
	case err != nil:
		return Fail(env, storageError(err), CollectorExitRuntime)
	case res.Failed > 0 || ctx.Err() != nil:
		return CollectorExitRuntime
	}
	return ExitOK
}

// diskGuard measures the limits for early dropping, which happens in the run
// that has the credential (FR-037). It records no pause: the service does.
func diskGuard(c *config.Config, m storage.Maintainer, log *slog.Logger, reg *metrics.Registry) *storage.DiskGuard {
	g := &storage.DiskGuard{
		Limits: func() storage.DiskLimits { return maintain.DiskLimits(c) }, Clock: clock.Real(), Log: log, Metrics: reg,
		Stored: func(ctx context.Context) (n int64, err error) {
			sizes, err := m.Measure(ctx)
			for _, b := range sizes {
				n += b
			}
			return n, err
		},
	}
	if p := c.Storage.DiskPath(); p != "" {
		g.Free = func() (storage.Volume, error) { return storage.FreeSpace(p) }
	}
	return g
}

func renderMaintenance(loc i18n.Localizer, res *maintain.Result, done bool) string {
	var b strings.Builder
	line := func(key string, args ...any) { b.WriteString(loc.T("cli.storage.maintain."+key, args...) + "\n") }
	num := func(n *int64) int64 {
		if n == nil {
			return 0
		}
		return *n
	}
	for _, j := range res.Jobs {
		switch {
		case j.Result != storage.JobOK:
			step := strings.TrimSpace(string(j.Kind) + " " + string(j.Type))
			day := "-"
			if j.Day != 0 {
				day = j.Day.String()
			}
			e := errcode.New(errcode.StorageStepFailed, step, day)
			if j.Kind == storage.JobArchive {
				e = errcode.New(errcode.StorageArchiveFailed, day)
			}
			b.WriteString(e.Localized(loc) + "\n")
		case j.Kind == storage.JobMigrate:
			line("migrate")
		case j.Kind == storage.JobPrepare:
			line("prepare", j.Day)
		case j.Kind == storage.JobDrop:
			line("drop", j.Type, j.Day, num(j.Bytes)>>10)
		case j.Kind == storage.JobFreeze:
			line("freeze", j.Type, j.Day, num(j.Rows), num(j.Bytes)>>10)
		case j.Kind == storage.JobArchive:
			line("archive", j.Day, num(j.Rows), num(j.Bytes)>>10)
		}
	}
	if len(res.Jobs) == 0 && done {
		line("nothing")
	}
	if res.Waiting > 0 {
		line("waiting", res.Waiting)
	}
	return b.String()
}

// StorageDayView is one entry of `aztarn storage days --json`.
type StorageDayView struct {
	Day   string           `json:"day"`
	Type  storage.DayType  `json:"type"`
	State storage.DayState `json:"state"`
	// Rows is absent until the day is frozen, and Bytes when it was not
	// measured.
	Rows  *int64 `json:"rows,omitempty"`
	Bytes *int64 `json:"bytes,omitempty"`
	// WaitingArchive: expired, and kept until its upload is confirmed.
	WaitingArchive bool               `json:"waiting_archive"`
	ArchivedAt     *time.Time         `json:"archived_at,omitempty"`
	Rehydrated     bool               `json:"rehydrated"`
	ExpiresAt      *time.Time         `json:"expires_at,omitempty"`
	DroppedAt      *time.Time         `json:"dropped_at,omitempty"`
	DropReason     storage.DropReason `json:"drop_reason,omitempty"`
}

func runStorageDays(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "storage days", "cli.storage.days.usage")
	file := configFlags(env, fs)
	asJSON := fs.Bool("json", false, env.Loc.T("cli.collector.flag.json"))
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.storage.days.usage"))
		return ExitUsage
	}
	c, ok := loadConfigFile(env, file())
	if !ok {
		return CollectorExitConfig
	}
	if code, none := noStoredData(env, c, "storage days"); none {
		return code
	}
	r, done, err := openStored(ctx, c)
	if err != nil {
		return Fail(env, storageError(err), CollectorExitRuntime)
	}
	defer done()
	days, err := r.Days(ctx)
	var sizes map[storage.TypeDay]int64
	if err == nil {
		sizes, err = r.DaySizes(ctx)
	}
	if err != nil {
		return Fail(env, storageError(err), CollectorExitRuntime)
	}
	views := dayViews(days, sizes, maintain.PolicyOf(c), time.Now())
	if *asJSON {
		return printJSON(env, views)
	}
	fmt.Fprint(env.Stdout, renderDays(env.Loc, views))
	return ExitOK
}

func dayViews(days []storage.Day, sizes map[storage.TypeDay]int64, p storage.Policy, now time.Time) []StorageDayView {
	waiting := map[storage.TypeDay]bool{}
	for _, d := range storage.MakePlan(days, p, now).Waiting {
		waiting[d] = true
	}
	out := make([]StorageDayView, 0, len(days))
	for _, d := range days {
		k := storage.TypeDay{Type: d.Type, Day: d.Day}
		v := StorageDayView{
			Day: d.Day.String(), Type: d.Type, State: p.Rule.State(d, now), Rows: d.Rows, Bytes: d.Bytes, WaitingArchive: waiting[k],
			ArchivedAt: d.ArchivedAt, Rehydrated: d.Origin == storage.OriginRehydrated, ExpiresAt: d.ExpiresAt, DroppedAt: d.DroppedAt, DropReason: d.DropReason,
		}
		if n, ok := sizes[k]; ok {
			v.Bytes = &n
		}
		out = append(out, v)
	}
	return out
}

// renderDays lists the stored days, newest first, and counts the dropped
// ones.
func renderDays(loc i18n.Localizer, days []StorageDayView) string {
	var b strings.Builder
	t := func(key string, args ...any) string { return loc.T("cli.storage."+key, args...) }
	b.WriteString(t("days.header") + "\n")
	num := func(n *int64, shift int) string {
		if n == nil {
			return "-"
		}
		return strconv.FormatInt(*n>>shift, 10)
	}
	dropped := 0
	for i := len(days) - 1; i >= 0; i-- {
		d := &days[i]
		if d.State == storage.DayDropped {
			dropped++
			continue
		}
		archive := "-"
		switch {
		case d.Rehydrated && d.ExpiresAt != nil:
			archive = t("days.rehydrated", d.ExpiresAt.UTC().Format(time.RFC3339))
		case d.ArchivedAt != nil:
			archive = d.ArchivedAt.UTC().Format(time.RFC3339)
		case d.WaitingArchive:
			archive = t("days.waiting")
		}
		fmt.Fprintf(&b, "%-10s  %-13s  %-9s %-10s  %-10s  %s\n", d.Day, d.Type, t("state."+string(d.State)), num(d.Rows, 0), num(d.Bytes, 10), archive)
	}
	if dropped > 0 {
		b.WriteString(t("days.dropped", dropped) + "\n")
	}
	return b.String()
}
