// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage && !integration

package collector

import (
	"path/filepath"
	"testing"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

// The database stops: who watches it is told, and also when it answers again,
// although nothing can be stored meanwhile.
//
// Requirements: 009/FR-002, 009/FR-015, 009/FR-027
func TestAlertWithoutTheDatabase(t *testing.T) {
	p, through := newProxy(t, pg.NewRoles(t))
	cfg, path := postgresConfig(t, through)
	to := watchState(t, cfg)
	rt, err := New(cfg, path, &syncBuf{}, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	rt.volume = halfFree
	stop := serveRuntime(t, rt)
	stateRules(t, rt, definitions.AlertStorageUnavailable)
	rt.Alerts.Evaluate()

	p.set(true)
	busyCall(t, rt, "without@example.com")
	to.told(rt, "started storage_unavailable")
	files, err := filepath.Glob(filepath.Join(cfg.State.Dir, alerts.Directory, "*"))
	if err != nil || len(files) != 1 {
		t.Errorf("%v %v", files, err)
	}
	p.set(false)
	to.told(rt, "ended storage_unavailable")
	eventually(t, "the history", func() bool {
		rt.Alerts.Evaluate()
		files, _ := filepath.Glob(filepath.Join(cfg.State.Dir, alerts.Directory, "history-*"))
		return len(files) == 1
	})
	eventually(t, "the call stored", func() bool { return rt.Queue.Len() == 0 })
	if n := len(rt.Alerts.Alerts()); n != 0 {
		t.Errorf("%d alerts", n)
	}
	stop()
}
