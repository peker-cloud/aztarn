// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage && !integration

package collector

import (
	"encoding/json"
	"testing"

	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

func jsonOf(s string, v any) error { return json.Unmarshal([]byte(s), v) }

// In server mode, with the database down.
//
// Requirements: 008/FR-015
func TestAccountsWithoutTheDatabase(t *testing.T) {
	p, through := newProxy(t, pg.NewRoles(t))
	cfg, path := postgresConfig(t, through)
	cfg.API.Listen = "127.0.0.1:0"
	rt, _, _ := serve(t, cfg, path)
	p.set(true)
	busyCall(t, rt, "during@example.com")
	eventually(t, "the database does not answer", func() bool { return rt.Queue.Failing() })
	accountsWork(t, rt, cfg)
	if !rt.Queue.Failing() {
		t.Error("the database answered meanwhile")
	}
}
