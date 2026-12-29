// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly_test

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

func tenants(list ...definitions.Tenant) *definitions.Set {
	d := defined().Document().Clone()
	d.Tenants = list
	return definitions.Compile(d)
}

// whose are the tenants of the only call in progress, and then of the stored
// one, which have to be the same.
func (f *floor) whose(end bool) (tenant, out string) {
	f.t.Helper()
	rows, _ := f.index.Query(nil, access.Everything(), 10)
	if len(rows) != 1 {
		f.t.Fatalf("%d calls", len(rows))
	}
	if tenant, out = rows[0].Tenant, rows[0].TenantOut; !end {
		return tenant, out
	}
	f.sh.CloseAll("timeout", f.clk.Now())
	r := f.stored["trunks@example.com"]
	if r == nil {
		f.t.Fatal("not stored")
	}
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	if text(r.Tenant) != tenant || text(r.TenantOut) != out || r.Tenant != nil && *r.Tenant == "" || r.TenantOut != nil && *r.TenantOut == "" {
		f.t.Errorf("stored with %q and %q, and it was %q and %q", text(r.Tenant), text(r.TenantOut), tenant, out)
	}
	return tenant, out
}

const inviteLine = "INVITE sip:05550002@example.com SIP/2.0"

// Requirements: 008/FR-014, 008/FR-020
func TestTenantsOfAStoredCall(t *testing.T) {
	a := func(l ...string) definitions.Tenant { return definitions.Tenant{Name: "a", Trunks: l} }
	b := func(l ...string) definitions.Tenant { return definitions.Tenant{Name: "b", Trunks: l} }
	edge := definitions.Tenant{Name: "edge", Nodes: []string{"edge"}}
	for _, x := range []struct {
		name, tenant, out string
		set               *definitions.Set
	}{
		{"no tenants", "", "", tenants()},
		{"incoming", "a", "", tenants(a("customer"))},
		{"outgoing", "b", "", tenants(b("carrier-1"))},
		{"both", "a", "b", tenants(a("customer"), b("carrier-1"))},
		{"the same twice", "a", "", tenants(a("customer", "carrier-1"))},
		{"a trunk before the node", "a", "", tenants(a("customer"), edge)},
		{"the node when no trunk has one", "edge", "", tenants(a("carrier-2"), edge)},
		{"none of them", "", "", tenants(a("carrier-2"))},
	} {
		t.Run(x.name, func(t *testing.T) {
			f := newFloor(t, noon, "")
			f.set = x.set
			f.step(inviteLine, "INVITE", "1", caller, server)
			f.step(inviteLine, "INVITE", "2", server, first)
			f.step("SIP/2.0 200 OK", "INVITE", "2", first, server)
			if tenant, out := f.whose(true); tenant != x.tenant || out != x.out {
				t.Errorf("%q and %q, want %q and %q", tenant, out, x.tenant, x.out)
			}
		})
	}
}

// Requirements: 008/FR-009, 008/FR-014, 008/FR-020
func TestTenantsOfACallInProgress(t *testing.T) {
	f := newFloor(t, noon, "")
	f.set = tenants(definitions.Tenant{Name: "a", Trunks: []string{"customer"}}, definitions.Tenant{Name: "b", Trunks: []string{"carrier-1"}}, definitions.Tenant{Name: "c", Trunks: []string{"carrier-2"}})
	is := func(when, tenant, out string) {
		t.Helper()
		if x, y := f.whose(false); x != tenant || y != out {
			t.Errorf("%s: %q and %q, want %q and %q", when, x, y, tenant, out)
		}
		for _, name := range []string{"a", "b", "c"} {
			one, err := access.Limit([]string{name}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if rows, _ := f.index.Query(nil, one, 10); (len(rows) == 1) != (name == tenant || name == out) {
				t.Errorf("%s: whoever is limited to %s sees %d", when, name, len(rows))
			}
		}
	}
	f.step(inviteLine, "INVITE", "1", caller, server)
	is("at the start", "a", "")
	f.step(inviteLine, "INVITE", "2", server, first)
	is("to the first carrier", "a", "b")
	f.step("SIP/2.0 503 Service Unavailable", "INVITE", "2", first, server)
	f.step(inviteLine, "INVITE", "3", server, second)
	is("to the second one", "a", "c") // the one that it left cannot see it
	f.step("SIP/2.0 200 OK", "INVITE", "3", second, server)

	// Other definitions apply from the next change on.
	f.set = tenants(definitions.Tenant{Name: "a", Trunks: []string{"customer", "carrier-2"}})
	is("before a change", "a", "c")
	f.step("SIP/2.0 200 OK", "INVITE", "1", server, caller)
	is("defined again", "a", "")
	f.whose(true)
}
