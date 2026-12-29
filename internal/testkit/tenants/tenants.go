// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package tenants gives a collector the calls of two customers. Every text of
// the second one has a mark, so that a test sees it wherever it leaks.
package tenants

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// The marks of customer B: in every name and text of it, and in the addresses
// that only its own calls have.
const (
	Mark        = "zqb"
	MarkAddress = "203.0.113."
)

// Names of both.
const (
	TenantA, TenantB = "customer-a", "customer-" + Mark
	TrunkA, TrunkB   = "carrier-a", "carrier-" + Mark
	NodeA, NodeB     = "node-a", "node-" + Mark
)

// Rule is that of the finding that every call has.
const Rule = "sip.retransmissions"

// Side is what one customer has, or both.
type Side struct {
	Stored, Live string // UUIDs of calls
	Transaction  string // UUID of a request outside calls; empty for the shared ones
	Saved, Job   string // shared search and deep search of somebody who sees all of it
}

// Data is what Fill made.
type Data struct {
	Root         string // secret of a token without limits
	A, B, Shared Side
	SuppressionB string // ID
	rig          *webrig.Rig
	n            int
}

// Define makes both tenants. Trunk B has two networks: from the second one
// come and go the calls that both customers share.
func Define(t testing.TB, r *webrig.Rig) {
	t.Helper()
	now := r.Definitions.Current().Document()
	d := now.Clone()
	d.Trunks = []definitions.Trunk{
		{Name: TrunkA, Label: "Carrier A", Matches: []definitions.Match{{Network: "192.0.2.0/24"}}},
		{Name: TrunkB, Label: "Carrier " + strings.ToUpper(Mark), Matches: []definitions.Match{{Network: "203.0.113.0/24"}, {Network: "198.51.100.0/24"}}},
	}
	d.Tenants = []definitions.Tenant{
		{Name: TenantA, Label: "Customer A", Trunks: []string{TrunkA}, Nodes: []string{NodeA}},
		{Name: TenantB, Label: "Customer " + strings.ToUpper(Mark), Trunks: []string{TrunkB}, Nodes: []string{NodeB}},
	}
	off := false
	d.Overrides = []definitions.Override{
		{Scope: definitions.Scope{Trunk: TrunkB}, Rules: map[string]definitions.RuleChange{definitions.Rules[0].ID: {Enabled: &off}}},
		{Scope: definitions.Scope{Node: NodeB}, Rules: map[string]definitions.RuleChange{definitions.Rules[1].ID: {Enabled: &off}}},
	}
	if _, err := r.Definitions.Change(now.Version, "root", d, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

// Fill defines the tenants and gives each one a stored call, one in progress,
// a request outside calls, a shared search and a deep search; and calls that
// go from A to B.
func Fill(t testing.TB, r *webrig.Rig) *Data {
	t.Helper()
	Define(t, r)
	d := &Data{rig: r}
	_, d.Root = r.Token("root", nil)
	// Three legs of one whole call: who sees two of them must not notice the
	// third one.
	a, b, both := d.Call("a"), d.Call("b"), d.Call("shared")
	var sent struct{ Accepted int }
	d.Ask(t, http.MethodPost, "correlation/pairs", map[string]any{"pairs": []map[string]string{{"a": a.CallID, "b": both.CallID}, {"a": a.CallID, "b": b.CallID}}}, &sent)
	if sent.Accepted != 2 {
		t.Fatal("the pairs were not accepted")
	}
	d.A.Stored, d.B.Stored, d.Shared.Stored = d.end(a), d.end(b), d.end(both)
	// Only the requests outside calls of HEP sources are stored.
	for _, m := range []webrig.Message{options("a", NodeA, webrig.Alice, "192.0.2.11:5060", r.Clock.Now()), options(Mark, NodeB, MarkAddress+"10:5060", MarkAddress+"11:5060", r.Clock.Now())} {
		back := m
		back.Src, back.Dst, back.First = m.Dst, m.Src, "SIP/2.0 200 OK"
		r.Play(m, back)
	}

	d.B.Saved = d.created(t, "saved-searches", map[string]any{"name": "Of " + Mark, "query": "trunk:" + TrunkB, "last": "1h", "shared": true})
	d.B.Job = d.created(t, "deep-searches", map[string]any{"text": Mark, "last": "1h"})
	d.SuppressionB = d.created(t, "suppressions", map[string]any{"rule": definitions.Rules[2].ID, "trunk": TrunkB, "until": r.Clock.Now().Add(24 * time.Hour), "reason": Mark})

	var list struct {
		Calls []struct {
			CallUUID string `json:"call_uuid"`
		}
	}
	r.Until("the calls to be stored", func() bool {
		r.Clock.Forward(2 * time.Second)
		d.Ask(t, http.MethodGet, "calls?last=1h", nil, &list)
		return len(list.Calls) == 3
	})
	r.Until("the requests outside calls", func() bool {
		r.Clock.Forward(5 * time.Second)
		var x struct {
			Transactions []struct {
				UUID string `json:"transaction_uuid"`
				Node string
			}
		}
		d.Ask(t, http.MethodGet, "transactions?last=1h", nil, &x)
		for _, one := range x.Transactions {
			if one.Node == NodeB {
				d.B.Transaction = one.UUID
			} else {
				d.A.Transaction = one.UUID
			}
		}
		return d.A.Transaction != "" && d.B.Transaction != ""
	})
	d.A.Live, d.B.Live, d.Shared.Live = d.Call("a").UUID, d.Call("b").UUID, d.Call("shared").UUID
	return d
}

func options(name, node, src, dst string, at time.Time) webrig.Message {
	return webrig.Message{
		Node: node, HEP: true, At: at, Src: src, Dst: dst, First: "OPTIONS sip:" + name + "@example.com SIP/2.0", CallID: "outside-" + name + "@example.com", CSeq: "1 OPTIONS",
		From: "<sip:" + name + "@example.com>;tag=a", To: "<sip:" + name + "@example.com>",
	}
}

// Playing is a call in progress.
type Playing struct {
	UUID, CallID string
	next         func(first, cseq string, back bool) webrig.Message
}

// Message is another message of the call.
func (p Playing) Message(first, cseq string) webrig.Message { return p.next(first, cseq, false) }

// Call begins a call of a customer, "a" or "b", or a "shared" one, and
// answers it.
func (d *Data) Call(whose string, more ...string) Playing {
	r := d.rig
	d.n++
	node, src, dst, name := NodeA, webrig.Alice, "192.0.2.20:5060", "a"
	switch whose {
	case "b":
		node, src, dst, name = NodeB, MarkAddress+"10:5060", MarkAddress+"20:5060", Mark
	case "shared":
		node, dst, name = "node-shared", webrig.Bob, "both"
	}
	id := fmt.Sprintf("%s-%d@example.com", name, d.n)
	more = append(more, "User-Agent: "+name+"-phone", "X-Everybody: here "+name, "Contact: <sip:"+name+"@example.com>")
	next := func(first, cseq string, back bool) webrig.Message {
		m := webrig.Message{Node: node, At: r.Clock.Now(), Src: src, Dst: dst, First: first, CallID: id, CSeq: cseq, From: "<sip:" + name + "1@example.com>;tag=a", To: "<sip:" + name + "2@example.com>;tag=b", More: more}
		if back {
			m.Src, m.Dst = dst, src
		}
		return m
	}
	first := next("INVITE sip:"+name+"2@example.com SIP/2.0", "1 INVITE", false)
	first.To = strings.TrimSuffix(first.To, ";tag=b")
	r.Play(first)
	p := Playing{UUID: r.Live(id, 1), CallID: id, next: next}
	for range 8 { // each call has the finding of its retransmissions
		r.Clock.Forward(500 * time.Millisecond)
		again := first
		again.At = r.Clock.Now()
		r.Play(again)
	}
	r.Play(next("SIP/2.0 200 OK", "1 INVITE", true), next("ACK sip:"+name+"2@example.com SIP/2.0", "1 ACK", false))
	a, b := strings.Replace(src, ":5060", ":4000", 1), strings.Replace(dst, ":5060", ":4000", 1)
	r.PlayMedia(webrig.Media{Node: node, CallID: id, Src: a, Dst: b, At: r.Clock.Now(), For: 20 * time.Second, SSRC: uint32(2 * d.n), Packets: 900, CNAME: name})
	return p
}

func (d *Data) end(p Playing) string {
	d.rig.Clock.Forward(20 * time.Second)
	d.rig.Play(p.next("BYE sip:x@example.com SIP/2.0", "2 BYE", false), p.next("SIP/2.0 200 OK", "2 BYE", true))
	return p.UUID
}

// Ask asks the API as somebody without limits.
func (d *Data) Ask(t testing.TB, method, path string, body, answer any) {
	t.Helper()
	var b []byte
	if body != nil {
		var err error
		if b, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), method, d.rig.URL+"/api/v1/"+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+d.Root)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	text, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode >= 300 {
		t.Fatalf("%s %s: %d %s %v", method, path, res.StatusCode, text, err)
	}
	if err := json.Unmarshal(text, answer); err != nil {
		t.Fatal(err)
	}
}

func (d *Data) created(t testing.TB, what string, body any) string {
	t.Helper()
	var x struct{ ID string }
	d.Ask(t, http.MethodPost, what, body, &x)
	return x.ID
}

// Limits are those of the people of customer A.
var Limits = access.Limits{Tenants: []string{TenantA}}
