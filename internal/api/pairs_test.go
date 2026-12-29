// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

func sender(r *rig) *collectorDouble {
	c := &collectorDouble{room: correlation.MaxGiven}
	r.rebuild(func(o *Options) { o.Collector = c })
	r.who["send"] = &access.Identity{Kind: access.KindToken, ID: "send", Name: "contact-center", Permissions: []access.Permission{access.SendPairs}, Scope: access.Everything()}
	return c
}

func pairsOf(body string) asked {
	return asked{method: http.MethodPost, path: "/correlation/pairs", token: "send", body: body}
}

// Requirements: 007/FR-017, 007/FR-027
func TestPairs(t *testing.T) {
	r := newRig(t)
	c := sender(r)
	long := strings.Repeat("x", correlation.MaxCallID)
	got := answer[PairsAnswer](r, pairsOf(`{"pairs":[{"a":"one@example.com","b":"two@example.com"},{"a":"","b":"x"},{"a":"x"},{"a":"same","b":"same"},{"a":"`+long+`","b":"`+long+`y"},{"a":"`+long+`","b":"x"}]}`))
	want := PairsAnswer{Accepted: 2, Refused: []RefusedPair{{1, "empty"}, {2, "empty"}, {3, "equal"}, {4, "too_long"}}}
	if got.Accepted != want.Accepted || !slices.Equal(got.Refused, want.Refused) {
		t.Errorf("%+v, want %+v", got, want)
	}
	if !slices.Equal(c.pairs, []string{"contact-center: one@example.com two@example.com", "contact-center: " + long + " x"}) {
		t.Errorf("%q", c.pairs)
	}

	// Its record says how many, and nothing of the calls.
	last := r.records[len(r.records)-1]
	if last.Action != accesslog.CorrelationPairs || last.Object.Pairs != 6 || last.Result != accesslog.OK {
		t.Errorf("%+v", last)
	}
	if b, _ := json.Marshal(last); strings.Contains(string(b), "example.com") {
		t.Errorf("%s", b)
	}

	c.pairs = nil
	many := func(n int) string {
		return `{"pairs":[` + strings.TrimSuffix(strings.Repeat(`{"a":"1","b":"2"},`, n), ",") + `]}`
	}
	if got := answer[PairsAnswer](r, pairsOf(many(500))); got.Accepted != 500 {
		t.Errorf("%+v", got)
	}
	r.failed(r.do(pairsOf(many(501))), http.StatusRequestEntityTooLarge, errcode.APIRequestInvalid)
	r.failed(r.do(pairsOf(`{"pairs":[{"a":"`+strings.Repeat("x", maxPairsBody)+`"}]}`)), http.StatusRequestEntityTooLarge, errcode.APIRequestInvalid)
	for _, body := range []string{`{}`, `{"pairs":[]}`, `{"pairs":[1]}`, `[]`, `{"pairs":[{"a":"1","b":"2","c":"3"}]}`} {
		r.failed(r.do(pairsOf(body)), http.StatusBadRequest, errcode.APIRequestInvalid)
	}

	// Without room none of the request is taken.
	c.pairs, c.room = nil, 1
	r.failed(r.do(pairsOf(many(2))), http.StatusTooManyRequests, errcode.TooManyPairs)
	if len(c.pairs) != 0 {
		t.Errorf("%q", c.pairs)
	}

	// Without the record nothing is done.
	r.unwriten = errcode.New(errcode.AccessLogUnwritable)
	if a := r.do(pairsOf(many(1))); a.Code != http.StatusServiceUnavailable || len(c.pairs) != 0 {
		t.Errorf("%d %q", a.Code, c.pairs)
	}
}

// The permission to send opens nothing else.
//
// Requirements: 007/FR-017, 007/FR-027
func TestSendOnly(t *testing.T) {
	r := newRig(t)
	sender(r)
	for _, e := range r.s.routes.table {
		r.clk.Advance(time.Second) // below the rate
		if e.path == "/correlation/pairs" || e.rule.Public || e.rule.Permission == "" {
			continue
		}
		path := strings.NewReplacer("{uuid}", "00000000-0000-0000-0000-000000000001", "{other}", "00000000-0000-0000-0000-000000000002").Replace(e.path)
		if a := r.do(asked{method: e.method, path: path, token: "send"}); a.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d", e.method, e.path, a.Code)
		}
	}
}

// Requirements: 007/FR-017
func FuzzPairs(f *testing.F) {
	f.Add(`{"pairs":[{"a":"one@example.com","b":"two@example.com"}]}`)
	f.Add(`{"pairs":[{"a":"\u0000","b":"\ud800"},{}]}`)
	f.Fuzz(func(t *testing.T, body string) {
		r := newRig(t)
		c := sender(r)
		a := r.do(pairsOf(body))
		if a.Code != http.StatusOK {
			if len(c.pairs) != 0 {
				t.Fatalf("%d, and %q were sent", a.Code, c.pairs)
			}
			return
		}
		var out PairsAnswer
		if err := json.Unmarshal(a.Body.Bytes(), &out); err != nil || out.Accepted != len(c.pairs) || out.Accepted+len(out.Refused) > maxPairs {
			t.Fatalf("%v %+v %q", err, out, c.pairs)
		}
	})
}
