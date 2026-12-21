// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import "github.com/peker-cloud/aztarn/tools/protogen/gen"

// The proto sub-check (001 T002) fails when the committed .pb.go files
// differ from a fresh `make proto`.
func init() {
	register(Check{Name: "proto", Run: func(c *Ctx) Result {
		lines, err := gen.Drift(c.Root)
		if err != nil {
			return Result{Lines: []string{err.Error()}}
		}
		return Result{OK: len(lines) == 0, Lines: lines}
	}})
}
