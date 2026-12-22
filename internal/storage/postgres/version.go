// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import "runtime/debug"

// binaryVersion identifies the program in ops.schema_version. The release
// version is set by the linker in internal/cli, which imports this
// package, so SetBinaryVersion passes it here.
func binaryVersion() string {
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
