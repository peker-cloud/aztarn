// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
)

const stateSecret = "a-secret-of-a-test-with-enough-characters"

// movedClock is the real one some time later.
type movedClock struct {
	clock.Clock
	by atomic.Int64
}

func (c *movedClock) Now() time.Time { return c.Clock.Now().Add(time.Duration(c.by.Load())) }

// watcher receives what a collector says of itself.
type watcher struct {
	*receivers.Webhook
	t     *testing.T
	heard []string // event and type, without repetitions
}

func watchState(t *testing.T, cfg *config.Config) *watcher {
	t.Helper()
	r := &watcher{Webhook: receivers.NewWebhook(stateSecret, false), t: t}
	t.Cleanup(r.Close)
	t.Setenv("AZTARN_TEST_ALERTS", stateSecret)
	cfg.Alerts.Destinations = []config.AlertDestination{{Name: "noc", Kind: config.KindWebhook, URL: r.URL, SecretEnv: "AZTARN_TEST_ALERTS", AllowUnencrypted: true}}
	return r
}

func stateRules(t *testing.T, rt *Runtime, types ...string) {
	t.Helper()
	doc := *rt.Definitions.Current().Document()
	doc.Alerts.Rules = nil
	for _, name := range types {
		r := definitions.AlertTemplateOf(name).Rule
		r.Name, r.Enabled, r.For, r.RecoverAfter, r.Destinations = name, true, new(0), new(0), []string{"noc"}
		doc.Alerts.Rules = append(doc.Alerts.Rules, r)
	}
	if _, err := rt.Definitions.Change(doc.Version, "test", &doc, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

// told evaluates until the receiver has heard something, and only once.
func (r *watcher) told(rt *Runtime, want string) {
	r.t.Helper()
	eventually(r.t, want, func() bool {
		rt.Alerts.Evaluate()
		for _, q := range r.Got() {
			var doc struct {
				Alerts []struct {
					Event  string
					Rule   struct{ Type string }
					Object struct{ Name string }
				}
			}
			if err := json.Unmarshal(q.Body, &doc); err != nil || !q.Signed {
				r.t.Fatalf("%v: %s", err, q.Body)
			}
			for _, a := range doc.Alerts {
				if s := strings.TrimSpace(a.Event + " " + a.Rule.Type + " " + a.Object.Name); !slices.Contains(r.heard, s) {
					r.heard = append(r.heard, s)
				}
			}
		}
		return slices.Contains(r.heard, want)
	})
}

// A node that sends nothing, writes that are paused and an upload that fails
// are told while they last. After a restart nobody hears that the nodes are
// silent only because the collector was not there.
//
// Requirements: 009/FR-001, 009/FR-002, 009/FR-015
func TestAlertsOfItsState(t *testing.T) {
	db := sqliteDB(t)
	cfg, path := db.config(t)
	fillDay(t, db, cfg, storage.DateOf(time.Now()).Add(-4))
	t.Setenv("AZTARN_TEST_S3", "test-key-of-a-test")
	a := &cfg.Storage.Archive
	a.Enabled, a.Endpoint, a.Region, a.Bucket, a.AccessKeyEnv, a.SecretKeyEnv = true, "http://127.0.0.1:1", "test", "calls", "AZTARN_TEST_S3", "AZTARN_TEST_S3"
	cfg.Storage.Disk.Path, cfg.Storage.Disk.MinFreePct = t.TempDir(), 10
	to := watchState(t, cfg)

	clk := &movedClock{Clock: clock.Real()}
	to.Now = clk.Now
	var free atomic.Uint64
	free.Store(500)
	start := func() (*Runtime, func()) {
		rt, err := New(cfg, path, &syncBuf{}, clk)
		if err != nil {
			t.Fatal(err)
		}
		rt.volume = func(string) (storage.Volume, error) { return storage.Volume{Free: free.Load(), Total: 1000}, nil }
		return rt, serveRuntime(t, rt)
	}
	rt, stop := start()
	rt.Nodes.HEPPacket("gw-a", 1, nodes.AuthNone, clk.Now())
	id := rt.Nodes.List()[0].ID
	stateRules(t, rt, definitions.AlertNodeSilent, definitions.AlertStoragePaused, definitions.AlertArchive)
	to.told(rt, "started archive")

	free.Store(50)
	to.told(rt, "started storage_paused")
	free.Store(500)
	to.told(rt, "ended storage_paused")

	clk.by.Add(int64(10 * time.Minute))
	to.told(rt, "started node_silent "+id)
	rt.Nodes.HEPPacket("gw-a", 1, nodes.AuthNone, clk.Now())
	to.told(rt, "ended node_silent "+id)

	// Ten minutes without a collector are not ten minutes of silence.
	stop()
	clk.by.Add(int64(10 * time.Minute))
	to.heard = nil
	rt, stop = start()
	for range 4 {
		rt.Alerts.Evaluate()
		clk.by.Add(int64(15 * time.Second))
	}
	for _, x := range rt.Alerts.Alerts() {
		if x.Type == definitions.AlertNodeSilent {
			t.Errorf("%+v", x)
		}
	}
	if list := rt.Alerts.Alerts(); len(list) != 1 || list[0].Type != definitions.AlertArchive || list[0].State != alerts.StateFiring {
		t.Errorf("%d alerts go on: %+v", len(list), list)
	}
	stop()
	for _, q := range to.Got() {
		if strings.Contains(string(q.Body), "node_silent") || strings.Contains(string(q.Body), `"started"`) {
			t.Errorf("told after the restart: %s", q.Body)
		}
	}
}
