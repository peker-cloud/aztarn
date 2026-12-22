// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package capture defines PacketSource, the seam between packet sources (the
// AF_PACKET ring on Linux, pcapng files in tests and golden stages) and
// the agent pipeline (spec 001 R-01, R-04).
package capture
