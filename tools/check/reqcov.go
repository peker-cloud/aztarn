// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"os"

	"github.com/peker-cloud/aztarn/tools/reqcov"
)

// The reqcov sub-check (FR-007, R-03) lists requirements without tests. It
// fails on unknown requirement IDs in annotations, and on uncovered
// requirements whose coverage is enforced: specifications that are
// Implementing (except their Delivery Passes requirements) or Implemented,
// or every specification with STRICT_REQ=1.
func init() {
	register(Check{Name: "reqcov", Run: func(c *Ctx) Result {
		return checkReqcov(c.Root, os.Getenv("STRICT_REQ") == "1")
	}})
}

func checkReqcov(root string, strict bool) Result {
	cat, err := reqcov.LoadCatalog(root)
	if err != nil {
		return Result{Lines: []string{err.Error()}}
	}
	mod, err := reqcov.ModulePath(root)
	if err != nil {
		return Result{Lines: []string{err.Error()}}
	}
	anns, probs, err := reqcov.Scan(root, mod)
	if err != nil {
		return Result{Lines: []string{err.Error()}}
	}
	cov, more := reqcov.Compute(cat, anns, nil, strict)
	var out []string
	for _, p := range append(probs, more...) {
		out = append(out, p.String())
	}
	counts := map[string]int{}
	for _, c := range cov {
		counts[c.Status]++
		if c.Status == reqcov.Uncovered {
			out = append(out, fmt.Sprintf("%s (%s): no test references it", c.ID, c.SpecStatus))
		}
	}
	ok := len(out) == 0
	out = append(out, fmt.Sprintf("covered %d  uncovered (enforced) %d  pending %d", counts[reqcov.Covered], counts[reqcov.Uncovered], counts[reqcov.Pending]))
	return Result{OK: ok, Lines: out}
}
