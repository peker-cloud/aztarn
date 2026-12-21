// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package replay

import (
	"net"

	"golang.org/x/sys/unix"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/netpkt"
)

func htons(v uint16) uint16 { return v<<8 | v>>8 }

type ifaceSink struct {
	fd   int
	addr *unix.SockaddrLinklayer
	name string
}

// NewIfaceSink opens an AF_PACKET socket on the interface (--iface). It
// needs CAP_NET_RAW, which a user namespace grants for its own network
// namespace.
func NewIfaceSink(name string) (Sink, error) {
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return nil, errcode.Wrap(errcode.ReplaySinkConnect, err, "--iface "+name)
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, int(htons(unix.ETH_P_ALL)))
	if err != nil {
		return nil, errcode.Wrap(errcode.ReplaySinkConnect, err, "--iface "+name)
	}
	return &ifaceSink{fd: fd, name: name, addr: &unix.SockaddrLinklayer{Ifindex: ifi.Index, Protocol: htons(unix.ETH_P_ALL)}}, nil
}

// Send writes the frame as Ethernet. Other link types (Linux SLL, raw IP)
// get an Ethernet header with zero addresses.
func (s *ifaceSink) Send(f *Frame) error {
	frame := f.Data
	if f.LinkType != netpkt.LinkEthernet {
		p, err := netpkt.Decode(f.LinkType, f.Data)
		if err != nil {
			return nil
		}
		et := netpkt.EtherIPv4
		if p.IP.Version == 6 {
			et = netpkt.EtherIPv6
		}
		frame = make([]byte, 14, 14+len(f.Data)-len(p.Link))
		frame[12], frame[13] = byte(et>>8), byte(et)
		frame = append(frame, f.Data[len(p.Link):]...)
	}
	if err := unix.Sendto(s.fd, frame, 0, s.addr); err != nil {
		return errcode.Wrap(errcode.ReplaySinkRejected, err, "--iface "+s.name)
	}
	return nil
}

func (s *ifaceSink) Close() error { return unix.Close(s.fd) }
