// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux

package admin

import (
	"net"
	"os"
)

// Listen creates the admin socket. Outside Linux it serves tests only:
// peers have no credentials and root-only actions are refused (R-16).
func Listen(path, _ string) (net.Listener, error) {
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket != 0 {
		os.Remove(path)
	}
	return net.Listen("unix", path)
}

func peerOf(net.Conn) (Peer, error) { return Peer{User: "unknown", Group: true}, nil }
