// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package afpacket

import "testing"

// Requirements: 001/FR-004
func TestPromiscuousOnlyWhenConfigured(t *testing.T) {
	needNamespace(t)
	veth(t, "azp0", "azp1")
	r, err := Open(Options{Iface: "azp1", Blocks: 2, BlockBytes: 1 << 16})
	if err != nil {
		t.Fatal(err)
	}
	if promisc(t, "azp1") {
		t.Error("promiscuous without capture.promiscuous")
	}
	r.Close()
	r, err = Open(Options{Iface: "azp1", Blocks: 2, BlockBytes: 1 << 16, Promiscuous: true})
	if err != nil {
		t.Fatal(err)
	}
	if !promisc(t, "azp1") {
		t.Error("membership not added with capture.promiscuous")
	}
	r.Close()
	if promisc(t, "azp1") {
		t.Error("membership kept after close")
	}
}
