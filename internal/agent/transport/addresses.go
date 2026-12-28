// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"net"
	"net/netip"
	"slices"
)

// MaxAddresses is how many addresses of its interfaces a node sends.
const MaxAddresses = 64

// NodeAddresses returns the addresses of the interfaces of this node, by
// which the collector knows that audio enters by one and leaves by another
// of the same host. Those that only this node can use are left out.
func NodeAddresses() []netip.Addr {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return nil // legs are then compared by equal addresses only
	}
	return usable(list)
}

func usable(list []net.Addr) (out []netip.Addr) {
	for _, x := range list {
		p, err := netip.ParsePrefix(x.String())
		if err != nil {
			continue
		}
		a := p.Addr().Unmap().WithZone("")
		if a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() || a.IsLinkLocalUnicast() || slices.Contains(out, a) {
			continue
		}
		if out = append(out, a); len(out) == MaxAddresses {
			break
		}
	}
	return out
}
