// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"path/filepath"

	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/tools/reqcov"
)

// The golden sub-check (contracts/golden-case.md, rules 1–4) validates every
// case in testdata/golden and lists unreviewed ones. Rule 5 (email
// addresses) is part of the emails sub-check.
func init() {
	register(Check{Name: "golden", Run: func(c *Ctx) Result { return checkGolden(c.Root) }})
}

func checkGolden(root string) Result {
	cat, err := reqcov.LoadCatalog(root)
	if err != nil {
		return Result{Lines: []string{err.Error()}}
	}
	cases, errs := golden.LoadCorpus(filepath.Join(root, "testdata", "golden"))
	var out []string
	for _, e := range errs {
		out = append(out, e.Error())
	}
	known := func(id string) bool { _, ok := cat[id]; return ok }
	unreviewed := 0
	for _, c := range cases {
		for _, e := range c.Validate(golden.ValidateOptions{KnownRequirement: known}) {
			out = append(out, e.Error())
		}
		if !c.Reviewed {
			unreviewed++
			out = append(out, fmt.Sprintf("golden: case %s is unreviewed: read expected/, then set reviewed: true and reviewed_by", c.ID))
		}
	}
	ok := len(out) == 0
	out = append(out, fmt.Sprintf("%d cases, %d unreviewed", len(cases), unreviewed))
	return Result{OK: ok, Lines: out}
}
