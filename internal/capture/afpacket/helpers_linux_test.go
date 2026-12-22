// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package afpacket

import (
	"context"
	"net"
	"os"
	"os/exec"
	"regexp"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/peker-cloud/aztarn/internal/capture"
)

// These tests need CAP_NET_RAW and CAP_NET_ADMIN in their network
// namespace, for example `unshare -rn ./afpacket.test -test.v`.
func needNamespace(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root in a network namespace (unshare -rn)")
	}
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("needs the ip command")
	}
}

func ip(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
		t.Fatalf("ip %v: %v: %s", args, err, out)
	}
}

func veth(t *testing.T, a, b string) {
	t.Helper()
	ip(t, "link", "add", a, "type", "veth", "peer", "name", b)
	ip(t, "link", "set", a, "up")
	ip(t, "link", "set", b, "up")
}

// sendFrame writes one Ethernet frame on iface through a raw socket.
func sendFrame(t *testing.T, iface string, payload byte) {
	t.Helper()
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	frame := make([]byte, 60)
	copy(frame, []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x02, 0, 0, 0, 0, 1, 0x88, 0xb5})
	frame[14] = payload
	sa := &unix.SockaddrLinklayer{Ifindex: ifc.Index, Halen: 6, Addr: [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}}
	if err := unix.Sendto(fd, frame, 0, sa); err != nil {
		t.Fatal(err)
	}
}

// waitPacket reads blocks until a frame with the payload marker arrives.
func waitPacket(t *testing.T, src capture.Source, marker byte, timeout time.Duration) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var p capture.Packet
	for ctx.Err() == nil {
		b, err := src.Wait(ctx)
		if err != nil {
			return false
		}
		if b == nil {
			continue
		}
		found := false
		for b.Next(&p) {
			if len(p.Data) > 14 && p.Data[12] == 0x88 && p.Data[13] == 0xb5 && p.Data[14] == marker {
				found = p.TS > 0 && p.WireLen >= 60
			}
		}
		b.Release()
		if found {
			return true
		}
	}
	return false
}

// promisc reports whether the interface's promiscuity count is above
// zero. Packet socket membership raises the count but not the flags that
// SIOCGIFFLAGS returns, so the count is read from `ip -d link`.
func promisc(t *testing.T, iface string) bool {
	t.Helper()
	out, err := exec.Command("ip", "-d", "link", "show", iface).CombinedOutput()
	if err != nil {
		t.Fatalf("ip link show: %v: %s", err, out)
	}
	m := regexp.MustCompile(`promiscuity (\d+)`).FindSubmatch(out)
	if m == nil {
		t.Fatalf("no promiscuity in %s", out)
	}
	return string(m[1]) != "0"
}
