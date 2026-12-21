// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package replay

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/synth"
)

var t0 = time.Date(2026, 3, 14, 9, 26, 53, 0, time.UTC)

func udpFrame(t *testing.T, at time.Duration, src, dst string, payload []byte) synth.Frame {
	t.Helper()
	s, d := netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst)
	b, err := netpkt.Encode(&netpkt.Packet{
		LinkType: netpkt.LinkEthernet, Link: make([]byte, 14), EtherType: netpkt.EtherIPv4,
		IP:      netpkt.IP{Version: 4, Src: s.Addr(), Dst: d.Addr(), Proto: netpkt.ProtoUDP, TTL: 64},
		UDP:     &netpkt.UDP{SrcPort: s.Port(), DstPort: d.Port()},
		Payload: payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	b[12], b[13] = 0x08, 0x00
	return synth.Frame{Time: t0.Add(at), Data: b}
}

const invite = "INVITE sip:bob@biloxi.example.org SIP/2.0\r\n" +
	"Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK776asdhds\r\n" +
	"From: <sip:alice@atlanta.example.com>;tag=1928301774\r\n" +
	"To: <sip:bob@biloxi.example.org>\r\n" +
	"Call-ID: a84b4c76e66710@pc33.atlanta.example.com\r\n" +
	"CSeq: 1 INVITE\r\n" +
	"Content-Length: %d\r\n\r\n%s"

const sdpBodyText = "v=0\r\no=- 1 1 IN IP4 192.0.2.10\r\ns=-\r\nc=IN IP4 192.0.2.10\r\nt=0 0\r\nm=audio 40000 RTP/AVP 0\r\n"

func rtp(seq uint16, ssrc uint32) []byte {
	b := make([]byte, 172)
	b[0] = 0x80
	binary.BigEndian.PutUint16(b[2:], seq)
	binary.BigEndian.PutUint32(b[8:], ssrc)
	return b
}

// call is an INVITE with SDP followed by 5 RTP packets 20 ms apart from the
// announced media port, then a SIP message 1 s after the start.
func call(t *testing.T) []synth.Frame {
	frames := []synth.Frame{udpFrame(t, 0, "192.0.2.10:5060", "198.51.100.30:5060", fmt.Appendf(nil, invite, len(sdpBodyText), sdpBodyText))}
	for i := range 5 {
		frames = append(frames, udpFrame(t, time.Duration(100+20*i)*time.Millisecond, "192.0.2.10:40000", "198.51.100.30:50000", rtp(uint16(i), 0x11223344)))
	}
	return append(frames, udpFrame(t, time.Second, "198.51.100.30:5060", "192.0.2.10:5060", []byte("OPTIONS sip:x SIP/2.0\r\nCall-ID: zz\r\n\r\n")))
}

type memSink struct {
	mu     sync.Mutex
	frames []*Frame
	gate   chan struct{} // when set, each Send waits for a value
	closed bool
}

func (m *memSink) Send(f *Frame) error {
	if m.gate != nil {
		<-m.gate
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.frames = append(m.frames, f)
	return nil
}

func (m *memSink) Close() error { m.closed = true; return nil }

func (m *memSink) len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.frames)
}

// runFake runs a replay with the fake clock, moving it to each timer's
// deadline as soon as the pacer waits on it.
func runFake(t *testing.T, frames []synth.Frame, o Options) (*memSink, *Stats, *clock.Fake) {
	t.Helper()
	fake := clock.NewFake(t0.Add(time.Hour))
	o.Clock = fake
	sink := &memSink{}
	done := make(chan struct{})
	var st *Stats
	var err error
	go func() {
		defer close(done)
		st, err = Run(context.Background(), Synthetic(frames), sink, o)
	}()
	for {
		select {
		case <-done:
			if err != nil {
				t.Fatal(err)
			}
			return sink, st, fake
		default:
		}
		if at, ok := fake.Next(); ok {
			fake.AdvanceTo(at)
		} else {
			runtime.Gosched()
		}
	}
}

// Requirements: 012/FR-003
func TestPacingFollowsCaptureTimestamps(t *testing.T) {
	frames := call(t)
	for _, speed := range []float64{1, 2, 0.5} {
		sink, st, _ := runFake(t, frames, Options{Speed: speed})
		if len(sink.frames) != len(frames) || st.Packets != int64(len(frames)) {
			t.Fatalf("speed %v: sent %d of %d", speed, len(sink.frames), len(frames))
		}
		start := sink.frames[0].Due
		for i, f := range sink.frames {
			want := time.Duration(float64(frames[i].Time.Sub(t0)) / speed)
			if got := f.Due.Sub(start); got != want {
				t.Errorf("speed %v frame %d released at +%v, want +%v", speed, i, got, want)
			}
			if !bytes.Equal(f.Data, frames[i].Data) {
				t.Errorf("speed %v frame %d reordered or changed", speed, i)
			}
		}
		if st.LagP99US != 0 {
			t.Errorf("lag with the fake clock: %+v", st)
		}
	}
	// max: no timers at all.
	fake := clock.NewFake(t0)
	sink := &memSink{}
	if _, err := Run(context.Background(), Synthetic(frames), sink, Options{Speed: 0, Clock: fake}); err != nil {
		t.Fatal(err)
	}
	if len(sink.frames) != len(frames) || !sink.closed || !fake.Now().Equal(t0) {
		t.Errorf("max speed: %d frames, closed %v, clock moved to %v", len(sink.frames), sink.closed, fake.Now())
	}
	if _, err := ParseSpeed("0"); err == nil {
		t.Error("--speed 0 accepted")
	}
	if v, err := ParseSpeed("max"); err != nil || v != 0 {
		t.Error("--speed max rejected")
	}
}

func decode(t *testing.T, f *Frame) *netpkt.Packet {
	t.Helper()
	p, err := netpkt.Decode(f.LinkType, f.Data)
	if err != nil {
		t.Fatal(err)
	}
	// Encode recomputes lengths and checksums: an unchanged result means
	// they were right.
	if again, err := netpkt.Encode(p); err != nil || !bytes.Equal(again, f.Data) {
		t.Fatalf("lengths or checksums wrong after rewrite: %v", err)
	}
	return p
}

// Requirements: 012/FR-003
func TestLoopAndRateScaleMakeDistinctCalls(t *testing.T) {
	frames := call(t)
	sink, _, _ := runFake(t, frames, Options{Speed: 1, Loop: 2, RateScale: 2})
	if len(sink.frames) != 4*len(frames) {
		t.Fatalf("sent %d, want %d", len(sink.frames), 4*len(frames))
	}
	callIDs, ssrcs, ports := map[string]bool{}, map[uint32]bool{}, map[uint16]bool{}
	sdpPorts := map[string]bool{}
	for i, f := range sink.frames {
		if i > 0 && f.Time.Before(sink.frames[i-1].Time) {
			t.Fatal("frames out of order")
		}
		p := decode(t, f)
		switch {
		case bytes.HasPrefix(p.Payload, []byte("INVITE")):
			s := string(p.Payload)
			for l := range strings.Lines(s) {
				switch {
				case strings.HasPrefix(l, "Call-ID:"):
					callIDs[l] = true
				case strings.HasPrefix(l, "m=audio"):
					sdpPorts[l] = true
				case strings.HasPrefix(l, "Content-Length:"):
					_, body, _ := strings.Cut(s, "\r\n\r\n")
					if strings.TrimSpace(l) != fmt.Sprintf("Content-Length: %d", len(body)) {
						t.Errorf("variant %d: %q for a %d-byte body", f.Variant, l, len(body))
					}
				}
			}
			if f.Variant > 0 && !strings.Contains(s, fmt.Sprintf("tag=v%d", f.Variant)) || f.Variant > 0 && !strings.Contains(s, fmt.Sprintf("z9hG4bKv%d", f.Variant)) {
				t.Errorf("variant %d: tag or branch unchanged", f.Variant)
			}
		case len(p.Payload) == 172:
			ssrcs[binary.BigEndian.Uint32(p.Payload[8:])] = true
			ports[p.UDP.SrcPort] = true
			if p.UDP.SrcPort%2 != 0 {
				t.Errorf("RTP port %d lost its parity", p.UDP.SrcPort)
			}
		}
	}
	if len(callIDs) != 4 || len(ssrcs) != 4 || len(ports) != 4 || len(sdpPorts) != 4 {
		t.Errorf("distinct Call-IDs %d, SSRCs %d, RTP ports %d, SDP ports %d (want 4 each)", len(callIDs), len(ssrcs), len(ports), len(sdpPorts))
	}
	for l := range sdpPorts {
		var port uint16
		fmt.Sscanf(l, "m=audio %d", &port)
		if !ports[port] {
			t.Errorf("SDP %q has no RTP from that port", strings.TrimSpace(l))
		}
	}
}

// Requirements: 012/FR-003
func TestBoundedQueueAppliesBackPressure(t *testing.T) {
	frames := call(t)
	sink := &memSink{gate: make(chan struct{})}
	released := make(chan struct{}, 100)
	done := make(chan error, 1)
	src := Synthetic(frames)
	counting := func() (Source, io.Closer, error) {
		s, c, err := src()
		return &countSource{Source: s, n: released}, c, err
	}
	go func() {
		_, err := Run(context.Background(), counting, sink, Options{Speed: 0, Queue: 2})
		done <- err
	}()
	// The span pass reads every frame once. Then the pacer reads one frame
	// ahead of the one it sends: the sink holds one, the queue two, and the
	// pacer waits with a fourth while it has read a fifth.
	want := len(frames) + 5
	deadline := time.After(10 * time.Second)
	for len(released) < want {
		select {
		case <-deadline:
			t.Fatalf("pacer read only %d frames", len(released))
		default:
			runtime.Gosched()
		}
	}
	for range 1000 {
		runtime.Gosched()
	}
	if n := len(released); n != want {
		t.Errorf("pacer read %d frames while the sink was blocked (queue 2), want %d", n, want)
	}
	close(sink.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if sink.len() != len(frames) {
		t.Errorf("sent %d of %d", sink.len(), len(frames))
	}
}

type countSource struct {
	Source
	n chan struct{}
}

func (c *countSource) Next() (*Frame, error) {
	f, err := c.Source.Next()
	if err == nil {
		c.n <- struct{}{}
	}
	return f, err
}

// Requirements: 012/FR-003
func TestAgentSinkIsUnavailableUntil001(t *testing.T) {
	if _, err := NewAgentSink("192.0.2.1:9443"); !errcode.Is(err, errcode.ReplaySinkUnavailable) {
		t.Errorf("got %v", err)
	}
}

// Requirements: 012/FR-003
func TestCancelStopsPacing(t *testing.T) {
	fake := clock.NewFake(t0)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := Run(ctx, Synthetic(call(t)), &memSink{}, Options{Speed: 1, Clock: fake})
		done <- err
	}()
	for fake.Pending() == 0 {
		runtime.Gosched()
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Errorf("got %v", err)
	}
}
