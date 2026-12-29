// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// found stores n calls with findings, the newest last: with loss, every third
// one suppressed, and every second one also slow, seen by edge-a and edge-b in
// turns.
func found(t *testing.T, open opener, n int) (*rig, backend) {
	t.Helper()
	r, db := newEndpoints(t, open)
	var batch []writeq.Record
	for i := range n {
		at := t0.Add(-time.Duration(n-i) * time.Minute)
		c := &writeq.CallRecord{
			UUID: uid(byte(100 + i)), Day: storage.DateOf(at), CallID: "f", FirstAt: at, LastAt: at.Add(time.Second), Nodes: []string{[]string{"edge-a", "edge-b"}[i%2]}, CloseReason: "bye",
			AnalysisRef: new("conservative@1"), FindingRules: []string{"media.loss"}, FindingSeverity: new(writeq.SeverityWarning),
			Findings: []writeq.Finding{{Rule: "media.loss", Version: 1, Severity: writeq.SeverityWarning, Measured: &writeq.Quantity{Value: 3, Unit: "percent"}, Evidence: []string{"message:1"}}},
		}
		if i%3 == 0 {
			c.Findings[0].SuppressedBy, c.FindingSeverity = "s1", nil
		}
		if i%2 == 0 {
			c.Findings = append(c.Findings, writeq.Finding{Rule: "session.srd", Version: 1, Severity: writeq.SeverityInfo})
			c.FindingRules = append(c.FindingRules, "session.srd")
			if c.FindingSeverity == nil {
				c.FindingSeverity = new(writeq.SeverityInfo)
			}
		}
		batch = append(batch, c)
	}
	if err := db.Write(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	r.recorded()
	return r, db
}

func (r *rig) listed(token, params string) (out []byte) {
	r.t.Helper()
	path := "/findings?last=2h&limit=2" + params
	for cursor := ""; ; {
		p := answer[Findings](r, asked{path: path + cursor, token: token})
		for _, c := range p.Calls {
			id, err := writeq.ParseUUID(c.CallUUID)
			if err != nil {
				r.t.Fatal(err)
			}
			out = append(out, id[0]-100)
		}
		if p.Next == nil {
			return out
		}
		cursor = "&cursor=" + *p.Next
	}
}

func testFindings(t *testing.T, open opener) {
	r, db := found(t, open, 6)
	path := func(n byte, rule string) string {
		return "/calls/" + uid(100+n).String() + "/findings/" + rule + "/acknowledgement"
	}
	put := func(token string, n byte, rule, note string) Acknowledged {
		t.Helper()
		return answer[Acknowledged](r, asked{method: http.MethodPut, path: path(n, rule), token: token, body: `{"note":` + quoted(note) + `}`})
	}
	want := func(name, token, params string, calls ...byte) {
		t.Helper()
		if got := r.listed(token, params); !slices.Equal(got, calls) {
			t.Errorf("%s: %v, want %v", name, got, calls)
		}
	}
	// Those that are suppressed: 0 and 3. Slow ones: 0, 2 and 4.
	want("pending by default", "all", "", 5, 4, 2, 1, 0)
	want("of a rule", "all", "&rule=media.loss", 5, 4, 2, 1)
	want("of a severity", "all", "&severity=notice", 5, 4, 2, 1)
	want("suppressed", "all", "&state=suppressed", 3, 0)
	want("all", "all", "&state=all", 5, 4, 3, 2, 1, 0)
	want("with a query", "all", "&state=all&q=node:edge-b", 5, 3, 1)
	want("limited to edge-a", "calls", "&state=all", 4, 2, 0)
	want("nothing acknowledged", "all", "&state=acknowledged")
	all := answer[Calls](r, asked{path: "/calls?q=-finding:none&last=2h", token: "all"})
	if len(all.Calls) != 6 {
		t.Errorf("the search has %d calls", len(all.Calls))
	}
	before := answer[Calls](r, asked{path: "/calls?q=finding:media.loss&last=2h", token: "all"})
	r.recorded()

	// Somebody acknowledges one, and everybody sees it.
	r.who["view"].Name = "luis"
	a := put("all", 5, "media.loss", "  the link of the office ")
	if a.Rule != "media.loss" || a.Acknowledgement.By != "everything" || *a.Acknowledgement.Note != "the link of the office" {
		t.Errorf("%+v", a)
	}
	rec := r.recorded()
	if len(rec) != 1 || rec[0].Action != accesslog.FindingAcknowledge || rec[0].Object.Call != uid(105).String() || rec[0].Object.Rule != "media.loss" || strings.Contains(jsonOf(t, rec[0]), "office") {
		t.Errorf("%+v", rec)
	}
	want("still pending", "all", "", 4, 2, 1, 0)
	want("acknowledged", "view", "&state=acknowledged", 5)
	an := answer[Analysis](r, asked{path: "/calls/" + uid(105).String() + "/analysis", token: "view"})
	if x := an.Findings[0].Acknowledgement; x == nil || x.By != "everything" || !x.At.Equal(a.Acknowledgement.At) {
		t.Errorf("%+v", an.Findings)
	}
	p := answer[Findings](r, asked{path: "/findings?last=2h&state=acknowledged", token: "view"})
	if f := p.Calls[0].Findings; len(f) != 1 || f[0].Acknowledgement == nil || *f[0].Acknowledgement.Note != "the link of the office" || *f[0].Measured != (Quantity{Value: 3, Unit: "percent"}) || p.Calls[0].Detail != "stored" {
		t.Errorf("%+v", p.Calls)
	}
	// One of its two findings is still pending.
	put("all", 4, "media.loss", "")
	want("the other finding", "all", "", 4, 2, 1, 0)
	want("the other finding, of its rule", "all", "&rule=media.loss", 2, 1)
	put("all", 4, "session.srd", "")
	want("both", "all", "", 2, 1, 0)
	// The last of two people counts, and the longest note.
	long := strings.Repeat("ñ", storage.MaxNote)
	if a = put("other", 5, "media.loss", long); *a.Acknowledgement.Note != long {
		t.Error("the note is not whole")
	}
	r.recorded()
	if !reflect.DeepEqual(answer[Calls](r, asked{path: "/calls?q=finding:media.loss&last=2h", token: "all"}).Calls, before.Calls) {
		t.Error("the search is not the same")
	}
	r.recorded()

	// Taken back, once.
	undo := asked{method: http.MethodDelete, path: path(5, "media.loss"), token: "all"}
	for range 2 {
		if u := answer[Acknowledged](r, undo); u.Acknowledgement != nil {
			t.Errorf("%+v", u)
		}
	}
	if rec = r.recorded(); len(rec) != 1 || rec[0].Action != accesslog.FindingUndo {
		t.Errorf("%+v", rec)
	}
	want("pending again", "all", "", 5, 2, 1, 0)

	r.recorded()
	list := asked{path: "/findings?last=2h&state=all&rule=media.loss&severity=info&q=node:edge-a", token: "all"}
	answer[Findings](r, list)
	if o := r.recorded()[0].Object; o.State != "all" || o.Rule != "media.loss" || o.Severity != "info" || *o.Query != "node:edge-a" {
		t.Errorf("%+v", o)
	}

	// What is not accepted.
	refused := func(name string, a asked, status int, code errcode.Code) {
		t.Helper()
		if name != "" {
			t.Log(name)
		}
		r.s.perIdentity, r.s.perAddress = unlimited(), unlimited()
		r.failed(r.do(a), status, code)
	}
	with := func(token string, n byte, rule, body string) asked {
		return asked{method: http.MethodPut, path: path(n, rule), token: token, body: body}
	}
	refused("a longer note", with("all", 5, "media.loss", `{"note":`+quoted(long+"ñ")+`}`), 400, errcode.APIRequestInvalid)
	refused("a note with a control character", with("all", 5, "media.loss", `{"note":"a\u0000"}`), 400, errcode.APIRequestInvalid)
	refused("without a finding of the rule", with("all", 5, "session.srd", `{}`), 409, errcode.NoSuchFinding)
	refused("an unknown rule", with("all", 5, "x", `{}`), 409, errcode.NoSuchFinding)
	refused("an unknown call", with("all", 99, "media.loss", `{}`), 404, errcode.APINotFound)
	refused("without the permission", with("calls", 4, "media.loss", `{}`), 403, errcode.APIPermissionMissing)
	r.who["reviewer"] = &access.Identity{Kind: access.KindToken, ID: "reviewer", Permissions: []access.Permission{access.ViewCalls, access.Acknowledge}, Scope: limitedTo(t, "edge-a")}
	refused("of another node", with("reviewer", 5, "media.loss", `{}`), 404, errcode.APINotFound)
	put("reviewer", 2, "media.loss", "")
	for _, bad := range []string{"state=x", "rule=x", "severity=bad", "limit=0", "saved=x"} {
		refused(bad, asked{path: "/findings?" + bad, token: "all"}, 400, errcode.APIRequestInvalid)
	}
	refused("a query", asked{path: "/findings?q=to:", token: "all"}, 400, errcode.QueryInvalid)
	r.recorded()
	r.unwriten = errcode.New(errcode.AccessLogUnwritable)
	refused("without its record", with("all", 5, "media.loss", `{}`), 503, errcode.AccessLogUnwritable)
	r.unwriten = nil
	want("nothing changed", "all", "&rule=media.loss", 5, 1)
	_ = db
}

func quoted(s string) string { b, _ := json.Marshal(s); return string(b) }

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Requirements: 006/FR-015, 006/FR-037
func TestFindingsEndpoints(t *testing.T) { testFindings(t, openSQLite) }

// Requirements: 006/FR-015, 006/FR-016, 006/FR-037
func TestSuppressionEndpoints(t *testing.T) {
	r, _ := newEndpoints(t, openSQLite)
	log := &auditDouble{}
	r.rebuild(func(o *Options) { o.Admin = admin.New(admin.Deps{Audit: log, Clock: r.clk, Log: o.Log}) })
	doc := &definitions.Document{Format: 1, Trunks: []definitions.Trunk{{Name: "carrier-a", Matches: []definitions.Match{{Network: "198.51.100.0/24"}}}}}
	if _, err := r.defs.Change(0, "root", doc, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	post := func(token, path, body string) asked {
		return asked{method: http.MethodPost, path: path, token: token, body: body}
	}
	until := r.clk.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	one := answer[Suppression](r, post("all", "/suppressions", `{"rule":"media.loss","node":"edge-b","until":"`+until+`","reason":"a new link"}`))
	if one.State != "active" || *one.Node != "edge-b" || one.Trunk != nil || one.By != "everything" || *one.Reason != "a new link" || one.EndedAt != nil {
		t.Errorf("%+v", one)
	}
	r.clk.Advance(time.Second) // the list has the newest first
	two := answer[Suppression](r, post("all", "/suppressions", `{"rule":"media.mos","trunk":"carrier-a","from":"`+until+`","until":"`+r.clk.Now().Add(48*time.Hour).UTC().Format(time.RFC3339)+`"}`))
	if two.State != "planned" || two.Reason != nil {
		t.Errorf("%+v", two)
	}
	if l := answer[Suppressions](r, asked{path: "/suppressions", token: "all"}); len(l.Suppressions) != 2 || l.Suppressions[0].ID != two.ID {
		t.Errorf("%+v", l)
	}
	if l := answer[Suppressions](r, asked{path: "/suppressions", token: "calls"}); len(l.Suppressions) != 1 || l.Suppressions[0].ID != two.ID {
		t.Errorf("limited to edge-a: %+v", l)
	}
	if x := answer[Suppression](r, asked{method: http.MethodPost, path: "/suppressions/" + two.ID + "/end", token: "all"}); x.State != "ended" || x.EndedAt == nil {
		t.Errorf("%+v", x)
	}
	if len(log.records) != 3 || log.records[0].Action != admin.ActionSuppressionCreate || log.records[0].Target != one.ID || log.records[2].Action != admin.ActionSuppressionEnd ||
		!slices.Contains(log.records[0].Changes, "node: edge-b") || !slices.Contains(log.records[0].Changes, "reason: a new link") {
		t.Errorf("%+v", log.records)
	}
	r.failed(r.do(asked{method: http.MethodPost, path: "/suppressions/" + two.ID + "/end", token: "all"}), 404, errcode.DefinitionNotFound)
	if e := r.failed(r.do(post("all", "/suppressions", `{"rule":"x","trunk":"carrier-b","until":"`+until+`"}`)), 400, errcode.DefinitionsInvalid); len(e.Values) != 2 || e.Values[0].Path != "rule" {
		t.Errorf("%+v", e)
	}
	r.failed(r.do(post("all", "/suppressions", `{"rule":"media.loss","until":"tomorrow"}`)), 400, errcode.APIRequestInvalid)
	r.failed(r.do(post("calls", "/suppressions", `{}`)), 403, errcode.APIPermissionMissing)
	r.who["part"] = &access.Identity{Kind: access.KindToken, ID: "part", Permissions: access.Permissions, Scope: limitedTo(t, "edge-a")}
	r.failed(r.do(post("part", "/suppressions", `{}`)), 403, errcode.APINotForNodeTokens)
	log.fail = errors.New("full")
	if w := r.do(post("all", "/suppressions", `{"rule":"media.loss","until":"`+until+`"}`)); w.Code/100 == 2 {
		t.Error("without its audit record")
	}
	if l := answer[Suppressions](r, asked{path: "/suppressions", token: "all"}); len(l.Suppressions) != 2 {
		t.Errorf("%+v", l)
	}
}
