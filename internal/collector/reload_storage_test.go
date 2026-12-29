// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/maintain"
)

// lastAudit returns the newest audit record.
func lastAudit(t *testing.T, cfg *config.Config) (r admin.Record) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(cfg.State.Dir, admin.AuditDir, "audit-0001.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// Requirements: 003/FR-031, 003/FR-033
func TestReloadRetention(t *testing.T) {
	cfg, path := testConfig(t, "")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var logs syncBuf
	rt, err := New(cfg, path, &logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	// The storage is a list of days; what matters is when it is asked.
	asked := make(chan storage.Policy, 10)
	policy := func() storage.Policy { return maintain.PolicyOf(rt.Config()) }
	rt.maintenance = maintain.NewService(&maintain.Service{
		Runner:  maintain.Runner{Policy: policy, Clock: rt.Clock, Log: rt.Log, Events: rt.Events.Add, Metrics: rt.Metrics},
		Days:    func(context.Context) ([]storage.Day, error) { asked <- policy(); return nil, nil },
		Measure: func(context.Context) (map[storage.DayType]int64, error) { return nil, nil },
		At:      func() string { return "03:30" },
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); rt.maintenance.Loop(ctx) }()
	defer func() { cancel(); <-done }()
	next := func(what string) storage.Policy {
		t.Helper()
		select {
		case p := <-asked:
			return p
		case <-time.After(10 * time.Second):
			t.Fatalf("no maintenance: %s", what)
			return storage.Policy{}
		}
	}
	next("at the start")
	reload := func(retention string) error {
		t.Helper()
		y := strings.Replace(string(base), "{backend: memory}", "{backend: memory, retention: "+retention+"}", 1)
		if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := rt.Reload()
		return err
	}

	if err := reload("{calls: 10d, details: 5d}"); err != nil {
		t.Fatal(err)
	}
	if p := next("after the reload"); p.Retention[storage.TypeCall] != 240*time.Hour {
		t.Errorf("applied: %v", p.Retention)
	}
	want := []string{"storage.retention.calls: 30d -> 10d", "storage.retention.details: 15d -> 5d"}
	if r := lastAudit(t, cfg); r.Action != admin.ActionConfigReload || r.Result != admin.ResultOK || !slices.Equal(r.Changes, want) {
		t.Errorf("audit record %+v", r)
	}

	// A detail without its call could not be found.
	if err := reload("{calls: 5d, details: 10d}"); !errors.Is(err, ErrReload) || !strings.Contains(err.Error(), "storage.retention.details") {
		t.Errorf("details kept longer than calls: %v", err)
	}
	if r := lastAudit(t, cfg); r.Result != admin.ResultRefused || len(r.Changes) != 0 {
		t.Errorf("audit record %+v", r)
	}

	// Without its audit record a retention does not change; other settings do.
	audit := filepath.Join(cfg.State.Dir, admin.AuditDir)
	if err := os.Rename(audit, audit+"-away"); err != nil {
		t.Fatal(err)
	}
	err = reload("{calls: 1d, details: 1d}")
	if e, ok := errors.AsType[*errcode.Error](err); !errors.Is(err, ErrReload) || !ok || e.Code != errcode.CollectorAuditUnwritable {
		t.Errorf("without the audit file: %v", err)
	}
	if d := rt.Config().Storage.Retention.Calls.D(); d != 240*time.Hour {
		t.Errorf("retention is %s", d)
	}
	select {
	case <-asked:
		t.Error("a refused reload started maintenance")
	default:
	}
	if err := reload("{calls: 10d, details: 5d}, read_timeout: 9s"); err != nil {
		t.Errorf("a reload that changes no retention: %v", err)
	}
	if err := os.Rename(audit+"-away", audit); err != nil {
		t.Fatal(err)
	}
	if r := lastAudit(t, cfg); r.Result != admin.ResultRefused || !admin.VerifyAudit(cfg.State.Dir).Verified {
		t.Errorf("audit record %+v", r)
	}
}
