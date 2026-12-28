// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/netpkt"
)

// Requirements: 007/FR-029
func TestAgentLoad(t *testing.T) {
	l := agentLoad{Calls: 20, CPS: 5, For: 40 * time.Second}
	src, _, _ := l.open()
	var last time.Time
	var first time.Time
	rtp := 0
	started := map[string]time.Time{} // streams
	seconds := map[int]int{}
	for {
		f, err := src.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if first.IsZero() {
			first = f.Time
		}
		if f.Time.Before(last) {
			t.Fatalf("%s after %s", f.Time, last)
		}
		last = f.Time
		p, err := netpkt.Decode(f.LinkType, f.Data)
		if err != nil {
			t.Fatal(err)
		}
		if p.UDP == nil || p.UDP.SrcPort == 5060 || p.UDP.DstPort == 5060 {
			continue
		}
		rtp++
		key := p.IP.Src.String() + p.IP.Dst.String() + string(rune(p.UDP.SrcPort)) + string(rune(p.UDP.DstPort))
		if _, ok := started[key]; !ok {
			started[key] = f.Time
			seconds[int(f.Time.Sub(first)/(10*time.Second))]++
		}
	}
	if d := last.Sub(first); d < 39*time.Second || d > 40*time.Second {
		t.Errorf("%s of traffic", d)
	}
	// About 20 calls of 2 streams with 50 packets per second, once they are all there.
	if n := rtp / 40; n < 1200 || n > 2600 {
		t.Errorf("%d packets per second", n)
	}
	for part := 1; part < 4; part++ {
		if seconds[part] < 40 {
			t.Errorf("only %d streams started in part %d", seconds[part], part)
		}
	}
}
