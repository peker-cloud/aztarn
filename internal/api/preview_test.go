// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/binary"
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// withCalls stores calls from and to addresses, a second apart, the newest
// now. The messages say whose customer the odd ones are.
func withCalls(t *testing.T, n int) (*rig, backend) {
	t.Helper()
	r, db := newEndpoints(t, openSQLite)
	enc, err := calldetail.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	var batch []writeq.Record
	for i := range n {
		at := t0.Add(-time.Duration(i+1) * time.Second)
		var u writeq.UUID
		binary.BigEndian.PutUint32(u[:], uint32(0xff000000+i))
		raw := fmt.Sprintf("INVITE sip:05550002@example.com SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bKx\r\nFrom: <sip:5550001@example.com>;tag=a\r\nTo: <sip:05550002@example.com>\r\nCall-ID: %d@example.com\r\nCSeq: 1 INVITE\r\nX-Tenant: t%d\r\nContent-Length: 0\r\n\r\n", i, i%2)
		b, err := enc.Detail(&callv1.CallDetail{Schema: callv1.Schema_SCHEMA_V1, CallUuid: u[:], Hops: []*callv1.Hop{hop("edge-a", at, "INVITE", 0, raw)}})
		if err != nil {
			t.Fatal(err)
		}
		batch = append(batch, &writeq.CallRecord{
			UUID: u, Day: storage.DateOf(at), CallID: fmt.Sprintf("p%d@example.com", i), CloseReason: "bye", FirstAt: at, LastAt: at, Nodes: []string{"edge-a"}, Hops: 1,
			Caller: new("5550001"), CallerDigits: new("5550001"), CallerRev: new("1000555"), Callee: new("05550002"), CalleeDigits: new("05550002"), CalleeRev: new("20005550"),
			Src: new(netip.MustParseAddrPort("192.0.2.10:5060")), Dst: new(netip.MustParseAddrPort(fmt.Sprintf("198.51.100.%d:5060", 20+i%4))), Detail: b.Data, DetailDictID: b.DictID,
		})
	}
	if err := db.Write(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	r.who["admin"] = &access.Identity{Kind: access.KindToken, ID: "admin", Permissions: access.Permissions, Scope: access.Everything()}
	r.who["settings"] = &access.Identity{Kind: access.KindToken, ID: "settings", Permissions: []access.Permission{access.ManageSettings}, Scope: access.Everything()}
	r.who["node"] = &access.Identity{Kind: access.KindToken, ID: "node", Permissions: access.Permissions, Scope: limitedTo(t, "edge-a")}
	return r, db
}

func previewOf(token, last, definitions string) asked {
	return asked{method: http.MethodPost, path: "/definitions/preview", token: token, body: `{"last":"` + last + `","definitions":{"format":1,` + definitions + `}}`}
}

func (p *Preview) trunk(name string) PreviewTrunk {
	return p.Trunks[slices.IndexFunc(p.Trunks, func(x PreviewTrunk) bool { return x.Name == name })]
}

// Requirements: 006/FR-022, 006/FR-023, 006/FR-030, 006/FR-031, 006/FR-037
func TestPreviewOfDefinitions(t *testing.T) {
	r, db := withCalls(t, 8)
	hub := live.NewIndex(1)
	hub.Part(0).Put(&live.IndexRow{CallUUID: uid(50).String(), NodeIDs: []string{"edge-b"}, Src: netip.MustParseAddrPort("203.0.113.9:5060"), Dst: netip.MustParseAddrPort("198.51.100.21:5060"), Caller: "alice", Callee: "05550002", TrunkIn: "gone"})
	r.rebuild(func(o *Options) { o.Live = live.NewHub(4, 16, hub, r.reg, time.Now) })
	const trunks = `"trunks":[
		{"name":"customer","matches":[{"network":"192.0.2.0/24"}]},
		{"name":"carrier-1","matches":[{"network":"198.51.100.20"},{"network":"198.51.100.21"}],"numbers":[{"side":"callee","prefix":"0","remove":1,"add":"99"}]},
		{"name":"carrier-all","priority":50,"matches":[{"network":"198.51.100.0/24"}]},
		{"name":"off","enabled":false,"matches":[{"network":"192.0.2.0/24"}]}],
		"destinations":[{"name":"national","prefixes":["99"]},{"name":"other-place","prefixes":["1"]}]`
	before := answer[Calls](r, asked{path: "/calls?last=1m&limit=50", token: "admin"})
	r.recorded()

	p := answer[Preview](r, previewOf("admin", "1m", trunks))
	if p.Calls != 9 || p.Stored != 8 || p.Live != 1 || p.More || p.Withheld || p.Details != 0 || p.NotRead != 0 || p.Range.To.Sub(p.Range.From) != time.Minute || len(p.Trunks) != 3 {
		t.Fatalf("%+v", p)
	}
	if x := p.trunk("customer"); x.Calls != 8 || x.Share < 88 || x.Share > 89 || x.Before != 0 {
		t.Errorf("%+v", x)
	}
	if x := p.trunk("carrier-1"); x.Calls != 5 || x.Changed != 5 || !reflect.DeepEqual(x.Samples, []PreviewNumber{{"callee", "05550002", "05550002", "995550002"}}) {
		t.Errorf("%+v", x)
	}
	if x := p.trunk("carrier-all"); x.Calls != 4 || x.Changed != 0 || len(x.Samples) != 0 {
		t.Errorf("%+v", x)
	}
	if len(p.Overlaps) != 1 || !reflect.DeepEqual(p.Overlaps[0], PreviewOverlap{"out", []string{"carrier-1", "carrier-all"}, 5}) {
		t.Errorf("%+v", p.Overlaps)
	}
	if !reflect.DeepEqual(p.Destinations, []PreviewDestination{{"national", 5}, {"other-place", 0}}) || p.Without.Calls != 0 || p.Without.Before != 8 {
		t.Errorf("%+v %+v", p.Destinations, p.Without)
	}
	// Numbers of calls were read, and that leaves a record.
	if l := r.recorded(); len(l) != 1 || l[0].Action != accesslog.Search || *l[0].Calls != 8 || *l[0].Object.Query != "" || !l[0].Object.From.Equal(p.Range.From) {
		t.Errorf("%+v", l)
	}

	// Without the permission for calls, only counts.
	p = answer[Preview](r, previewOf("settings", "1m", trunks))
	if x := p.trunk("carrier-1"); !p.Withheld || x.Changed != 5 || len(x.Samples) != 0 || len(r.recorded()) != 0 {
		t.Errorf("%+v", p)
	}

	// A header is read from the messages.
	const tenant = `"trunks":[{"name":"tenant","matches":[{"network":"192.0.2.0/24","header":{"name":"X-Tenant","equals":"t1"}}]}]`
	p = answer[Preview](r, previewOf("admin", "1m", tenant))
	if x := p.trunk("tenant"); x.Calls != 4 || p.Without.Calls != 5 || p.Details != 8 || p.NotRead != 0 {
		t.Errorf("%+v", p)
	}

	// Nothing was written.
	if d := r.defs.Current().Document(); d.Version != 0 || len(d.Trunks) != 0 {
		t.Errorf("%+v", d)
	}
	after := answer[Calls](r, asked{path: "/calls?last=1m&limit=50", token: "admin"})
	if len(before.Calls) != 8 || !reflect.DeepEqual(before.Calls, after.Calls) {
		t.Error("the preview changed stored calls")
	}
	_ = db

	r.failed(r.do(previewOf("admin", "25h", trunks)), http.StatusBadRequest, errcode.APIRequestInvalid)
	r.failed(r.do(previewOf("admin", "1m", `"trunks":[{"name":"none","matches":[]}]`)), http.StatusBadRequest, errcode.DefinitionsInvalid)
	r.failed(r.do(previewOf("view", "1m", trunks)), http.StatusForbidden, errcode.APIPermissionMissing)
	r.failed(r.do(previewOf("node", "1m", trunks)), http.StatusForbidden, errcode.APINotForNodeTokens)
}

// Requirements: 006/FR-031
func TestPreviewLimits(t *testing.T) {
	r, _ := withCalls(t, 1100)
	const tenant = `"trunks":[{"name":"tenant","matches":[{"network":"192.0.2.0/24","header":{"name":"X-Tenant","prefix":"t1"}}]}]`
	p := answer[Preview](r, previewOf("admin", "24h", tenant))
	if p.Stored != 1000 || !p.More || p.Details != 200 || p.NotRead != 800 || p.trunk("tenant").Calls != 100 {
		t.Errorf("%+v", p)
	}
}

// Requirements: 006/FR-022, 006/FR-032, 006/FR-037
func TestTrunksAndCandidates(t *testing.T) {
	r, _ := withCalls(t, 40)
	hub := live.NewIndex(1)
	for i, x := range [][3]string{{"customer", "carrier", "edge-a"}, {"customer", "", "edge-b"}, {"carrier", "carrier", "edge-a"}, {"", "", "edge-a"}, {"gone", "", "edge-b"}} {
		hub.Part(0).Put(&live.IndexRow{CallUUID: uid(byte(60 + i)).String(), NodeIDs: []string{x[2]}, TrunkIn: x[0], TrunkOut: x[1]})
	}
	r.rebuild(func(o *Options) {
		o.Live = live.NewHub(4, 16, hub, r.reg, time.Now)
		o.Admin = admin.New(admin.Deps{Audit: &auditDouble{}, Clock: r.clk, Log: r.s.o.Log})
	})
	if x := answer[Trunks](r, asked{path: "/trunks", token: "view"}); len(x.Trunks) != 0 || x.Without != 1 {
		t.Errorf("%+v", x)
	}
	set := answer[TrunkCandidates](r, asked{path: "/trunks/candidates", token: "settings"}).Candidates
	want := []TrunkCandidate{{"198.51.100.20", 0, 10}, {"198.51.100.21", 0, 10}, {"198.51.100.22", 0, 10}, {"198.51.100.23", 0, 10}, {"192.0.2.10", 5, 0}}
	if !reflect.DeepEqual(set, want) {
		t.Errorf("%+v", set)
	}
	if n := len(r.recorded()); n != 0 {
		t.Errorf("%d records", n)
	}
	who := r.who["admin"]
	who.Name = "person"
	x := asked{method: http.MethodPut, path: "/definitions", token: "admin", header: map[string]string{"If-Match": `"0"`}, body: `{"format":1,"trunks":[
		{"name":"customer","label":"Customer A","priority":7,"matches":[{"network":"192.0.2.0/24","ports":["1-2"]}]},{"name":"carrier","enabled":false,"matches":[{"network":"198.51.100.20"}]}]}`}
	if w := r.do(x); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	all := answer[Trunks](r, asked{path: "/trunks", token: "view"})
	if !reflect.DeepEqual(all, Trunks{1, []TrunkInUse{{"customer", "Customer A", true, 7, 2, 0, 2}, {"carrier", "carrier", false, 100, 1, 2, 2}}, 1}) {
		t.Errorf("%+v", all)
	}
	// The calls of other nodes are not for a token limited to some.
	if x := answer[Trunks](r, asked{path: "/trunks", token: "node"}); x.Trunks[0].Calls != 1 || x.Trunks[1].Calls != 2 || x.Without != 1 {
		t.Errorf("%+v", x)
	}
	// What is in a trunk is not offered again, whatever its ports. One that
	// is off is.
	set = answer[TrunkCandidates](r, asked{path: "/trunks/candidates", token: "settings"}).Candidates
	if len(set) != 4 || slices.ContainsFunc(set, func(x TrunkCandidate) bool { return strings.HasPrefix(x.Address, "192.") }) {
		t.Errorf("%+v", set)
	}
}
