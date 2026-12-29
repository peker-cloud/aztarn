// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Filter chooses alerts: any of the names of each list, and all when it is
// empty.
type Filter struct {
	Severities, Rules, Trunks, Nodes, Tenants []string
	Reasons                                   []string // of those that ended
}

// Match tells whether an alert is one of them. A rule goes by its ID or its
// name.
func (f *Filter) Match(a *Alert) bool {
	trunk, node, tenant := a.Object.places()
	in := func(list []string, names ...string) bool {
		return len(list) == 0 || slices.ContainsFunc(names, func(n string) bool { return n != "" && slices.Contains(list, n) })
	}
	severity := a.HighestSeverity
	if !a.Ended() || severity == "" {
		severity = a.Severity
	}
	return in(f.Severities, severity) && in(f.Rules, a.Rule, a.RuleName) && in(f.Trunks, trunk) && in(f.Nodes, node) && in(f.Tenants, tenant) && in(f.Reasons, a.EndReason)
}

// places are the trunk, node and tenant that an object is or has.
func (o *Object) places() (trunk, node, tenant string) {
	tenant = o.Tenant
	switch o.Kind {
	case definitions.ByTrunk:
		trunk = o.Name
	case definitions.ByNode:
		node = o.Name
	case definitions.ByTenant:
		tenant = o.Name
	}
	return trunk, node, tenant
}
