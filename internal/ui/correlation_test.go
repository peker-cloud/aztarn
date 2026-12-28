// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

func (x seen) checked(id string) bool {
	for _, n := range all(x.Node, "id", id) {
		for _, a := range n.Attr {
			if a.Key == "checked" {
				return true
			}
		}
	}
	return false
}

// Requirements: 007/FR-014, 007/FR-015, 007/FR-023
func TestCorrelationSettings(t *testing.T) {
	s := open(t)
	_, secret := s.Token("correlation", []access.Permission{access.ViewCalls, access.ManageCorrelation})
	cookie := s.signIn(secret, false)
	_, only := s.Token("rules", []access.Permission{access.ViewCalls, access.ManageRules})
	if x := s.see("/correlation/settings", s.signIn(only, false)); x.status != http.StatusForbidden {
		t.Errorf("without the permission: %d", x.status)
	}
	x := s.see("/correlation/settings", cookie)
	if x.status != http.StatusOK || !x.checked("method_header") || !x.checked("method_media_fingerprint") || x.checked("method_similarity") {
		t.Fatalf("%d %s", x.status, x.body)
	}
	if got := x.typed("headers"); got != "X-CID\nSession-ID compare=session_id" {
		t.Errorf("the headers are %q", got)
	}
	if got := x.field("fingerprint_threshold"); got != "" || !strings.Contains(x.one("fingerprint_threshold-about"), "Empty: 60") {
		t.Errorf("%q %q", got, x.one("fingerprint_threshold-about"))
	}
	if !strings.Contains(x.one("advice"), "X-CID") || !strings.Contains(x.one("methods"), "Blind transfers") || !strings.Contains(x.one("sources"), "correlation.platforms") || x.one("no-aside") == "" {
		t.Errorf("%s", x.body)
	}

	// The form as it is changes nothing.
	form := func(more ...string) url.Values {
		v := url.Values{"version": {s.version()}, "headers": {"X-CID\r\nSession-ID compare=session_id"}, "hosts": {""}, "fingerprint_threshold": {""}, "fingerprint_minimum": {""}, "fingerprint_margin": {""}, "similarity_threshold": {""}, "similarity_margin": {""}}
		for _, m := range correlation.Methods {
			if m != correlation.BySimilarity {
				v.Set("method_"+string(m), "on")
			}
		}
		for i := 0; i < len(more); i += 2 {
			if v.Set(more[i], more[i+1]); more[i+1] == "off" {
				v.Del(more[i])
			}
		}
		return v
	}
	s.save("/correlation/settings", cookie, form())
	if c := s.Definitions.Current().Document().Correlation; c.Methods != nil || c.Headers != nil || c.Hosts != nil {
		t.Errorf("the values of the product were written: %+v", c)
	}

	s.change(func(d *definitions.Document) {
		d.Trunks = []definitions.Trunk{{Name: "carrier-a", Matches: []definitions.Match{{Network: "198.51.100.0/24"}}}}
	})
	x = s.save("/correlation/settings", cookie, form("method_similarity", "on", "method_replaces", "off", "headers", "X-Call-Ref ignore=carrier-a\n\nX-CID", "hosts", "pbx-a: 192.0.2.10, 198.51.100.10", "fingerprint_threshold", "70"))
	use := s.Definitions.Current().Correlation()
	if use.Off[correlation.BySimilarity] || !use.Off[correlation.ByReplaces] || use.Off[correlation.ByHeader] || use.Fingerprint.Threshold != 70 || use.Fingerprint.Minimum != 8 || len(use.Hosts) != 1 || len(use.Headers) != 2 || use.Headers[0].IgnoreTrunks[0] != "carrier-a" {
		t.Errorf("%+v", use)
	}
	if x.typed("headers") != "X-Call-Ref ignore=carrier-a\nX-CID" || x.typed("hosts") != "pbx-a: 192.0.2.10, 198.51.100.10" || x.field("fingerprint_threshold") != "70" || !x.checked("method_similarity") {
		t.Errorf("%q %q", x.typed("headers"), x.typed("hosts"))
	}

	// What is not accepted says where it is and keeps what was typed.
	x, _ = s.send("/correlation/settings", cookie, form("headers", "X-CID\n\nBad(name)\nX-A ignore=gone\nX-B what=1", "hosts", "one", "fingerprint_minimum", "many"))
	why := x.one("not-accepted")
	if x.status != http.StatusBadRequest || !strings.Contains(why, "headers:5") || !strings.Contains(why, "hosts:1") || !strings.Contains(why, "fingerprint_minimum") || x.field("fingerprint_minimum") != "many" {
		t.Errorf("%d %q", x.status, why)
	}
	x, _ = s.send("/correlation/settings", cookie, form("headers", "X-CID\n\nBad(name)\nX-A ignore=gone", "hosts", "one: 192.0.2.10", "similarity_margin", "90"))
	why = x.one("not-accepted")
	if x.status != http.StatusBadRequest || !strings.Contains(why, "headers:3.name") || !strings.Contains(why, "headers:4.ignore_trunks[0]") || !strings.Contains(why, "hosts:1.addresses") || !strings.Contains(why, "similarity_margin") {
		t.Errorf("%d %q", x.status, why)
	}

	// Without any header it is not the same as with those of the product.
	x = s.save("/correlation/settings", cookie, form("headers", ""))
	if c := s.Definitions.Current().Document().Correlation; c.Headers == nil || len(c.Headers) != 0 || x.typed("headers") != "" {
		t.Errorf("%+v %q", c.Headers, x.typed("headers"))
	}

	// Two people: the second one does not write over the first.
	late := form("fingerprint_margin", "20")
	s.save("/correlation/settings", cookie, form("fingerprint_margin", "15"))
	x, _ = s.send("/correlation/settings", cookie, late)
	if x.status != http.StatusPreconditionFailed || x.field("fingerprint_margin") != "20" || x.one("fingerprint_margin-now") != "Saved now: 15" || x.one("changed-by") == "" {
		t.Errorf("%d %q %q", x.status, x.field("fingerprint_margin"), x.one("fingerprint_margin-now"))
	}
}

// A value that calls which are not related have is in the page, and the legs
// of a call are in the list and are found with any of them.
//
// Requirements: 007/FR-014, 007/FR-025
func TestLegsInTheList(t *testing.T) {
	s := open(t)
	_, secret := s.Token("correlation", []access.Permission{access.ViewCalls, access.ManageCorrelation})
	cookie := s.signIn(secret, false)
	at := s.Clock.Now()
	legs := webrig.Transferred("whole")
	uuids := s.PlayLegs(at, legs)
	s.Until("the links", func() bool {
		return len(s.Hub.Sizes(slices.Collect(s.Index.Rows(access.Everything())), access.Everything())) == 3
	})
	live := s.see("/live", cookie)
	if n := strings.Count(live.body, "/whole\""); n != 3 || !strings.Contains(live.body, "3 legs") {
		t.Errorf("%d marks in live", n)
	}
	for _, id := range uuids {
		if x := s.see("/live?q="+url.QueryEscape("group:"+id), cookie); x.status != http.StatusOK || strings.Count(x.body, "data-row=") != 3 {
			t.Errorf("group: in live: %d, %d rows", x.status, strings.Count(x.body, "data-row="))
		}
	}
	// The end of a call is told with the next tick, which here can be after
	// the next call: the value comes back, or has too many legs.
	calls := 0
	s.Until("the value", func() bool {
		id, at := fmt.Sprintf("alone-%d@example.com", calls), s.Clock.Now()
		calls++
		s.Play(webrig.Message{At: at, First: "INVITE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE", More: []string{"X-CID: constant"}})
		s.Play(webrig.Message{At: at.Add(100 * time.Millisecond), First: "SIP/2.0 486 Busy Here", CallID: id, CSeq: "1 INVITE", Src: webrig.Bob, Dst: webrig.Alice})
		s.Clock.Forward(10 * time.Second)
		return len(s.ValuesSetAside()) == 1
	})
	if got := s.see("/correlation/settings", cookie).one("aside"); !strings.Contains(got, "constant") || !strings.Contains(got, "It came back after its calls had ended") && !strings.Contains(got, "More legs than a call can have") {
		t.Errorf("%q", got)
	}
}

// Requirements: 007/FR-023
func TestCorrelationOff(t *testing.T) {
	s := open(t, func(c *config.Config) { c.Correlation.Enabled = false })
	_, secret := s.Token("correlation", []access.Permission{access.ViewCalls, access.ManageCorrelation})
	cookie := s.signIn(secret, false)
	if x := s.see("/correlation/settings", cookie); x.status != http.StatusOK || !strings.Contains(x.one("correlation-off"), "correlation.enabled") {
		t.Errorf("%d %q", x.status, x.one("correlation-off"))
	}
}
