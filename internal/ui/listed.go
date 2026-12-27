// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build security

package ui

// Listed is a row of the table, for the tests of the security suite.
type Listed struct {
	Method, Path string
	File         bool
	Params, Form []string
}

// List returns the table, so that a new page is tested without naming it.
func List() (out []Listed) {
	for _, p := range table() {
		out = append(out, Listed{p.method, p.path, p.file, p.params, p.form})
	}
	return out
}
