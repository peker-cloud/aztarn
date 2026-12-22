// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package filter

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/net/bpf"
)

// asm assembles classic BPF with symbolic forward labels. Conditional
// jumps have 8-bit offsets; when a target is farther, the jump is
// rewritten as a short conditional jump around an unconditional one,
// whose offset is 32-bit.
type asm struct {
	items []item
	seq   int
}

type itemKind uint8

const (
	kPlain itemKind = iota
	kLabel
	kCond
	kJump
)

type item struct {
	kind   itemKind
	ins    bpf.Instruction
	label  string // kLabel: its name; kJump: target
	cond   bpf.JumpTest
	val    uint32
	jt, jf string // kCond targets; "" is the next instruction
}

func (a *asm) emit(ins ...bpf.Instruction) {
	for _, i := range ins {
		a.items = append(a.items, item{kind: kPlain, ins: i})
	}
}

func (a *asm) label(l string) { a.items = append(a.items, item{kind: kLabel, label: l}) }

// jmp jumps to jt when "A cond val" holds and to jf otherwise.
func (a *asm) jmp(cond bpf.JumpTest, val uint32, jt, jf string) {
	a.items = append(a.items, item{kind: kCond, cond: cond, val: val, jt: jt, jf: jf})
}

func (a *asm) ja(l string) { a.items = append(a.items, item{kind: kJump, label: l}) }

func (a *asm) fresh(prefix string) string {
	a.seq++
	return fmt.Sprintf("%s.%d", prefix, a.seq)
}

// transfers reports whether execution never falls through the item.
func (it item) transfers() bool {
	switch it.kind {
	case kJump:
		return true
	case kCond:
		return it.jt != "" && it.jf != ""
	case kPlain:
		switch it.ins.(type) {
		case bpf.RetA, bpf.RetConstant:
			return true
		}
	}
	return false
}

// expand rewrites the conditional jump at i as cond(next, Lf); ja T; Lf: [ja F].
func (a *asm) expand(i int) {
	it := a.items[i]
	lf := a.fresh("far")
	repl := []item{
		{kind: kCond, cond: it.cond, val: it.val, jt: "", jf: lf},
		{kind: kJump, label: it.jt},
		{kind: kLabel, label: lf},
	}
	if it.jt == "" {
		lt := a.fresh("near")
		repl[1].label = lt
		if it.jf != "" {
			repl = append(repl, item{kind: kJump, label: it.jf})
		}
		repl = append(repl, item{kind: kLabel, label: lt})
	} else if it.jf != "" {
		repl = append(repl, item{kind: kJump, label: it.jf})
	}
	a.items = append(a.items[:i], append(repl, a.items[i+1:]...)...)
}

// spot is an island: a label followed by an unconditional jump.
type spot struct {
	pos   int
	label string
}

// nearest returns the label of an island in spots that a jump at p can
// reach.
func nearest(spots []spot, p int) (string, bool) {
	for _, s := range spots {
		if s.pos > p && s.pos-p-1 <= 255 {
			return s.label, true
		}
	}
	return "", false
}

func (a *asm) layout() (pos []int, labels map[string]int, err error) {
	pos = make([]int, len(a.items))
	labels = map[string]int{}
	n := 0
	for i, it := range a.items {
		pos[i] = n
		if it.kind == kLabel {
			if _, dup := labels[it.label]; dup {
				return nil, nil, fmt.Errorf("filter: label %s defined twice", it.label)
			}
			labels[it.label] = n
			continue
		}
		n++
	}
	return pos, labels, nil
}

// skip returns the offset from the instruction at p to label l.
func skip(labels map[string]int, p int, l string) (int, error) {
	if l == "" {
		return 0, nil
	}
	t, ok := labels[l]
	if !ok {
		return 0, fmt.Errorf("filter: undefined label %s", l)
	}
	if t <= p {
		return 0, fmt.Errorf("filter: backward jump to %s", l)
	}
	return t - p - 1, nil
}

// assemble resolves labels and returns the program. A conditional jump
// whose target is too far is routed through an island: an unconditional
// jump placed right after an instruction that never falls through, shared
// by every nearby jump to the same target. When no such place is in
// range, the jump is expanded in place.
func (a *asm) assemble() ([]bpf.Instruction, error) {
	const reach = 200 // island distance, below 255 to leave room for insertions
	for {
		pos, labels, err := a.layout()
		if err != nil {
			return nil, err
		}
		var barriers []int // item indexes after a transfer, before any label
		for i := 1; i < len(a.items); i++ {
			if a.items[i-1].transfers() {
				barriers = append(barriers, i)
			}
		}
		type island struct {
			at     int
			target string
		}
		islands := map[island]string{}
		// Islands already in the program, by target, in order.
		existing := map[string][]spot{}
		for i := 0; i+1 < len(a.items); i++ {
			if a.items[i].kind == kLabel && a.items[i+1].kind == kJump && strings.HasPrefix(a.items[i].label, "island.") {
				t := a.items[i+1].label
				existing[t] = append(existing[t], spot{pos[i], a.items[i].label})
			}
		}
		latest := map[string]spot{} // the last island created in this pass, by target
		expand := -1
		for i := range a.items {
			it := &a.items[i]
			if it.kind != kCond {
				continue
			}
			for _, br := range []*string{&it.jt, &it.jf} {
				d, err := skip(labels, pos[i], *br)
				if err != nil {
					return nil, err
				}
				if d <= 255 {
					continue
				}
				if l, ok := nearest(existing[*br], pos[i]); ok {
					*br = l
					continue
				}
				if sp, ok := latest[*br]; ok && sp.pos > pos[i] && sp.pos-pos[i]-1 <= reach {
					*br = sp.label
					continue
				}
				// The farthest barrier within reach.
				k, _ := slices.BinarySearchFunc(barriers, pos[i]+reach+1, func(b, p int) int { return cmp.Compare(pos[b], p) })
				if k == 0 || pos[barriers[k-1]] <= pos[i] {
					expand = i
					break
				}
				key := island{barriers[k-1], *br}
				l, ok := islands[key]
				if !ok {
					l = a.fresh("island")
					islands[key] = l
					latest[*br] = spot{pos[barriers[k-1]], l}
				}
				*br = l
			}
			if expand >= 0 {
				break
			}
		}
		if expand >= 0 {
			a.expand(expand)
			continue
		}
		if len(islands) == 0 {
			break
		}
		at := map[int][]item{}
		for k, l := range islands {
			at[k.at] = append(at[k.at], item{kind: kLabel, label: l}, item{kind: kJump, label: k.target})
		}
		out := make([]item, 0, len(a.items)+2*len(islands))
		for i, it := range a.items {
			out = append(out, at[i]...)
			out = append(out, it)
		}
		a.items = out
	}
	pos, labels, _ := a.layout()
	out := make([]bpf.Instruction, 0, len(a.items))
	for i, it := range a.items {
		switch it.kind {
		case kLabel:
		case kPlain:
			out = append(out, it.ins)
		case kJump:
			s, err := skip(labels, pos[i], it.label)
			if err != nil {
				return nil, err
			}
			out = append(out, bpf.Jump{Skip: uint32(s)})
		case kCond:
			st, _ := skip(labels, pos[i], it.jt)
			sf, _ := skip(labels, pos[i], it.jf)
			out = append(out, bpf.JumpIf{Cond: it.cond, Val: it.val, SkipTrue: uint8(st), SkipFalse: uint8(sf)})
		}
	}
	return out, nil
}
