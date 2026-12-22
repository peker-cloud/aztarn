// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package afpacket

import (
	"golang.org/x/sys/unix"

	"github.com/peker-cloud/aztarn/internal/capture"
)

// Stats reads PACKET_STATISTICS, which the kernel resets on every read,
// and returns the totals since the ring was opened. The caller reads it
// once per second.
func (r *Ring) Stats() capture.Stats {
	r.statsMu.Lock()
	defer r.statsMu.Unlock()
	if r.fd >= 0 {
		if st, err := unix.GetsockoptTpacketStatsV3(r.fd, unix.SOL_PACKET, unix.PACKET_STATISTICS); err == nil {
			// tp_packets includes the drops.
			r.stats.Packets += uint64(st.Packets)
			r.stats.KernelDrops += uint64(st.Drops)
			r.stats.Freezes += uint64(st.Freeze_q_cnt)
		}
	}
	return r.stats
}
