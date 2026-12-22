// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux

package procself

// Read is unknown off Linux.
func Read() (Usage, bool) { return Usage{}, false }
