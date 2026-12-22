// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package afpacket

import (
	"net"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 001/FR-001, 001/FR-003
func TestRingCaptureAndInterfaceLifecycle(t *testing.T) {
	needNamespace(t)
	veth(t, "az0", "az1")
	src := NewReopening(Options{Iface: "az1", Blocks: 4, BlockBytes: 1 << 16})
	defer src.Close()

	// Open and capture.
	src.Wait(t.Context())
	sendFrame(t, "az0", 1)
	if !waitPacket(t, src, 1, 3*time.Second) {
		t.Fatal("frame not captured")
	}
	first, _ := net.InterfaceByName("az1")

	// Delete the interface under the running reader: down with AZ-1002.
	ip(t, "link", "del", "az0")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, _ := src.Wait(t.Context()); b != nil {
			b.Release()
		}
		if down, err := src.Down(); down {
			if !errcode.Is(err, errcode.AgentInterfaceDown) {
				t.Fatalf("down without AZ-1002: %v", err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reader did not report down")
		}
	}

	// Recreate it: the reader re-opens on the new index and captures again.
	veth(t, "az0", "az1")
	second, _ := net.InterfaceByName("az1")
	if second.Index == first.Index {
		t.Log("the kernel reused the interface index")
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		if b, _ := src.Wait(t.Context()); b != nil {
			b.Release()
		}
		if down, _ := src.Down(); !down {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reader did not re-open")
		}
	}
	sendFrame(t, "az0", 2)
	if !waitPacket(t, src, 2, 3*time.Second) || src.Reopened.Load() != 1 {
		t.Fatalf("no capture after re-open (reopened %d)", src.Reopened.Load())
	}
	if st := src.Stats(); st.Packets == 0 {
		t.Errorf("stats %+v", st)
	}
}
