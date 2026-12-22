// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package replay sends captures or synthetic traffic to a sink at the pace
// of their timestamps (spec 012 FR-003, R-10). Pacing goes through
// internal/clock, so tests with the fake clock are exact; packets are never
// reordered; a bounded queue between the pacer and the sink applies
// back-pressure instead of buffering without limit.
package replay

import (
	"bytes"
	"container/heap"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// Frame is one link-layer frame with its capture time.
type Frame struct {
	Time     time.Time // capture time, shifted for loop iterations and copies
	LinkType uint16
	Data     []byte
	Due      time.Time // when the pacer released it (clock time)
	Variant  int       // 0 for the original, n for the n-th loop/copy
}

// Source yields frames in capture order; Next returns io.EOF at the end.
type Source interface {
	Next() (*Frame, error)
}

// Opener opens a new, independent pass over the input (one per loop
// iteration and copy).
type Opener func() (Source, io.Closer, error)

// Sink receives frames.
type Sink interface {
	Send(f *Frame) error
	Close() error
}

type pcapSource struct{ r *pcapio.Reader }

func (s pcapSource) Next() (*Frame, error) {
	p, err := s.r.Next()
	if err != nil {
		return nil, err
	}
	return &Frame{Time: p.Time, LinkType: s.r.Interfaces()[p.Interface].LinkType, Data: bytes.Clone(p.Data)}, nil
}

// PcapFile opens a pcap or pcapng file for streaming reads. A file that
// does not parse gives AZ-2110.
func PcapFile(path string) Opener {
	return func() (Source, io.Closer, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, errcode.Wrap(errcode.InputUnparseable, err, path)
		}
		r, err := pcapio.NewReader(f)
		if err != nil {
			f.Close()
			return nil, nil, errcode.Wrap(errcode.InputUnparseable, err, path)
		}
		return pcapSource{r}, f, nil
	}
}

type sliceSource struct {
	frames []synth.Frame
	i      int
}

func (s *sliceSource) Next() (*Frame, error) {
	if s.i >= len(s.frames) {
		return nil, io.EOF
	}
	f := s.frames[s.i]
	s.i++
	return &Frame{Time: f.Time, LinkType: netpkt.LinkEthernet, Data: f.Data}, nil
}

// Synthetic replays generated frames.
func Synthetic(frames []synth.Frame) Opener {
	return func() (Source, io.Closer, error) { return &sliceSource{frames: frames}, io.NopCloser(nil), nil }
}

// Options control pacing and multiplication.
type Options struct {
	Speed     float64 // factor relative to capture time; 0 means max (no pacing)
	Loop      int     // iterations, one after another
	RateScale int     // shifted copies overlapping each iteration
	Queue     int     // bounded send queue
	Clock     clock.Clock
}

// ParseSpeed parses --speed: a positive factor or "max".
func ParseSpeed(s string) (float64, error) {
	if s == "max" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("--speed must be a positive number or max, not %q", s)
	}
	return v, nil
}

// Stats is the --stats output.
type Stats struct {
	Packets  int64 `yaml:"packets"`
	Bytes    int64 `yaml:"bytes"`
	LagP50US int64 `yaml:"lag_p50_us"`
	LagP99US int64 `yaml:"lag_p99_us"`
}

// lagSamples keeps at most 65536 pacing lags, keeping every k-th one when
// it fills up, so memory stays bounded on long replays.
type lagSamples struct {
	v    []int64
	step int
	n    int
}

func (l *lagSamples) add(d time.Duration) {
	if l.step == 0 {
		l.step = 1
	}
	l.n++
	if l.n%l.step != 0 {
		return
	}
	l.v = append(l.v, int64(d/time.Microsecond))
	if len(l.v) == 1<<16 {
		for i := 0; i < len(l.v)/2; i++ {
			l.v[i] = l.v[2*i]
		}
		l.v = l.v[:len(l.v)/2]
		l.step *= 2
	}
}

func (l *lagSamples) quantile(q float64) int64 {
	if len(l.v) == 0 {
		return 0
	}
	s := slices.Clone(l.v)
	slices.Sort(s)
	return s[min(int(q*float64(len(s))), len(s)-1)]
}

// span returns the first and last timestamps of the input.
func span(open Opener) (first, last time.Time, err error) {
	src, c, err := open()
	if err != nil {
		return first, last, err
	}
	defer c.Close()
	for {
		f, err := src.Next()
		if errors.Is(err, io.EOF) {
			return first, last, nil
		}
		if err != nil {
			return first, last, errcode.Wrap(errcode.InputUnparseable, err, "input")
		}
		if first.IsZero() {
			first = f.Time
		}
		last = f.Time
	}
}

type stream struct {
	src    Source
	head   *Frame
	offset time.Duration
	v      int
	order  int
}

type streamHeap []*stream

func (h streamHeap) Len() int { return len(h) }
func (h streamHeap) Less(i, j int) bool {
	ti, tj := h[i].head.Time.Add(h[i].offset), h[j].head.Time.Add(h[j].offset)
	if ti.Equal(tj) {
		return h[i].order < h[j].order
	}
	return ti.Before(tj)
}
func (h streamHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *streamHeap) Push(x any)   { *h = append(*h, x.(*stream)) }
func (h *streamHeap) Pop() any {
	old := *h
	s := old[len(old)-1]
	*h = old[:len(old)-1]
	return s
}

// Run replays the input to the sink.
func Run(ctx context.Context, open Opener, sink Sink, o Options) (*Stats, error) {
	o.Loop, o.RateScale, o.Queue = max(o.Loop, 1), max(o.RateScale, 1), max(o.Queue, 1)
	if o.Clock == nil {
		o.Clock = clock.Real()
	}
	first, last, err := span(open)
	if err != nil {
		return nil, err
	}
	dur := last.Sub(first)
	// Copies start dur/RateScale apart; the next loop iteration starts after
	// the last copy of this one ends, so frames never go out of order.
	stagger := dur / time.Duration(o.RateScale)
	period := dur + time.Duration(o.RateScale-1)*stagger + time.Millisecond

	q := make(chan *Frame, o.Queue)
	errc := make(chan error, 1)
	done := make(chan struct{})
	stats := &Stats{}
	go func() {
		defer close(done)
		for f := range q {
			if err := sink.Send(f); err != nil {
				errc <- err
				for range q { // let the pacer finish
				}
				return
			}
			stats.Packets++
			stats.Bytes += int64(len(f.Data))
		}
	}()

	lags := &lagSamples{}
	start := o.Clock.Now()
	media := map[netip.AddrPort]bool{}
	var runErr error
pace:
	for i := range o.Loop {
		h := &streamHeap{}
		var closers []io.Closer
		for c := range o.RateScale {
			src, cl, err := open()
			if err != nil {
				runErr = err
				break pace
			}
			closers = append(closers, cl)
			s := &stream{src: src, offset: time.Duration(i)*period + time.Duration(c)*stagger, v: i*o.RateScale + c, order: c}
			if s.head, err = src.Next(); err == nil {
				heap.Push(h, s)
			} else if !errors.Is(err, io.EOF) {
				runErr = errcode.Wrap(errcode.InputUnparseable, err, "input")
				break pace
			}
		}
		for h.Len() > 0 {
			s := (*h)[0]
			f := s.head
			f.Time = f.Time.Add(s.offset)
			f.Variant = s.v
			if s.v > 0 {
				rewriteVariant(f, s.v, media)
			} else {
				learnMedia(f, media)
			}
			next, err := s.src.Next()
			switch {
			case err == nil:
				s.head = next
				heap.Fix(h, 0)
			case errors.Is(err, io.EOF):
				heap.Pop(h)
			default:
				runErr = errcode.Wrap(errcode.InputUnparseable, err, "input")
				break pace
			}
			if o.Speed > 0 {
				target := start.Add(time.Duration(float64(f.Time.Sub(first)) / o.Speed))
				if now := o.Clock.Now(); now.Before(target) {
					t := o.Clock.NewTimer(target.Sub(now))
					select {
					case <-t.C():
					case <-ctx.Done():
						t.Stop()
						runErr = ctx.Err()
						break pace
					}
				}
				lags.add(o.Clock.Now().Sub(target))
			}
			f.Due = o.Clock.Now()
			select {
			case q <- f: // blocks when the sink is slow: back-pressure
			case err := <-errc:
				runErr = err
				break pace
			case <-ctx.Done():
				runErr = ctx.Err()
				break pace
			}
		}
		for _, c := range closers {
			c.Close()
		}
	}
	close(q)
	<-done
	if runErr == nil {
		select {
		case runErr = <-errc:
		default:
		}
	}
	if err := sink.Close(); runErr == nil && err != nil {
		runErr = err
	}
	stats.LagP50US, stats.LagP99US = lags.quantile(0.50), lags.quantile(0.99)
	return stats, runErr
}

// learnMedia records the RTP endpoints announced in SDP, so that loop
// iterations and copies can move their ports and SSRCs.
func learnMedia(f *Frame, media map[netip.AddrPort]bool) {
	p, err := netpkt.Decode(f.LinkType, f.Data)
	if err != nil || p.UDP == nil {
		return
	}
	body := sdpBody(p.Payload)
	if body == nil {
		return
	}
	var addr netip.Addr
	for line := range strings.Lines(string(body)) {
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "c=IN IP"):
			if fs := strings.Fields(line); len(fs) >= 3 {
				addr, _ = netip.ParseAddr(strings.SplitN(fs[2], "/", 2)[0])
			}
		case strings.HasPrefix(line, "m="):
			if fs := strings.Fields(line); len(fs) >= 2 && addr.IsValid() {
				if port, err := strconv.Atoi(fs[1]); err == nil && port > 0 && port < 65535 {
					media[netip.AddrPortFrom(addr, uint16(port))] = true
					media[netip.AddrPortFrom(addr, uint16(port+1))] = true
				}
			}
		}
	}
}

func sdpBody(sip []byte) []byte {
	if !bytes.Contains(sip, []byte(" SIP/2.0")) {
		return nil
	}
	_, body, ok := bytes.Cut(sip, []byte("\r\n\r\n"))
	if !ok || !bytes.HasPrefix(body, []byte("v=0")) {
		return nil
	}
	return body
}

// shiftPort moves a media port for variant v, keeping its parity (RTP even,
// RTCP odd) and staying in 1024–65535.
func shiftPort(p uint16, v int) uint16 {
	const lo, span = 1024, 65536 - 1024
	if p < lo {
		return p
	}
	return uint16(lo + (int(p)-lo+2*v*1009)%span)
}

// rewriteVariant makes the calls of a loop iteration or copy distinct:
// Call-IDs, tags and branches get a variant prefix, SDP media ports and the
// matching RTP/RTCP ports move, and SSRCs change. TCP frames are sent
// unchanged (their sequence numbers would no longer match).
func rewriteVariant(f *Frame, v int, media map[netip.AddrPort]bool) {
	p, err := netpkt.Decode(f.LinkType, f.Data)
	if err != nil || p.UDP == nil {
		return
	}
	src := netip.AddrPortFrom(p.IP.Src, p.UDP.SrcPort)
	dst := netip.AddrPortFrom(p.IP.Dst, p.UDP.DstPort)
	switch {
	case bytes.Contains(firstLine(p.Payload), []byte("SIP/2.0")):
		learnMedia(f, media)
		p.Payload = variantSIP(p.Payload, v)
	case media[src] || media[dst]:
		if media[src] {
			p.UDP.SrcPort = shiftPort(p.UDP.SrcPort, v)
		}
		if media[dst] {
			p.UDP.DstPort = shiftPort(p.UDP.DstPort, v)
		}
		pl := bytes.Clone(p.Payload)
		if len(pl) >= 12 && pl[0]>>6 == 2 {
			off := 8 // RTP SSRC
			if pl[1] >= 200 && pl[1] <= 207 {
				off = 4 // RTCP sender SSRC
			}
			binary.BigEndian.PutUint32(pl[off:], binary.BigEndian.Uint32(pl[off:])^uint32(v)*0x9e3779b1)
		}
		p.Payload = pl
	default:
		return
	}
	if b, err := netpkt.Encode(p); err == nil {
		f.Data = b
	}
}

func firstLine(b []byte) []byte {
	line, _, _ := bytes.Cut(b, []byte("\r\n"))
	return line
}

func variantSIP(msg []byte, v int) []byte {
	head, body, hasBody := bytes.Cut(msg, []byte("\r\n\r\n"))
	tag := "v" + strconv.Itoa(v)
	lines := strings.Split(string(head), "\r\n")
	for i, l := range lines {
		name, val, ok := strings.Cut(l, ":")
		if !ok || i == 0 {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "call-id", "i":
			lines[i] = name + ": " + tag + "-" + strings.TrimSpace(val)
		default:
			l = strings.ReplaceAll(l, ";tag=", ";tag="+tag)
			lines[i] = strings.ReplaceAll(l, "branch=z9hG4bK", "branch=z9hG4bK"+tag)
		}
	}
	if hasBody && bytes.HasPrefix(body, []byte("v=0")) {
		bl := strings.Split(string(body), "\r\n")
		for i, l := range bl {
			if fs := strings.Fields(l); strings.HasPrefix(l, "m=") && len(fs) >= 2 {
				if port, err := strconv.Atoi(fs[1]); err == nil && port > 0 && port < 65536 {
					fs[1] = strconv.Itoa(int(shiftPort(uint16(port), v)))
					bl[i] = strings.Join(fs, " ")
				}
			}
		}
		body = []byte(strings.Join(bl, "\r\n"))
	}
	for i, l := range lines {
		name, _, ok := strings.Cut(l, ":")
		if ok && i > 0 && (strings.EqualFold(strings.TrimSpace(name), "content-length") || strings.EqualFold(strings.TrimSpace(name), "l")) {
			lines[i] = name + ": " + strconv.Itoa(len(body))
		}
	}
	out := strings.Join(lines, "\r\n") + "\r\n\r\n"
	return append([]byte(out), body...)
}

// agentSink is the --agent placeholder until feature 001 provides the
// agent pipeline (exit 6).
func NewAgentSink(target string) (Sink, error) {
	return nil, errcode.New(errcode.ReplaySinkUnavailable, "--agent "+target)
}
