// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Directory and FileState are where the alerts are in the state directory.
const (
	Directory = "alerts"
	FileState = "state.json"
)

// stateFormat is that of the file.
const stateFormat = 1

// saved is the file of the state.
type saved struct {
	Format   int       `json:"format"`
	Alerts   []*Alert  `json:"alerts,omitempty"`
	Silences []Silence `json:"silences,omitempty"`
}

// store keeps the state in a file, whole or not at all.
type store struct {
	dir   string
	write func(dir, name string, data []byte) error
}

// load reads the file. One that cannot be read is kept beside, with another
// name, and kept says which.
func (s *store) load(now time.Time) (st saved, kept string, err error) {
	if s.dir == "" { // a preview
		return saved{}, "", nil
	}
	path := filepath.Join(s.dir, FileState)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return saved{}, "", nil
	}
	if err == nil {
		if err = json.Unmarshal(b, &st); err == nil && st.Format != stateFormat {
			err = fmt.Errorf("format %d, and this version reads %d", st.Format, stateFormat)
		}
		for _, a := range st.Alerts {
			if err == nil && (a == nil || a.ID == "" || a.Rank() == 0) {
				err = errors.New("an alert without an identifier or severity")
			}
		}
	}
	if err == nil {
		return st, "", nil
	}
	kept = FileState + ".unreadable-" + now.UTC().Format("20060102T150405Z")
	return saved{}, kept, errors.Join(err, os.Rename(path, filepath.Join(s.dir, kept)))
}

// EndAll changes the file of a backup for the host where it is restored:
// what fired then has ended, and no destination is told of anything of the
// past. The silences stay. n is how many alerts ended.
func EndAll(data []byte, at time.Time) (out []byte, n int, err error) {
	var st saved
	if err := json.Unmarshal(data, &st); err != nil || st.Format != stateFormat {
		return data, 0, nil // the start says so, and keeps it beside
	}
	for _, a := range st.Alerts {
		if a == nil {
			continue
		}
		a.Sent = nil // so that nobody has to hear the end
		if !a.Ended() {
			n++
			a.State, a.EndedAt, a.EndReason, a.NotEvaluated = StateEnded, new(at.UTC()), EndRestored, false
			a.Change++
		}
	}
	out, err = json.Marshal(&st)
	return append(out, '\n'), n, err
}

// save replaces the file.
func (s *store) save(data []byte) error {
	if s.dir == "" {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	return s.write(s.dir, FileState, append(data, '\n'))
}

// Rank is the position of its severity, from 1.
func (a *Alert) Rank() int { return Rank(a.Severity) }
