// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"fmt"
	"sort"
	"sync"
)

// Input is what a stage receives for one case.
type Input struct {
	Case    *Case
	Profile string // set for per-profile stages
}

// Stage turns a case's capture into a canonical result. Features register
// stages from an init function (data-model.md, Golden stage).
type Stage struct {
	// Name matches the expected file stem: "assembly" compares against
	// expected/assembly.yaml; a per-profile stage "findings" compares
	// against expected/findings.<profile>.yaml.
	Name       string
	PerProfile bool
	// Run must be deterministic: no wall clock, no network.
	Run func(in Input) (Node, error)
	// Render optionally turns a result into text shown next to the diff
	// (the call ladder for assembly).
	Render func(Node) string
}

var (
	stagesMu sync.RWMutex
	stages   = map[string]Stage{}
)

// Register adds a stage. It panics on an empty or duplicate name.
func Register(s Stage) {
	if s.Name == "" || s.Run == nil {
		panic("golden: stage needs a name and a Run function")
	}
	stagesMu.Lock()
	defer stagesMu.Unlock()
	if _, dup := stages[s.Name]; dup {
		panic(fmt.Sprintf("golden: stage %q registered twice", s.Name))
	}
	stages[s.Name] = s
}

// Lookup returns a registered stage.
func Lookup(name string) (Stage, bool) {
	stagesMu.RLock()
	defer stagesMu.RUnlock()
	s, ok := stages[name]
	return s, ok
}

// Stages returns the registered stage names, sorted.
func Stages() []string {
	stagesMu.RLock()
	defer stagesMu.RUnlock()
	out := make([]string, 0, len(stages))
	for n := range stages {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
