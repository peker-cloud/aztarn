// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts/notify/zabbix"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
)

// Time of the values that Zabbix gets of each trunk. A sample can be a moment
// early or late.
const (
	valuesOver  = 5 * time.Minute
	valuesEarly = 15 * time.Second
	valuesLate  = time.Minute + valuesEarly
)

type sample struct {
	at     time.Time
	trunks map[string]metrics.TrunkCount
}

// trunkValues gives a destination the values of its trunks and nodes. It keeps
// the counts of the last minutes.
type trunkValues struct {
	rt      *Runtime
	tenants []string // only what is of these; empty: everything

	mu      sync.Mutex
	samples []sample
}

func (v *trunkValues) allowed(tenant string) bool {
	return len(v.tenants) == 0 || tenant != "" && slices.Contains(v.tenants, tenant)
}

func (v *trunkValues) get() (trunks []zabbix.Trunk, list []zabbix.Node) {
	rt := v.rt
	now := rt.Clock.Now()
	rt.page.Progress()
	counts := rt.page.Calls.Trunks()
	set := rt.Definitions.Current()

	v.mu.Lock()
	if n := len(v.samples); n == 0 || now.Sub(v.samples[n-1].at) >= valuesEarly {
		v.samples = append(v.samples, sample{now, counts})
	}
	// The last one that is old enough, and nothing before it.
	at := -1
	for i, s := range v.samples {
		if now.Sub(s.at) >= valuesOver-valuesEarly {
			at = i
		}
	}
	var before *sample
	if at >= 0 {
		v.samples = slices.Delete(v.samples, 0, at)
		if x := v.samples[0]; now.Sub(x.at) <= valuesOver+valuesLate {
			before = &x
		}
	}
	v.mu.Unlock()

	for _, t := range set.Document().Trunks {
		tenant, _ := set.TenantsOf(t.Name, "", "")
		if !v.allowed(tenant) {
			continue
		}
		c := counts[t.Name]
		x := zabbix.Trunk{Name: t.Name, Tenant: tenant, InProgress: c.InProgress}
		if before != nil {
			b := before.trunks[t.Name]
			x.Attempts = new(int64(c.Attempts - b.Attempts))
			share := func(part, of uint64) *float64 {
				if of == 0 {
					return nil
				}
				return new(100 * float64(part) / float64(of))
			}
			ended := c.Ended - b.Ended
			x.ASR, x.NER, x.OneWay = share(c.Answered-b.Answered, ended), share(c.Effective-b.Effective, ended), share(c.OneWay-b.OneWay, c.MediaKnown-b.MediaKnown)
		}
		trunks = append(trunks, x)
	}
	for _, n := range rt.Nodes.List() {
		tenant, _ := set.TenantsOf("", "", n.ID)
		if n.Revoked != nil || !v.allowed(tenant) {
			continue
		}
		x := zabbix.Node{Name: n.ID, State: string(n.Connection)}
		if !n.LastDataAt.IsZero() {
			x.Silent = new(max(now.Sub(n.LastDataAt), 0))
		}
		list = append(list, x)
	}
	return trunks, list
}
