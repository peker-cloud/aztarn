// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package afpacket reads packets from a TPACKET_V3 ring on one AF_PACKET
// socket per interface (spec 001 R-01): poll, block walk with kernel
// timestamps, PACKET_STATISTICS and optional promiscuous membership.
// The ring code is Linux-only.
package afpacket
