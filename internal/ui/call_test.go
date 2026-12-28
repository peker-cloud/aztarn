// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
	"github.com/peker-cloud/aztarn/internal/ui/format"
)

// detail is a call as the API has it.
func (s *site) detail(secret, uuid string) (d api.CallDetail) {
	s.t.Helper()
	s.Clock.Forward(time.Second)
	r, _ := http.NewRequestWithContext(s.t.Context(), http.MethodGet, s.URL+api.Base+"/calls/"+uuid+"?raw=false", nil)
	r.Header.Set("Authorization", "Bearer "+secret)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil || resp.StatusCode != http.StatusOK {
		s.t.Fatal(resp.StatusCode, err)
	}
	return d
}

// fact is a value of the summary.
func (x seen) fact(name string) string {
	if n := all(x.Node, "data-value", name); len(n) == 1 {
		return words(n[0])
	}
	return "?"
}

// table returns the cells of the table that an element names.
func (x seen) table(label string) (out [][]string) {
	for _, t := range all(x.Node, "aria-labelledby", label) {
		if t.Data != "table" {
			continue // the region around it
		}
		for tr := range t.Descendants() {
			if tr.Data != "tr" || tr.Parent.Data != "tbody" {
				continue
			}
			var row []string
			for td := range tr.ChildNodes() {
				row = append(row, strings.TrimSpace(words(td)))
			}
			out = append(out, row)
		}
	}
	return out
}

func value[T any](v *T, write func(T) string) string {
	if v == nil {
		return "–"
	}
	return write(*v)
}

func same(s string) string { return s }

// Every golden call says on its page what the API says of it.
//
// Requirements: 005/FR-011, 005/FR-029
func TestCallIsThatOfTheAPI(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("person", nil)
	cookie, f := s.signIn(secret, false), format.New("en", time.UTC)
	badges := map[string]bool{}
	for name, uuids := range s.Calls {
		for _, id := range uuids {
			d, x := s.detail(secret, id.String()), s.see("/calls/"+id.String(), cookie)
			if x.status != http.StatusOK {
				t.Fatalf("%s: %d", name, x.status)
			}
			c := d.Call
			for fact, want := range map[string]string{
				"call_id": c.CallID, "first_at": f.Time(c.FirstAt), "answered_at": value(c.AnsweredAt, f.Time), "ended_at": value(c.EndedAt, f.Time),
				"src": value(c.Src, same), "dst": value(c.Dst, same), "from_uri": value(c.FromURI, same), "release_reason": value(c.ReleaseReason, same),
				"srd":      value(c.SRDMS, func(n int64) string { return f.Millis(time.Duration(n) * time.Millisecond) }),
				"duration": value(c.DurationMS, func(n int64) string { return f.Duration(time.Duration(n) * time.Millisecond) }),
				"nodes":    strings.Join(c.NodeIDs, ", "), "state": "Ended",
			} {
				if got := x.fact(fact); got != want {
					t.Errorf("%s: %s is %q, want %q", name, fact, got, want)
				}
			}
			if c.CloseReason != nil && x.fact("close_reason") == *c.CloseReason {
				t.Errorf("%s: %s has no text", name, *c.CloseReason)
			}
			rows := x.table("messages")
			if len(rows) != len(d.Messages) || len(rows) == 0 {
				t.Errorf("%s: %d messages, want %d", name, len(rows), len(d.Messages))
				continue
			}
			for i, m := range d.Messages {
				o := m.Observations[0]
				label := value(m.Method, same)
				if m.Method == nil {
					label = fmt.Sprintf("%d (%s)", *m.Status, m.CSeqMethod)
				}
				var nodes []string
				for _, o := range m.Observations {
					nodes = append(nodes, o.Node)
				}
				want := []string{f.Exact(o.CorrectedAt), label, value(o.Src, same), value(o.Dst, same), strings.Join(nodes, ", ")}
				if !slices.Equal(rows[i][:5], want) {
					t.Errorf("%s, message %d: %q, want %q", name, i+1, rows[i], want)
				}
				marks := rows[i][5]
				if strings.Contains(marks, "Retransmission") != m.Retransmission || strings.Contains(marks, "Late") != m.Late || strings.Contains(marks, " ms") != (o.CorrectedAt.Sub(o.CapturedAt).Abs() >= 50*time.Microsecond) {
					t.Errorf("%s, message %d: marks %q", name, i+1, marks)
				}
				for _, b := range []string{"Retransmission", "estimated"} {
					badges[b] = badges[b] || strings.Contains(marks, b)
				}
			}
			media := x.table("media")
			if len(media) < len(d.Flows) {
				t.Errorf("%s: %d streams, want %d", name, len(media), len(d.Flows))
			}
			for _, fl := range d.Flows {
				if !slices.ContainsFunc(media, func(r []string) bool {
					return strings.Contains(r[0], fmt.Sprintf("SSRC 0x%08X", fl.SSRC)) && r[1] == fl.Node && strings.HasPrefix(r[2], value(fl.Src, same)+"→ "+value(fl.Dst, same)) && r[3] == f.Number(int64(fl.Packets)) &&
						strings.Contains(r[5], value(fl.JitterMS, func(v float64) string { return f.Decimal(v, 1) + " ms" })) && strings.Contains(r[2], "SDP: announced ") == (fl.AddressMismatch != nil)
				}) {
					t.Errorf("%s: no row for %+v in %q", name, fl, media)
				}
			}
			if len(d.RTCP) == 0 {
				for _, r := range media {
					if !slices.Equal(r[8:], slices.Repeat([]string{"not reported"}, 4)) {
						t.Errorf("%s: reports that do not exist: %q", name, r)
					}
				}
			}
			if got := len(x.table("clocks")); got != len(d.Corrections) {
				t.Errorf("%s: %d corrections, want %d", name, got, len(d.Corrections))
			}
			// The script of a call in progress gets the same texts.
			var st struct {
				Values map[string]*string
				Media  []struct{ Cells []struct{ Value *string } }
			}
			if err := json.Unmarshal([]byte(s.see("/calls/"+id.String()+"/state", cookie).text()), &st); err != nil {
				t.Fatal(err)
			}
			for k, v := range st.Values {
				if got := x.fact(k); got != strings.TrimSpace(value(v, same)) {
					t.Errorf("%s: %s is %q for the script, %q on the page", name, k, value(v, same), got)
				}
			}
			if len(st.Media) != len(media) {
				t.Errorf("%s: %d streams for the script", name, len(st.Media))
			}
		}
	}
	for _, b := range []string{"Retransmission", "estimated"} {
		if !badges[b] {
			t.Errorf("no golden call has the mark %s", b)
		}
	}
	x := s.see("/calls/"+s.Calls["hep-node-estimated"][0].String(), cookie)
	if clocks := fmt.Sprint(x.table("clocks")); !strings.Contains(clocks, "Estimated against node") || !strings.Contains(clocks, "%") {
		t.Errorf("corrections %s", clocks)
	}
}

func (x seen) text() string { return x.body }

// What is not found of a call is said with its reason, and the summary
// stays.
//
// Requirements: 005/FR-011, 005/FR-029
func TestCallStates(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	uuid := s.Calls["basic-call"][0].String()
	for _, x := range []struct {
		name   string
		change func(*api.Opened)
		says   string
		detail bool
	}{
		{"expired", func(o *api.Opened) { o.DetailState = "detail_expired" }, "retention ended", false},
		{"archived", func(o *api.Opened) { o.DetailState, o.Archived = "detail_expired", true }, "aztarn storage rehydrate 20", false},
		{"unreadable", func(o *api.Opened) { o.DetailState = "detail_unreadable" }, "cannot be read", false},
		{"too large", func(o *api.Opened) { o.DetailState = "detail_too_large" }, "over the size limit", false},
		{"rehydrated", func(o *api.Opened) { o.Rehydrated = true }, "brought back from the archive", true},
		{"partial", func(o *api.Opened) { o.Call.Partial = true }, "start of this call was not observed", true},
		{"order", func(o *api.Opened) { o.OrderConflict = true }, "contradict the order", true},
		{"overflow", func(o *api.Opened) { o.Overflow = map[string]uint64{"INFO": 1200, "BYE": 34} }, "1,234 messages were beyond", true},
		{"closing", func(o *api.Opened) { o.State = "closing" }, "Ended", true},
		{"live", func(o *api.Opened) { o.State, o.Call.EndedAt, o.Call.CloseReason = "live", nil, nil }, "In progress", true},
		{"late", func(o *api.Opened) {
			was := o.Messages
			o.Messages = func(yield func(api.Message) bool) {
				for m := range was {
					m.Late = m.Seq == 2
					if !yield(m) {
						return
					}
				}
			}
		}, "Late", true},
	} {
		s.ui.Opens(func(c *api.Caller, uuid string) (*api.Opened, error) {
			o, err := c.OpenCall(uuid, false)
			if err == nil {
				x.change(o)
			}
			return o, err
		})
		p := s.see("/calls/"+uuid, cookie)
		if p.status != http.StatusOK || !strings.Contains(words(p.Node), x.says) || p.fact("caller") == "" || (len(p.table("messages")) > 0) != x.detail {
			t.Errorf("%s: %d, %d messages: %s", x.name, p.status, len(p.table("messages")), words(all(p.Node, "id", "notices")[0]))
		}
	}
}

// A call that does not exist and one that somebody may not see have the
// same page.
//
// Requirements: 005/FR-011, 005/FR-022
func TestCallNotAvailable(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("person", nil, "another-node")
	cookie := s.signIn(secret, false)
	page := func(uuid string) string {
		t.Helper()
		x := s.see("/calls/"+uuid, cookie)
		if x.status != http.StatusNotFound || !strings.Contains(x.body, "AZ-1323") {
			t.Errorf("%s: %d", uuid, x.status)
		}
		for _, id := range all(x.Node, "class", "caption") {
			if strings.Contains(words(id), "Request") {
				x.body = strings.Replace(x.body, words(id), "", 1)
			}
		}
		return strings.ReplaceAll(x.body, uuid, "")
	}
	hidden, unknown := page(s.Calls["basic-call"][0].String()), page("00000000-0000-4000-8000-000000000000")
	if hidden != unknown {
		t.Errorf("the pages differ:\n%s\n%s", hidden, unknown)
	}
}

// Without scripts a long call has pages of 200 messages.
//
// Requirements: 005/FR-002, 005/FR-011
func TestCallPages(t *testing.T) {
	s := open(t)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	uuid := playLong(s.Rig, 450)
	for path, want := range map[string]string{"": "1 200", "?page=2": "201 400", "?page=3": "401 450", "?m=333": "201 400", "?m=333&page=1": "1 200", "?m=9999": "1 200"} {
		x := s.see("/calls/"+uuid+path, cookie)
		var seqs []string
		for _, a := range all(x.Node, "href", "") {
			if h, _ := attr(a, "href"); strings.Contains(h, "/messages/") {
				seqs = append(seqs, h[strings.LastIndex(h, "/")+1:])
			}
		}
		if len(seqs) == 0 || seqs[0]+" "+seqs[len(seqs)-1] != want {
			t.Errorf("%q: messages %q, want %s", path, seqs, want)
		}
		if marked := all(x.Node, "aria-current", "true"); (len(marked) == 1) != (path == "?m=333") {
			t.Errorf("%q: %d messages are marked", path, len(marked))
		}
	}
	for _, bad := range []string{"?page=0", "?page=x", "?m=-1", "?n=1"} {
		if x := s.see("/calls/"+uuid+bad, cookie); x.status != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, x.status)
		}
	}
}

// playLong plays a call in progress with n messages and returns its UUID.
func playLong(r *webrig.Rig, n int) string {
	id, at := fmt.Sprintf("long-%d@example.com", n), r.Clock.Now()
	r.Play(webrig.Message{At: at, First: "INVITE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE"})
	for i := 1; i < n; i++ {
		r.Play(webrig.Message{At: at.Add(time.Duration(i) * time.Millisecond), First: "INFO sip:5550002@example.com SIP/2.0", CallID: id, CSeq: fmt.Sprintf("%d INFO", i+1)})
	}
	return r.Live(id, n)
}
