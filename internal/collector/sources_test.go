// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

const platformSecret = "secret-of-the-platform"

// fakePBX accepts one connection at a time and says what it is given.
func fakePBX(t *testing.T) (address string, conns <-chan net.Conn, down func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	out := make(chan net.Conn, 10)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			fmt.Fprint(c, "Asterisk Call Manager/9.0.0\r\n")
			for in := bufio.NewReader(c); ; {
				if line, err := in.ReadString('\n'); err != nil || strings.TrimSpace(line) == "" {
					break
				}
			}
			fmt.Fprint(c, "Response: Success\r\n\r\n")
			out <- c
		}
	}()
	return l.Addr().String(), out, func() { l.Close() }
}

// checkPlatform: a PBX says which calls it joined; when it stops, everything
// else goes on.
func checkPlatform(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	address, conns, down := fakePBX(t)
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(platformSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Correlation.Platforms = []config.Platform{{Name: "pbx-a", Address: address, Insecure: true, User: "monitor", SecretFile: file}}
	rt, logs, stop := serve(t, cfg, path)
	defer stop()
	source := func() statusview.PlatformStatus { return rt.CorrelationStatus().Sources[0] }
	pbx := <-conns
	eventually(t, "the connection", func() bool { return source().State == "connected" })
	call := func(id, header string) leg {
		return leg{rt, ingest.SourceAgent, "edge-a", id + "@example.com", header, 0}
	}
	// It says it before the messages of the second call arrive.
	a, b := call("platform-a", ""), call("platform-b", "")
	a.start(t)
	fmt.Fprintf(pbx, "Event: DialBegin\r\nChannel: PJSIP/1\r\nUniqueid: 1\r\nLinkedid: 1\r\nChanVariable: CHANNEL(pjsip,call-id)=%s\r\nDestChannel: PJSIP/2\r\nDestUniqueid: 2\r\nDestLinkedid: 1\r\nDestChanVariable: CHANNEL(pjsip,call-id)=%s\r\n\r\n", a.id, b.id)
	eventually(t, "the event", func() bool { return source().LastDataAt != nil })
	b.start(t)
	eventually(t, "the link", func() bool { return source().Linked == 1 })
	a.refuse(t)
	b.refuse(t)
	eventually(t, "both sides stored", func() bool { return db.sum(t, "1", "leg_link", "method = 'platform'") == 2 })

	down()
	pbx.Close()
	eventually(t, "the end of the connection", func() bool { s := source(); return s.State == "connecting" && s.Error != "" })
	eventually(t, "the event of it", func() bool { return len(eventsOf(rt, observe.EventPlatformSilent)) == 1 })
	c, d := call("header-a", "X-CID: 4711\r\n"), call("header-b", "X-CID: 4711\r\n")
	c.start(t)
	d.start(t)
	eventually(t, "another method", func() bool { return rt.Metrics.Counter("collector_links_total", "header").Value() == 1 })
	for r := range rt.Index.Rows(access.Everything()) {
		id, err := writeq.ParseUUID(r.CallUUID)
		if err != nil {
			t.Fatal(err)
		}
		if o := rt.correlator.Outcomes(assembly.UUID(id))[2]; o.Method != correlation.ByPlatform || o.Reason != correlation.SourceDown {
			t.Errorf("%+v", o)
		}
	}
	c.refuse(t)
	d.refuse(t)
	eventually(t, "every call", func() bool { return db.sum(t, "1", "call", "true") == 4 })
	if e := eventsOf(rt, observe.EventPlatformSilent)[0]; e.Subject != "pbx-a" || e.Reason == "" {
		t.Errorf("%+v", e)
	}
	view, err := json.Marshal(rt.StatusView())
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{platformSecret, "platform-a@", "4711"} {
		if strings.Contains(logs.String(), private) || strings.Contains(string(view), private) {
			t.Errorf("%s in the log or the state", private)
		}
	}
}

// checkPairs: pairs of calls in memory, of calls that ended 3 hours before,
// and of one of each.
func checkPairs(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	rt, logs, stop := serve(t, cfg, path)
	defer stop()
	call := func(id string, age time.Duration) leg {
		return leg{rt, ingest.SourceAgent, "edge-a", id + "@example.com", "", age}
	}
	old := []leg{call("old-a", 3*time.Hour), call("old-b", 3*time.Hour), call("old-c", 3*time.Hour), call("ancient", 30*time.Hour)}
	for _, l := range old {
		l.start(t)
		l.refuse(t)
	}
	eventually(t, "the old calls stored", func() bool { return db.sum(t, "1", "call", "true") == len(old) })
	rt.correlator.engine.Reset()
	now := call("now", 0)
	now.start(t)
	eventually(t, "the call in progress", func() bool { return rt.correlator.engine.Stats().Legs == 1 })

	result := func(name string) uint64 { return rt.Metrics.Counter("collector_pairs_total", name).Value() }
	links := func() int { return db.sum(t, "1", "leg_link", "method = 'external'") }
	send := func(a, b leg) { rt.SendPairs("contact-center", [][2]string{{a.id, b.id}}) }
	began := time.Now()
	send(old[0], old[1])
	eventually(t, "two that ended", func() bool { return links() == 2 })
	if d := time.Since(began); d > time.Minute {
		t.Errorf("linked after %s", d)
	}
	send(old[1], old[0])
	eventually(t, "the same pair again", func() bool { return result("linked") == 2 })

	send(now, old[2])
	eventually(t, "one that goes on", func() bool { return result("linked") == 3 })
	now.refuse(t)
	eventually(t, "both sides", func() bool { return links() == 4 })

	// One that is not known, and one that is too old.
	send(now, call("nobody", 0))
	send(now, old[3])
	eventually(t, "the search", func() bool { return len(rt.correlator.pairs) == 0 })
	if room := rt.PairsRoom(); room != correlation.MaxGiven-2 {
		t.Errorf("%d can wait", room)
	}
	if n := links(); n != 4 {
		t.Errorf("%d rows of links", n)
	}
	ref, err := rt.correlator.storedCall(t.Context(), old[0].id)
	if err != nil || ref == nil {
		t.Fatal(ref, err)
	}
	found, err := rt.store.Links(t.Context(), []storage.CallRef{callRef(*ref)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range found[writeq.UUID(ref.ID)] {
		if l.Method != "external" || l.Kind != "deterministic" || l.State != "automatic" || !strings.Contains(string(l.Evidence), `"source": "contact-center"`) && !strings.Contains(string(l.Evidence), `"source":"contact-center"`) {
			t.Errorf("%+v %s", l, l.Evidence)
		}
	}
	if strings.Contains(logs.String(), "old-a@") {
		t.Error("a Call-ID in the log")
	}
}

// checkReview: what a person says of a link stays with it when more evidence
// of it comes, with its calls in memory and when only the storage has them.
func checkReview(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	rt, _, stop := serve(t, cfg, path)
	defer stop()
	a := leg{rt, ingest.SourceAgent, "edge-a", "one@example.com", "X-CID: 4711\r\n", 0}
	b := leg{rt, ingest.SourceAgent, "edge-a", "two@example.com", "X-CID: 4711\r\n", 0}
	for _, l := range []leg{a, b} {
		l.start(t)
	}
	total := rt.Metrics.Counter("collector_links_total", "header")
	eventually(t, "the link", func() bool { return total.Value() == 1 })
	a.refuse(t)
	b.refuse(t)
	eventually(t, "its rows", func() bool { return db.sum(t, "1", "leg_link", "true") == 2 })
	eventually(t, "its calls", func() bool { return db.sum(t, "1", "call", "true") == 2 })
	ref, err := rt.correlator.storedCall(t.Context(), a.id)
	if err != nil || ref == nil {
		t.Fatal(ref, err)
	}
	groups := &search.Groups{Memory: rt.correlator.engine, Index: rt.Index, Queue: rt.Queue, Storage: rt.store}
	other, err := rt.correlator.storedCall(t.Context(), b.id)
	if err != nil || other == nil {
		t.Fatal(other, err)
	}
	review := func(s correlation.State, by *correlation.Review) {
		t.Helper()
		l, err := groups.Between(t.Context(), *ref, other.ID, access.Everything())
		if err != nil || l == nil {
			t.Fatal(l, err)
		}
		l.Link.State, l.Link.Review = s, by
		if err := rt.ReviewLink(t.Context(), l.Link.Link); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Minute)
	stored := func(name string, state correlation.State, by string, evidence int) {
		t.Helper()
		groups := *groups
		groups.Memory = nil
		for _, x := range [2][2]correlation.Ref{{*ref, *other}, {*other, *ref}} {
			l, err := groups.Between(t.Context(), x[0], x[1].ID, access.Everything())
			if err != nil || l == nil {
				t.Fatal(name, l, err)
			}
			if k := l.Link; k.State != state || len(k.Evidence) != evidence || (k.Review == nil) != (by == "") || k.Review != nil && (k.Review.ByName != by || k.Review.Note != "a note" || !k.Review.At.Equal(at)) {
				t.Errorf("%s: %+v, %+v", name, k, k.Review)
			}
		}
	}
	review(correlation.Rejected, &correlation.Review{ByID: "id-ana", ByName: "ana", Note: "a note", At: at})
	stored("rejected", correlation.Rejected, "ana", 1)

	rows := func() int { return db.sum(t, "1", "leg_link", "true") }
	rt.SendPairs("pbx-a", [][2]string{{a.id, b.id}})
	eventually(t, "evidence in memory", func() bool { return rows() == 6 })
	stored("more evidence", correlation.Rejected, "ana", 2)
	rt.correlator.engine.Reset()
	rt.SendPairs("pbx-b", [][2]string{{a.id, b.id}})
	eventually(t, "evidence in the storage", func() bool { return rows() == 8 })
	stored("evidence without the memory", correlation.Rejected, "ana", 3)
	review(correlation.Automatic, nil)
	stored("undone", correlation.Automatic, "", 3)
}

// Requirements: 007/FR-006, 007/FR-012
func TestReview(t *testing.T) {
	t.Parallel()
	checkReview(t, sqliteDB(t))
}

// Requirements: 007/FR-008, 007/FR-009, 007/FR-018
func TestPlatform(t *testing.T) {
	t.Parallel()
	checkPlatform(t, sqliteDB(t))
}

// Requirements: 007/FR-017, 007/FR-030
func TestPairs(t *testing.T) {
	t.Parallel()
	checkPairs(t, sqliteDB(t))
}

// A reload opens the platforms that are new and closes the others.
//
// Requirements: 007/FR-008, 007/FR-023
func TestPlatformReload(t *testing.T) {
	t.Parallel()
	db := sqliteDB(t)
	cfg, path := db.config(t)
	address, conns, _ := fakePBX(t)
	rt, _, stop := serve(t, cfg, path)
	defer stop()
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(platformSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	next := *rt.Config()
	next.Correlation.Platforms = []config.Platform{{Name: "pbx-a", Address: address, Insecure: true, User: "monitor", SecretFile: file}}
	rt.cfg.Store(&next)
	rt.correlator.set()
	first := <-conns
	eventually(t, "the connection", func() bool { return rt.CorrelationStatus().Sources[0].State == "connected" })
	rt.correlator.set()
	other := next
	other.Correlation.Platforms = nil
	rt.cfg.Store(&other)
	rt.correlator.set()
	if n := len(rt.CorrelationStatus().Sources); n != 0 {
		t.Errorf("%d sources", n)
	}
	if err := first.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Read(make([]byte, 1)); err == nil || os.IsTimeout(err) {
		t.Errorf("the connection goes on: %v", err)
	}
	if len(conns) != 0 {
		t.Error("it connected again without a change")
	}
}
