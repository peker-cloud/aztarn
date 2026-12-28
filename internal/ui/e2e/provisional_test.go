// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const (
	callerMedia = "192.0.2.10:40000"
	calleeMedia = "198.51.100.20:50000"
)

// talking answers a call, whose media only goes from the caller until stop is
// called.
func talking(t *testing.T, r *webrig.Rig, id string) (uuid string, answered time.Time, stop func()) {
	t.Helper()
	sdp := func(media string) string {
		ip, port, _ := strings.Cut(media, ":")
		return fmt.Sprintf("v=0\r\no=- 1 1 IN IP4 %[1]s\r\ns=-\r\nc=IN IP4 %[1]s\r\nt=0 0\r\nm=audio %[2]s RTP/AVP 0\r\na=sendrecv\r\n", ip, port)
	}
	at := r.Clock.Now()
	answered = at.Add(100 * time.Millisecond)
	kind := []string{"Content-Type: application/sdp"}
	r.Play(
		webrig.Message{At: at, First: "INVITE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE", More: kind, Body: sdp(callerMedia)},
		webrig.Message{At: answered, First: "SIP/2.0 200 OK", CallID: id, CSeq: "1 INVITE", Src: webrig.Bob, Dst: webrig.Alice, More: kind, Body: sdp(calleeMedia)},
		webrig.Message{At: answered.Add(20 * time.Millisecond), First: "ACK sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 ACK"},
	)
	uuid = r.Live(id, 3)
	done, left := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(left)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				long := r.Clock.Now().Sub(answered)
				r.PlayMedia(webrig.Media{Node: "node-a", CallID: id, Src: callerMedia, Dst: calleeMedia, At: answered, For: long, SSRC: 0xABCD, Packets: uint64(50*long.Seconds()) + 1})
			}
		}
	}()
	stop = sync.OnceFunc(func() {
		close(done)
		<-left
	})
	t.Cleanup(stop) // before the collector stops, also when the test fails
	return uuid, answered, stop
}

// Scenario 9 of the quickstart: a finding is on the screen while the call
// goes on, and that of the close takes its place.
//
// Requirements: 006/FR-026, 006/FR-034, 005/FR-010
func TestFindingsSoFar(t *testing.T) {
	r := quick(t)
	const id = "one-way@example.com"
	uuid, answered, stop := talking(t, r, id)
	list := watching(t, r, browser.Options{Lang: "en"})
	person := func(name string, o browser.Options) *browser.Page {
		_, secret := r.Token(name, nil)
		p := browser.Open(t, o)
		p.Go(r.URL + "/search")
		signIn(p, secret)
		at(t, p, r.URL+"/search")
		return p
	}
	one := person("second", browser.Options{Lang: "es", Dark: true, Height: 1300})
	// Not with open, which moves the clock: a step of the media without
	// packets begins the minimum duration again.
	one.Go(r.URL + "/calls/" + uuid)
	one.Until(drawn)
	if got := one.Text("#diagnostics"); !strings.Contains(got, "Sin hallazgos hasta ahora") {
		t.Errorf("before the minimum duration: %q", got)
	}
	browser.Accessible(t, one)

	list.Until(row(uuid) + `.cells[9].textContent.includes("One-way media")`)
	took := r.Clock.Now().Sub(answered)
	t.Logf("on the screen %.1f s after the answer", took.Seconds())
	if took < 10*time.Second || took > 16*time.Second { // the minimum duration, and a look every 2 s
		t.Errorf("on the screen after %v", took)
	}
	if got := browser.Eval[string](list, row(uuid)+`.cells[9].textContent`); !strings.HasPrefix(got, "▲ Warning One-way media since ") {
		t.Errorf("the row says %q", got)
	}
	browser.Accessible(t, list)
	shot(list, "live-so-far")
	one.Until(`document.querySelector('#findings [data-rule="media.one-way"]') !== null`)
	if got := one.Text("#findings"); !strings.Contains(got, "Media unidireccional") || !strings.Contains(got, "Hasta ahora, desde") || !strings.Contains(got, "(predeterminado)") {
		t.Errorf("the open call says %q", got)
	}
	browser.Accessible(t, one)
	shot(one, "call-so-far")
	for name, p := range map[string]*browser.Page{"live": list, "call": one} {
		if n := browser.Eval[int](p, colored); n != 0 {
			t.Errorf("%s: %d colors for thresholds that nobody set", name, n)
		}
	}
	// The server writes the same as the script.
	again := person("third", browser.Options{Lang: "es"})
	open(again, r, uuid)
	if a, b := one.Text("#findings h3"), again.Text("#findings h3"); a != b {
		t.Errorf("the script says %q, and the server %q", a, b)
	}
	list.Go(r.URL + "/live?q=" + "finding%3Amedia.one-way")
	list.Until(connected)
	list.Until(rowsNow + `.join() === "` + uuid + `"`)

	stop()
	r.Play(
		webrig.Message{At: r.Clock.Now(), First: "BYE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "2 BYE"},
		webrig.Message{At: r.Clock.Now().Add(10 * time.Millisecond), First: "SIP/2.0 200 OK", CallID: id, CSeq: "2 BYE", Src: webrig.Bob, Dst: webrig.Alice},
	)
	one.Until(`document.getElementById("live-rules").textContent.startsWith("La llamada terminó")`)
	if got := one.Text("#findings"); strings.Contains(got, "Hasta ahora") || !strings.Contains(got, "Media unidireccional") {
		t.Errorf("at the end it says %q", got)
	}
	browser.Accessible(t, one)
	shot(one, "call-so-far-ended")
}
