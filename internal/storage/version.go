// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import "runtime/debug"

// BinaryVersion identifies the program in the history of migrations. The
// release version is set by the linker in internal/cli, which imports this
// package, so SetBinaryVersion passes it here.
func BinaryVersion() string {
	if version != "" {
		return version
	}
	if b, ok := debug.ReadBuildInfo(); ok {
		return b.Main.Version
	}
	return "unknown"
}

var version string

// SetBinaryVersion sets the version recorded with each migration.
func SetBinaryVersion(v string) { version = v }
