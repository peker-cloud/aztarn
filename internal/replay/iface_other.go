// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux

package replay

import "github.com/peker-cloud/aztarn/internal/errcode"

// NewIfaceSink is only available on Linux (AF_PACKET).
func NewIfaceSink(name string) (Sink, error) {
	return nil, errcode.New(errcode.ReplaySinkUnavailable, "--iface "+name)
}
