// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"fmt"
	"strings"
)

// Diff returns a unified diff (three lines of context) between two texts,
// or "" when they are equal. It uses the Myers O(ND) algorithm on lines.
func Diff(nameA, nameB, a, b string) string {
	if a == b {
		return ""
	}
	x, y := splitLines(a), splitLines(b)
	ops := myers(x, y)
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", nameA, nameB)
	const ctx = 3
	// Group edits into hunks.
	for i := 0; i < len(ops); {
		if ops[i].kind == opEqual {
			i++
			continue
		}
		start := max(i-ctx, 0)
		end := i
		for end < len(ops) {
			if ops[end].kind != opEqual {
				end++
				continue
			}
			run := end
			for run < len(ops) && ops[run].kind == opEqual {
				run++
			}
			if run == len(ops) || run-end > 2*ctx {
				end = min(end+ctx, len(ops))
				break
			}
			end = run
		}
		aStart, bStart := ops[start].ai, ops[start].bi
		var aLen, bLen int
		var body strings.Builder
		for _, o := range ops[start:end] {
			switch o.kind {
			case opEqual:
				aLen++
				bLen++
				body.WriteString(" " + x[o.ai] + "\n")
			case opDelete:
				aLen++
				body.WriteString("-" + x[o.ai] + "\n")
			case opInsert:
				bLen++
				body.WriteString("+" + y[o.bi] + "\n")
			}
		}
		fmt.Fprintf(&out, "@@ -%s +%s @@\n%s", hunkRange(aStart, aLen), hunkRange(bStart, bLen), body.String())
		i = end
	}
	return out.String()
}

func hunkRange(start, n int) string {
	if n == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	if n == 1 {
		return fmt.Sprintf("%d", start+1)
	}
	return fmt.Sprintf("%d,%d", start+1, n)
}

func splitLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

type opKind int

const (
	opEqual opKind = iota
	opDelete
	opInsert
)

// editOp is one line operation; ai and bi are the line indexes in a and b
// (for an insert, ai is the position in a where it happens, and vice versa).
type editOp struct {
	kind   opKind
	ai, bi int
}

// myers returns the shortest edit script from x to y.
func myers(x, y []string) []editOp {
	n, m := len(x), len(y)
	maxD := n + m
	offset := maxD + 1
	v := make([]int, 2*maxD+3)
	var trace [][]int
	for d := 0; d <= maxD; d++ {
		trace = append(trace, append([]int(nil), v...))
		for k := -d; k <= d; k += 2 {
			var xi int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				xi = v[offset+k+1] // down: insertion
			} else {
				xi = v[offset+k-1] + 1 // right: deletion
			}
			yi := xi - k
			for xi < n && yi < m && x[xi] == y[yi] {
				xi++
				yi++
			}
			v[offset+k] = xi
			if xi >= n && yi >= m {
				return backtrack(trace, x, y, d, offset)
			}
		}
	}
	return nil
}

func backtrack(trace [][]int, x, y []string, d, offset int) []editOp {
	xi, yi := len(x), len(y)
	var rev []editOp
	for ; d > 0; d-- {
		v := trace[d]
		k := xi - yi
		var prevK int
		if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := v[offset+prevK]
		prevY := prevX - prevK
		for xi > prevX && yi > prevY {
			xi--
			yi--
			rev = append(rev, editOp{opEqual, xi, yi})
		}
		if xi == prevX {
			yi--
			rev = append(rev, editOp{opInsert, xi, yi})
		} else {
			xi--
			rev = append(rev, editOp{opDelete, xi, yi})
		}
	}
	for xi > 0 && yi > 0 {
		xi--
		yi--
		rev = append(rev, editOp{opEqual, xi, yi})
	}
	ops := make([]editOp, len(rev))
	for i, o := range rev {
		ops[len(rev)-1-i] = o
	}
	return ops
}
