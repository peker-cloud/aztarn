// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 006/FR-008, 006/FR-009, 006/FR-010, 006/FR-034, 006/FR-037, 006/FR-042
func TestDefinitions(t *testing.T) {
	r := newRig(t)
	a := &auditDouble{}
	r.rebuild(func(o *Options) { o.Admin = admin.New(admin.Deps{Audit: a, Clock: r.clk, Log: r.s.o.Log}) })
	who := func(name string, p ...access.Permission) {
		r.who[name] = &access.Identity{Kind: access.KindToken, ID: name, Name: "person", Permissions: p, Scope: access.Everything()}
	}
	who("rules", access.ViewCalls, access.ManageRules)
	who("settings", access.ManageSettings)
	r.who["node"] = &access.Identity{Kind: access.KindToken, ID: "node", Permissions: access.Permissions, Scope: limitedTo(t, "edge-a")}

	put := func(token, version, body string) asked {
		x := asked{method: http.MethodPut, path: "/definitions", token: token, body: body}
		if version != "" {
			x.header = map[string]string{"If-Match": version}
		}
		return x
	}

	// The defaults, with the origin of each value.
	in := answer[Rules](r, asked{path: "/rules", token: "node"})
	if in.Profile != "conservative" || in.Version != 0 || len(in.Rules) != 13 || in.Assistance.Default != "findings" || !in.Assistance.Suggestions {
		t.Fatalf("%+v", in)
	}
	loss := in.Rules[slices.IndexFunc(in.Rules, func(x Rule) bool { return x.ID == "media.loss" })]
	if p := loss.Parameters[0]; loss.Name != "Packet loss" || loss.Severity != "info" || p.Name != "max_loss_pct" || p.Value != 3.0 || *p.Unit != "%" || p.Origin.Kind != "default" || loss.Parameters[1].Value != "either" {
		t.Errorf("%+v", loss)
	}
	if m := in.Metrics[0]; m.Metric != "ner" || *m.Warning != 90 || !m.Under || m.WarningOrigin.Kind != "default" || in.Metrics[1].Warning != nil {
		t.Errorf("%+v", in.Metrics[:2])
	}
	w := r.do(asked{path: "/definitions", token: "rules"})
	if w.Code != 200 || w.Header().Get("ETag") != `"0"` || w.Body.String() != "{\"format\":1,\"version\":0}\n" {
		t.Errorf("%d %q %s", w.Code, w.Header().Get("ETag"), w.Body)
	}

	// Refused changes, which leave no record.
	const change = `{"format":1,"rules":{"media.loss":{"severity":"warning","parameters":{"max_loss_pct":2}}},"overrides":[{"scope":{"node":"edge-b"},"rules":{"media.loss":{"enabled":false}}},{"scope":{"node":"edge-a"},"rules":{"media.loss":{"severity":"critical"}}}]}`
	r.failed(r.do(put("rules", "", change)), http.StatusPreconditionRequired, errcode.APIRequestInvalid)
	r.failed(r.do(put("rules", "0", change)), http.StatusBadRequest, errcode.APIRequestInvalid)
	r.failed(r.do(put("rules", `"3"`, change)), http.StatusPreconditionFailed, errcode.DefinitionsChanged)
	bad := r.failed(r.do(put("rules", `"0"`, `{"format":1,"profile":"gone","rules":{"media.loss":{"severity":"high","parameters":{"max_loss_pct":900}}}}`)), http.StatusBadRequest, errcode.DefinitionsInvalid)
	var paths []string
	for _, v := range bad.Values {
		if v.Message == "" {
			t.Errorf("%s has no message", v.Path)
		}
		paths = append(paths, v.Path)
	}
	if !slices.Equal(paths, []string{"profile", "rules.media.loss.severity", "rules.media.loss.parameters.max_loss_pct"}) {
		t.Errorf("every error: %+v", bad.Values)
	}
	r.failed(r.do(put("rules", `"0"`, `{"format":1,"more":1}`)), http.StatusBadRequest, errcode.DefinitionsInvalid)
	r.failed(r.do(put("rules", `"0"`, strings.Repeat(" ", 2*definitions.MaxBytes+1))), http.StatusRequestEntityTooLarge, errcode.APIRequestInvalid)
	r.failed(r.do(put("node", `"0"`, change)), http.StatusForbidden, errcode.APINotForNodeTokens)
	r.failed(r.do(asked{path: "/definitions", token: "node"}), http.StatusForbidden, errcode.APINotForNodeTokens)
	// Each permission changes its sections.
	const trunk = `{"format":1,"trunks":[{"name":"carrier-a","matches":[{"network":"192.0.2.0/28"}]}]}`
	r.failed(r.do(put("settings", `"0"`, change)), http.StatusForbidden, errcode.APIPermissionMissing)
	r.failed(r.do(put("rules", `"0"`, trunk)), http.StatusForbidden, errcode.APIPermissionMissing)
	dry := put("rules", `"0"`, change)
	dry.path += "?dry_run=true"
	if d := answer[Definitions](r, dry); d.Version != 0 || d.Rules["media.loss"].Severity != "warning" {
		t.Errorf("%+v", d)
	}
	a.fail = errcode.New(errcode.CollectorAuditUnwritable, "x")
	r.failed(r.do(put("rules", `"0"`, change)), http.StatusServiceUnavailable, errcode.CollectorAuditUnwritable)
	a.fail = nil
	if n := len(a.records); n != 0 || r.defs.Current().Document().Version != 0 {
		t.Fatalf("%d records, version %d", n, r.defs.Current().Document().Version)
	}

	w = r.do(put("rules", `"0"`, change))
	if w.Code != 200 || w.Header().Get("ETag") != `"1"` {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if x := a.records[0]; len(a.records) != 1 || x.Action != "definitions.change" || x.Target != "version 1" || x.Actor != (state.Actor{Kind: state.ActorToken, ID: "rules", User: "person", From: "192.0.2.1"}) || !slices.Contains(x.Changes, "rules.media.loss.parameters.max_loss_pct: unset -> 2") {
		t.Errorf("%+v", a.records)
	}
	r.failed(r.do(put("rules", `"0"`, change)), http.StatusPreconditionFailed, errcode.DefinitionsChanged)
	// The settings keep what the rules have: only their section changes.
	both := strings.TrimSuffix(trunk, "}") + strings.TrimPrefix(change, `{"format":1`)
	if d := answer[Definitions](r, put("settings", `"1"`, both)); d.Version != 2 || len(d.Trunks) != 1 {
		t.Errorf("%+v", d)
	}
	rule := func(token string) Rule {
		list := answer[Rules](r, asked{path: "/rules", token: token}).Rules
		return list[slices.IndexFunc(list, func(x Rule) bool { return x.ID == "media.loss" })]
	}
	if x := rule("rules"); x.Severity != "warning" || x.SeverityOrigin.Kind != "installation" || x.Parameters[0].Value != 2.0 || x.EnabledOrigin.Kind != "default" || len(x.Overrides) != 2 || *x.Overrides[0].Node != "edge-b" || *x.Overrides[0].Enabled {
		t.Errorf("%+v", x)
	}
	// The names of other nodes are not for a token limited to some.
	if x := rule("node"); len(x.Overrides) != 1 || *x.Overrides[0].Node != "edge-a" || *x.Overrides[0].Severity != "critical" {
		t.Errorf("%+v", x.Overrides)
	}
	if d := answer[Definitions](r, asked{path: "/definitions?effective=true", token: "settings"}); len(d.Effective) != 15 || d.Effective[2].Severity.Value != "warning" || d.Effective[13].Scope.Node != "edge-b" || d.Effective[13].Enabled.Value != false {
		t.Errorf("%+v", d.Effective)
	}

	// Confirming writes the values in use, once.
	confirm := func(token, body string) asked {
		return asked{method: http.MethodPost, path: "/definitions/confirm", token: token, body: body}
	}
	r.failed(r.do(confirm("settings", `{"version":2,"all":true}`)), http.StatusForbidden, errcode.APIPermissionMissing)
	r.failed(r.do(confirm("rules", `{"version":2}`)), http.StatusBadRequest, errcode.APIRequestInvalid)
	r.failed(r.do(confirm("rules", `{"version":2,"all":true,"rule":"media.loss"}`)), http.StatusBadRequest, errcode.APIRequestInvalid)
	r.failed(r.do(confirm("rules", `{"version":1,"all":true}`)), http.StatusPreconditionFailed, errcode.DefinitionsChanged)
	r.failed(r.do(confirm("rules", `{"version":2,"rule":"media.gone"}`)), http.StatusNotFound, errcode.DefinitionNotFound)
	r.failed(r.do(confirm("rules", `{"version":2,"metric":"gone"}`)), http.StatusNotFound, errcode.DefinitionNotFound)
	if d := answer[Definitions](r, confirm("rules", `{"version":2,"rule":"session.srd"}`)); d.Version != 3 || len(d.Rules) != 2 {
		t.Errorf("%+v", d)
	}
	if d := answer[Definitions](r, confirm("rules", `{"version":3,"metric":"ner"}`)); d.Version != 4 || *d.Metrics.All["ner"].Warning != 90 {
		t.Errorf("%+v", d)
	}
	if d := answer[Definitions](r, confirm("rules", `{"version":4,"all":true}`)); d.Version != 5 || len(d.Rules) != 13 {
		t.Errorf("%+v", d)
	}
	if d := answer[Definitions](r, confirm("rules", `{"version":5,"all":true}`)); d.Version != 5 {
		t.Errorf("confirmed twice: version %d", d.Version)
	}
	if len(a.records) != 5 || a.records[4].Action != "definitions.confirm" {
		t.Errorf("%d records", len(a.records))
	}
}
