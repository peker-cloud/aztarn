// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package platform

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// recorded is what a server said, as tools/asterisk-lab keeps it.
func recorded(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))
}

var recordings = []string{"asterisk-22-pjsip", "asterisk-16-pjsip", "asterisk-16-sip"}

// all reads every packet after the greeting.
func all(t testing.TB, b []byte) (out []*event, err error) {
	t.Helper()
	r := newReader(bytes.NewReader(b))
	if _, _, _, err := r.next(); err != nil {
		return nil, err
	}
	for {
		e, err := r.read()
		if err != nil {
			return out, err
		}
		out = append(out, e)
	}
}

// Two legs of a call through the server, as each version and each driver
// says it.
//
// Requirements: 007/FR-008
func TestRecordedEvents(t *testing.T) {
	for _, name := range recordings {
		t.Run(name, func(t *testing.T) {
			events, err := all(t, recorded(t, name))
			if !errors.Is(err, io.EOF) || len(events) < 10 || events[0].response != "Success" {
				t.Fatalf("%d events, %v", len(events), err)
			}
			c := newChannels(MaxChannels)
			var got []string
			empty := false
			for _, e := range events {
				empty = empty || e.name == "Newchannel" && e.from.told && e.from.callID == ""
				for _, j := range c.take(e) {
					slices.Sort(j.callIDs)
					got = append(got, j.basis+" "+strings.Join(j.callIDs, " "))
				}
			}
			if len(got) < 2 || !strings.HasPrefix(got[0], "linkedid ") || !strings.HasPrefix(got[len(got)-1], "bridge ") {
				t.Fatalf("%q", got)
			}
			for _, g := range got {
				if _, ids, _ := strings.Cut(g, " "); len(strings.Fields(ids)) != 2 || ids != got[0][len("linkedid "):] {
					t.Errorf("%q", got)
				}
			}
			if !empty {
				t.Error("a new channel has its Call-ID already: the note of R-06 is not true for this version")
			}
			for id := range c.byID { // the server can stop before the calls end
				c.take(&event{name: "Hangup", from: end{id: id}})
			}
			if len(c.byID)+len(c.sets)+c.ages.Len() != 0 {
				t.Errorf("%d channels and %d sets are left after every hangup", len(c.byID), len(c.sets))
			}
		})
	}
}

func packet(lines ...string) string { return strings.Join(lines, "\r\n") + "\r\n\r\n" }

// Requirements: 007/FR-008
func TestReaderLimits(t *testing.T) {
	hello := "Asterisk Call Manager/9.0.0\r\n"
	id := "ChanVariable: SIPCALLID="
	exact := id + strings.Repeat("a", MaxLine-len(id))
	for _, x := range []struct {
		name, text string
		want       string
		err        error
	}{
		{"a line of 1,024 bytes", packet("Event: Newstate", "Uniqueid: 1", exact), exact[len(id):], io.EOF},
		{"one more", packet("Event: Newstate", exact+"a", "Uniqueid: 1"), "", io.EOF},
		{"a line over the buffer", packet("Event: Newstate", "X: "+strings.Repeat("a", 20_000), "Uniqueid: 1", id+"x"), "x", io.EOF},
		{"an event of 64 KiB", packet("Event: Newstate", strings.Repeat("X: "+strings.Repeat("a", 95)+"\r\n", 600)+id+"x"), "x", io.EOF},
		{"a longer event", packet("Event: Newstate", strings.Repeat("X: "+strings.Repeat("a", 95)+"\r\n", 700)+id+"x"), "none", errTooLong},
		{"a line without end", strings.Repeat("a", 100_000), "none", errTooLong},
		{"cut", "Event: Newstate\r\nUniqueid: 1\r\n", "none", io.EOF},
		{"empty lines before", "\r\n\r\n" + packet("Event: Newstate", id+"x"), "x", io.EOF},
		{"only line feeds", "Event: Newstate\n" + id + "x\n\n", "x", io.EOF},
		{"other variables", packet("Event: Newstate", "ChanVariable: OTHER=y", id+"x", "ChanVariable: ANOTHER"), "x", io.EOF},
		{"an equal sign", packet("Event: Newstate", id+"a=b"), "a=b", io.EOF},
		{"not text", packet("Event: Newstate", id+"\xff\xfe"), "", io.EOF},
	} {
		t.Run(x.name, func(t *testing.T) {
			events, err := all(t, []byte(hello+x.text))
			got := "none"
			if len(events) > 0 {
				got = events[0].from.callID
			}
			if got != x.want || !errors.Is(err, x.err) {
				t.Errorf("%.40q %v, want %.40q %v", got, err, x.want, x.err)
			}
		})
	}
}

func state(id, linkedid, callID string) *event {
	return &event{name: "Newstate", from: end{id: id, linkedid: linkedid, callID: callID}}
}

func bridged(id, bridge string) *event {
	return &event{name: "BridgeEnter", from: end{id: id}, bridge: bridge}
}

// Requirements: 007/FR-008
func TestChannels(t *testing.T) {
	c := newChannels(4)
	want := func(name string, e *event, want ...string) {
		t.Helper()
		var got []string
		for _, j := range c.take(e) {
			got = append(got, j.basis+" "+j.id+": "+strings.Join(j.callIDs, " "))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	want("one", state("1", "1", "a"))
	want("without its Call-ID", state("2", "1", ""))
	want("with it", state("2", "1", "b"), "linkedid 1: a b")
	want("nothing new", state("2", "1", "b"))
	want("the same Call-ID again", state("3", "1", "b"), "linkedid 1: a b")
	want("another call", state("4", "4", "c"))
	want("a bridge", bridged("1", "x"))
	want("both in it", bridged("4", "x"), "bridge x: a c")

	// Who left the bridge is not in it with those who come later.
	want("leaves", &event{name: "BridgeLeave", from: end{id: "1"}, bridge: "x"})
	want("comes later", bridged("2", "x"), "bridge x: c b")

	// The oldest leaves: 1, so its linkedid has two channels with one Call-ID.
	want("a fifth", state("5", "1", "e"), "linkedid 1: b e")
	if len(c.byID) != 4 || c.byID["1"] != nil {
		t.Errorf("%d channels", len(c.byID))
	}
	for _, id := range []string{"2", "3", "4", "5", "5", "unknown"} {
		want("hangup", &event{name: "Hangup", from: end{id: id}})
	}
	if len(c.byID)+len(c.sets)+c.ages.Len() != 0 {
		t.Errorf("%v %v", c.byID, c.sets)
	}
}

// Requirements: 007/FR-008
func FuzzEvents(f *testing.F) {
	for _, name := range recordings {
		f.Add(recorded(f, name))
	}
	f.Add([]byte("x\n" + packet("Event: BridgeEnter", "Uniqueid: 1", "BridgeUniqueid: 1", "ChanVariable: SIPCALLID=a") + packet("Event: BridgeEnter", "Uniqueid: 2", "BridgeUniqueid: 1", "ChanVariable: SIPCALLID=b")))
	f.Fuzz(func(t *testing.T, b []byte) {
		events, err := all(t, b)
		if err == nil {
			t.Fatal("it ended without a reason")
		}
		c := newChannels(8)
		for _, e := range events {
			for _, j := range c.take(e) {
				if len(j.callIDs) < 2 || slices.Contains(j.callIDs, "") {
					t.Fatalf("%q", j)
				}
				for _, id := range j.callIDs {
					if len(id) > MaxLine {
						t.Fatalf("a Call-ID of %d bytes", len(id))
					}
				}
			}
			if len(c.byID) > 8 || c.ages.Len() != len(c.byID) {
				t.Fatal("more channels than the limit")
			}
		}
		for id := range c.byID {
			c.take(&event{name: "Hangup", from: end{id: id}})
		}
		if len(c.sets) != 0 {
			t.Fatal(fmt.Sprint("sets without channels: ", c.sets))
		}
	})
}
