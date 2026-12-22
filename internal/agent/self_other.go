// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux

package agent

// readSelf is unknown off Linux; the agent runs only on Linux.
func readSelf() (Usage, bool) { return Usage{}, false }
