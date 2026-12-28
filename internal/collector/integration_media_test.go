// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/pcapio"
	"github.com/peker-cloud/aztarn/internal/replay"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// framesOf reads what a node of a golden case saw.
func framesOf(t *testing.T, name, node string) (out []synth.Frame) {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "testdata", "golden", name, "capture.pcapng"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := pcapio.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	for {
		p, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if r.Interfaces()[p.Interface].Name == node {
			out = append(out, synth.Frame{Time: p.Time, Data: bytes.Clone(p.Data)})
		}
	}
}

// Real agents and a server that copies no header: two nodes that see one leg
// each, 40 ms apart, and a caller who waited in a queue, with an agent that
// looks at streams in progress and with one that does not, as those before
// this feature.
//
// Requirements: 007/FR-001, 007/FR-011, 007/FR-015
func TestLegsLinkedByMedia(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root in a network namespace (unshare -rn)")
	}
	cfg, path := testConfig(t, "")
	cfg.Agents.ServerNames = []string{"collector.example.com"}
	var logs syncBuf
	rt, err := New(cfg, path, &logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	rt.Admin.Peer = func(net.Conn) (admin.Peer, error) { return admin.Peer{User: "root", Root: true, Group: true}, nil }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	defer func() {
		cancel()
		<-done
		if t.Failed() {
			t.Logf("collector logs:\n%s", logs.String())
		}
	}()
	<-rt.StartedC()
	addr := rt.Agents.Addr().String()

	names := []string{"side-a", "side-b", "looks", "before"}
	ifaces := []string{"azm0", "azm2", "azm4", "azm6"}
	for i, n := range names {
		peer := ifaces[i] + "p"
		sh(t, "ip", "link", "add", ifaces[i], "type", "veth", "peer", "name", peer)
		sh(t, "ip", "link", "set", ifaces[i], "up")
		sh(t, "ip", "link", "set", peer, "up")
		reply, err := admin.Query(ctx, cfg.Admin.Socket, admin.Request{Cmd: admin.CmdTokenCreate, Node: n, Address: addr})
		if err != nil {
			t.Fatal(err)
		}
		var tr admin.TokenReply
		_ = json.Unmarshal(reply, &tr)
		more := ""
		if n == "before" {
			more = "rtp:\n  in_progress:\n    enabled: false\n"
		}
		startAgent(t, addr, tr.Token, peer, more)
	}
	if !within(30*time.Second, func() bool {
		for _, n := range names {
			if st, _ := rt.Nodes.Get(n); st.Connection != nodes.Connected {
				return false
			}
		}
		return true
	}) {
		t.Fatal("agents did not enroll and connect")
	}

	sub, err := rt.Hub.Subscribe(nil, access.Everything())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	linked := map[string]time.Time{} // by the Call-ID of a leg
	go func() {
		for e := range sub.C {
			if e.Type == live.CallLinked && e.Row != nil && e.Linked.Method == "media_fingerprint" {
				mu.Lock()
				if _, ok := linked[e.Row.CallID]; !ok {
					linked[e.Row.CallID] = time.Now()
				}
				mu.Unlock()
			}
		}
	}()

	queue := framesOf(t, "legs-b2bua-queue", "node-a")
	// The same calls between other hosts, with another audio.
	other := make([]synth.Frame, len(queue))
	for i, f := range queue {
		b := bytes.Clone(f.Data)
		if isSIP(b) {
			b = bytes.ReplaceAll(b, []byte("queu@"), []byte("quex@"))
			for _, a := range []string{"192.0.2.1", "203.0.113.1", "198.51.100.2"} { // …10, …10 and …20
				b = bytes.ReplaceAll(b, []byte(a+"0"), []byte(a+"7"))
			}
		} else {
			for k := 54; k < len(b); k++ {
				b[k] ^= 0x5A
			}
		}
		b[29], b[33] = b[29]+7, b[33]+7 // the last byte of both addresses
		other[i] = synth.Frame{Time: f.Time, Data: b}
	}
	start := time.Now()
	var wg sync.WaitGroup
	for i, frames := range [][]synth.Frame{framesOf(t, "legs-b2bua-two-nodes", "node-a"), framesOf(t, "legs-b2bua-two-nodes", "node-b"), queue, other} {
		wg.Go(func() {
			sink, err := replay.NewIfaceSink(ifaces[i])
			if err != nil {
				t.Error(err)
				return
			}
			defer sink.Close()
			if i == 1 {
				time.Sleep(40 * time.Millisecond) //aztarn:allow-sleep the second node sees everything 40 ms later
			}
			if _, err := replay.Run(ctx, replay.Synthetic(frames), sink, replay.Options{Speed: 1}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	after := func(id string, answered time.Duration) {
		t.Helper()
		if !within(3*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return !linked[id].IsZero() }) {
			t.Errorf("%s: not linked", id)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		d := linked[id].Sub(start) - answered
		t.Logf("%s: linked %s after the answer", id, d.Round(time.Millisecond))
		if d > 5*time.Second {
			t.Errorf("%s: linked %s after the answer", id, d)
		}
	}
	after("in-b2b2@example.com", time.Second)
	after("in-queu@example.com", 9*time.Second)
	mu.Lock()
	defer mu.Unlock()
	if !linked["in-quex@example.com"].IsZero() {
		t.Error("an agent that does not look at streams in progress linked them")
	}
}
