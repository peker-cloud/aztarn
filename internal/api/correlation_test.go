// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 007/FR-010, 007/FR-014, 007/FR-027
func TestCorrelationStatus(t *testing.T) {
	r := newRig(t)
	r.rebuild(func(o *Options) { o.Collector = &collectorDouble{} })
	r.who["correlation"] = &access.Identity{Kind: access.KindToken, ID: "correlation", Permissions: []access.Permission{access.ViewCalls, access.ManageCorrelation}, Scope: access.Everything()}
	r.who["send"] = &access.Identity{Kind: access.KindToken, ID: "send", Permissions: []access.Permission{access.ViewCalls, access.SendPairs}, Scope: access.Everything()}
	s := answer[CorrelationState](r, asked{path: "/correlation/status", token: "correlation"})
	if !s.Enabled || s.Legs != 3 || s.Links["header"] != 2 || s.Pending != nil || s.SetAside != 1 || len(s.ValuesSetAside) != 1 {
		t.Fatalf("%+v", s)
	}
	if v := s.ValuesSetAside[0]; v.Header != "X-CID" || v.Value != "constant" || *v.Trunk != "carrier-a" || v.Reason != "returned" || !v.At.Equal(t0) {
		t.Errorf("%+v", v)
	}
	r.failed(r.do(asked{path: "/correlation/status", token: "send"}), 403, errcode.APIPermissionMissing)
}

// The section of the definitions has its own permission, which changes
// nothing else.
//
// Requirements: 007/FR-023, 007/FR-027
func TestCorrelationDefinitions(t *testing.T) {
	r := newRig(t)
	a := &auditDouble{}
	r.rebuild(func(o *Options) { o.Admin = admin.New(admin.Deps{Audit: a, Clock: r.clk, Log: r.s.o.Log}) })
	for name, p := range map[string]access.Permission{"rules": access.ManageRules, "settings": access.ManageSettings, "correlation": access.ManageCorrelation, "send": access.SendPairs} {
		r.who[name] = &access.Identity{Kind: access.KindToken, ID: name, Name: "person", Permissions: []access.Permission{access.ViewCalls, p}, Scope: access.Everything()}
	}
	put := func(token, version, body string) asked {
		return asked{method: http.MethodPut, path: "/definitions", token: token, body: body, header: map[string]string{"If-Match": version}}
	}
	const change = `{"format":1,"correlation":{"methods":{"similarity":true},"headers":[{"name":"X-CID"}],"fingerprint":{"threshold":70}}}`
	for _, token := range []string{"rules", "settings", "send"} {
		r.failed(r.do(put(token, `"0"`, change)), http.StatusForbidden, errcode.APIPermissionMissing)
	}
	d := answer[Definitions](r, put("correlation", `"0"`, change))
	if d.Version != 1 || !d.Correlation.Methods["similarity"] || *d.Correlation.Fingerprint.Threshold != 70 {
		t.Fatalf("%+v", d.Correlation)
	}
	if len(a.records) != 1 || !slices.Contains(a.records[0].Changes, "correlation.fingerprint.threshold: unset -> 70") {
		t.Errorf("%+v", a.records)
	}
	if d := answer[Definitions](r, asked{path: "/definitions", token: "correlation"}); d.Version != 1 {
		t.Error("whoever changes the section cannot read it")
	}
	r.failed(r.do(put("correlation", `"1"`, `{"format":1,"rules":{"media.loss":{"severity":"warning"}}}`)), http.StatusForbidden, errcode.APIPermissionMissing)
	// The rules keep the section of others.
	if d := answer[Definitions](r, put("rules", `"1"`, `{"format":1,"rules":{"media.loss":{"severity":"warning"}},`+change[len(`{"format":1,`):])); d.Version != 2 {
		t.Errorf("version %d", d.Version)
	}
}
