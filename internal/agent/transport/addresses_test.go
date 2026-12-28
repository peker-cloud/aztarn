// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"testing"
)

type address string

func (a address) Network() string { return "ip+net" }
func (a address) String() string  { return string(a) }

// Requirements: 007/FR-015
func TestUsableAddresses(t *testing.T) {
	got := usable([]net.Addr{address("127.0.0.1/8"), address("192.0.2.50/24"), address("::1/128"), address("fe80::1/64"), address("2001:db8::50/64"), address("192.0.2.50/32"), address("not an address"), address("198.51.100.1/24")})
	want := []netip.Addr{netip.MustParseAddr("192.0.2.50"), netip.MustParseAddr("2001:db8::50"), netip.MustParseAddr("198.51.100.1")}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
	var many []net.Addr
	for i := range 200 {
		many = append(many, address(fmt.Sprintf("192.0.2.%d/24", i)))
	}
	if n := len(usable(many)); n != MaxAddresses {
		t.Errorf("%d addresses", n)
	}
	for _, a := range NodeAddresses() {
		if a.IsLoopback() || a.Zone() != "" {
			t.Errorf("%s", a)
		}
	}
}
