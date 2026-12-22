// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"
)

// The parts of the SIP flood benchmark (spec 001 SC-005) that do not need
// Linux: a SIP responder that answers every request at once, a flooder
// that sends requests from one source at a fixed rate, and a prober that
// sends test INVITEs and times the first provisional response.

// floodRequest is one scanner-like request; n makes its Call-ID unique.
func floodRequest(n uint64, to string) []byte {
	return fmt.Appendf(nil, "OPTIONS sip:%s SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.66:5070;branch=z9hG4bK-f%d\r\n"+
		"From: <sip:scan@example.net>;tag=f%d\r\nTo: <sip:%s>\r\nCall-ID: flood-%d@example.net\r\nCSeq: 1 OPTIONS\r\n"+
		"Max-Forwards: 70\r\nContent-Length: 0\r\n\r\n", to, n, n, to, n)
}

// probeInvite is one test INVITE; its Call-ID carries n.
func probeInvite(n uint64, to string) []byte {
	return fmt.Appendf(nil, "INVITE sip:%s SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.10:5062;branch=z9hG4bK-p%d\r\n"+
		"From: <sip:alice@example.com>;tag=p%d\r\nTo: <sip:%s>\r\nCall-ID: probe-%d@example.com\r\nCSeq: 1 INVITE\r\n"+
		"Max-Forwards: 70\r\nContact: <sip:alice@192.0.2.10:5062>\r\nContent-Length: 0\r\n\r\n", to, n, n, to, n)
}

// reply returns the response to a request: 100 Trying to an INVITE, 200
// OK to anything else, with the request's Via, From, To, Call-ID and CSeq.
func reply(req []byte) []byte {
	code := "200 OK"
	if bytes.HasPrefix(req, []byte("INVITE ")) {
		code = "100 Trying"
	}
	out := append(make([]byte, 0, len(req)+32), "SIP/2.0 "...)
	out = append(out, code...)
	out = append(out, "\r\n"...)
	for line := range bytes.Lines(req) {
		for _, h := range []string{"Via:", "From:", "To:", "Call-ID:", "CSeq:"} {
			if bytes.HasPrefix(line, []byte(h)) {
				out = append(out, line...)
			}
		}
	}
	return append(out, "Content-Length: 0\r\n\r\n"...)
}

// callIDNumber returns n of "Call-ID: probe-<n>@" in a response.
func callIDNumber(resp []byte) (uint64, bool) {
	_, rest, ok := bytes.Cut(resp, []byte("Call-ID: probe-"))
	if !ok {
		return 0, false
	}
	num, _, ok := bytes.Cut(rest, []byte("@"))
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(string(num), 10, 64)
	return n, err == nil
}

// respond answers every datagram on pc until ctx ends.
func respond(ctx context.Context, pc net.PacketConn) {
	go func() { <-ctx.Done(); pc.Close() }()
	buf := make([]byte, 65535)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		pc.WriteTo(reply(buf[:n]), from)
	}
}

// flood sends rate requests per second from pc to dst until ctx ends, in
// bursts every 10 ms; it returns how many it sent. Responses are read
// and discarded so the socket buffer never fills.
func flood(ctx context.Context, pc net.PacketConn, dst net.Addr, rate int) uint64 {
	go func() {
		buf := make([]byte, 2048)
		for {
			if _, _, err := pc.ReadFrom(buf); err != nil {
				return
			}
		}
	}()
	const tick = 10 * time.Millisecond
	t := time.NewTicker(tick)
	defer t.Stop()
	host := dst.String()
	var sent uint64
	start := time.Now()
	for {
		select {
		case <-ctx.Done():
			return sent
		case now := <-t.C:
			due := uint64(float64(rate) * now.Sub(start).Seconds())
			for ; sent < due; sent++ {
				pc.WriteTo(floodRequest(sent, host), dst)
			}
		}
	}
}

// probe sends rate INVITEs per second from pc to dst until ctx ends and
// returns the time to each 100 Trying, in milliseconds. A probe without
// a response within timeout counts as timeout.
func probe(ctx context.Context, pc net.PacketConn, dst net.Addr, rate int, timeout time.Duration) []float64 {
	var mu sync.Mutex
	sentAt := map[uint64]time.Time{}
	var out []float64
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for {
			n, _, err := pc.ReadFrom(buf)
			at := time.Now()
			if err != nil {
				return
			}
			if id, ok := callIDNumber(buf[:n]); ok {
				mu.Lock()
				if s, ok := sentAt[id]; ok {
					out = append(out, float64(at.Sub(s).Microseconds())/1000)
					delete(sentAt, id)
				}
				mu.Unlock()
			}
		}
	}()
	t := time.NewTicker(time.Second / time.Duration(max(rate, 1)))
	defer t.Stop()
	host := dst.String()
	for n := uint64(0); ; n++ {
		select {
		case <-ctx.Done():
			time.Sleep(timeout) // the last responses
			pc.Close()
			<-done
			mu.Lock()
			defer mu.Unlock()
			for range sentAt {
				out = append(out, float64(timeout.Milliseconds()))
			}
			return out
		case <-t.C:
			mu.Lock()
			sentAt[n] = time.Now()
			mu.Unlock()
			pc.WriteTo(probeInvite(n, host), dst)
		}
	}
}

// percentile returns the p-th percentile (0–100) of xs, nearest rank.
func percentile(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	return s[min(max(i, 0), len(s)-1)]
}

// latencyDelta is how much higher, in percent, the p95 with the agent is
// than without it (0 or less: not higher).
func latencyDelta(without, with []float64) float64 {
	a, b := percentile(without, 95), percentile(with, 95)
	if a <= 0 {
		return 0
	}
	return (b - a) / a * 100
}
