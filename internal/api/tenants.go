// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"net/http"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
)

// Tenants is the answer of GET /tenants.
type Tenants struct {
	Version int64         `json:"version"` // of the definitions
	Tenants []TenantInUse `json:"tenants"` // those that you can see, in the order of the definitions
	Without int           `json:"without"` // calls in progress that you can see and that are of no tenant
}

// TenantInUse is a customer whose calls are kept apart from those of the others.
type TenantInUse struct {
	Name   string     `json:"name"`
	Label  string     `json:"label"`  // the name when it has none
	Trunks []string   `json:"trunks"` // whose calls it has
	Nodes  []string   `json:"nodes"`  // that give it the calls without a trunk of any tenant, when they observed them first
	Since  *time.Time `json:"since"`  // when it got its first trunk or node; null while it has none. Calls that were stored before have no tenant
	Calls  int        `json:"calls"`  // in progress; a call of two tenants counts in both
}

// PreviewTenant is what a tenant would have.
type PreviewTenant struct {
	Name   string  `json:"name"` // empty for the calls without a tenant
	Calls  int     `json:"calls"`
	Share  float64 `json:"share"`  // percentage of the calls
	Before int     `json:"before"` // how many of the calls have it now
}

func tenantEndpoints() []endpoint {
	return []endpoint{{
		method: http.MethodGet, path: "/tenants", doc: "The tenants with their trunks, nodes and calls in progress. They are changed with the definitions.",
		rule: access.Rule{Permission: access.ViewCalls}, answer: Tenants{},
		serve: func(c *call) error { return c.answer(http.StatusOK, c.Tenants()) },
	}}
}

// Tenants returns the tenants whose names the caller may know, with the calls
// in progress that they may see.
func (c *Caller) Tenants() *Tenants {
	d := c.InUse().Document()
	out := &Tenants{Version: d.Version, Tenants: []TenantInUse{}}
	at := make(map[string]int, len(d.Tenants))
	seen := func(names []string, sees func(string) bool) []string {
		l := []string{}
		for _, n := range names {
			if sees(n) {
				l = append(l, n)
			}
		}
		return l
	}
	for i := range d.Tenants {
		if t := &d.Tenants[i]; c.scope.SeesTenant(t.Name) {
			at[t.Name] = len(out.Tenants)
			out.Tenants = append(out.Tenants, TenantInUse{Name: t.Name, Label: cmp.Or(t.Label, t.Name), Trunks: seen(t.Trunks, c.scope.SeesTrunk), Nodes: seen(t.Nodes, c.scope.SeesNode), Since: t.Since})
		}
	}
	for r := range c.s.o.Live.Rows(c.scope) {
		if r.Tenant == "" && c.scope.SeesAllNames() {
			out.Without++
		}
		for _, name := range []string{r.Tenant, r.TenantOut} {
			if i, ok := at[name]; ok {
				out.Tenants[i].Calls++
			}
		}
	}
	return out
}
