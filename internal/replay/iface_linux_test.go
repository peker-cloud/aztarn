// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration && linux

package replay

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/synth"
	"github.com/peker-cloud/aztarn/internal/testkit/netns"
)

// TestIfaceSinkSendsOnLoopback replays UDP datagrams addressed to
// 127.0.0.1 on lo inside a private network namespace and receives them
// with an ordinary UDP socket.
//
// Requirements: 012/FR-003
func TestIfaceSinkSendsOnLoopback(t *testing.T) {
	if !netns.Run(t) {
		return
	}
	// The kernel drops frames with a loopback source that come in through a
	// packet socket, unless the interface allows them.
	for name, v := range map[string]string{"all/rp_filter": "0", "lo/rp_filter": "0", "lo/accept_local": "1", "lo/route_localnet": "1"} {
		if err := os.WriteFile("/proc/sys/net/ipv4/conf/"+name, []byte(v), 0); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	port := conn.LocalAddr().(*net.UDPAddr).Port
	var frames []synth.Frame
	for i := range 3 {
		f := udpFrame(t, time.Duration(i)*10*time.Millisecond, "127.0.0.1:40000", "127.0.0.1:"+strconv.Itoa(port), []byte("OPTIONS sip:x SIP/2.0\r\n\r\n"))
		frames = append(frames, f)
	}
	sink, err := NewIfaceSink("lo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), Synthetic(frames), sink, Options{Speed: 0}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2048)
	for i := range frames {
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, _, err := conn.ReadFrom(buf)
		if err != nil {
			t.Fatalf("datagram %d: %v", i, err)
		}
		p, _ := netpkt.Decode(netpkt.LinkEthernet, frames[i].Data)
		if string(buf[:n]) != string(p.Payload) {
			t.Fatalf("datagram %d: %q", i, buf[:n])
		}
	}
	if _, err := NewIfaceSink("nonexistent0"); err == nil {
		t.Error("unknown interface accepted")
	}
}
