// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package audit

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// States of a record.
const (
	Unaltered = "ok"
	Altered   = "altered"
)

// Chain is what the last verification found.
type Chain struct {
	Administrative string    `json:"administrative"` // `ok` or `altered`
	Access         string    `json:"access"`
	Where          []string  `json:"where"` // file and line of what was altered
	CheckedAt      time.Time `json:"checked_at"`
}

// Sizes returns the bytes of each record on disk.
func Sizes(stateDir string) map[string]int64 {
	out := map[string]int64{Administrative: 0, Access: 0}
	for record, dir := range map[string]string{Administrative: admin.AuditDir, Access: accesslog.Dir} {
		entries, _ := os.ReadDir(filepath.Join(stateDir, dir)) // without one it is empty
		for _, e := range entries {
			if st, err := e.Info(); err == nil && filepath.Ext(e.Name()) == ".jsonl" {
				out[record] += st.Size()
			}
		}
	}
	return out
}

// tail is a record that this process writes, and how far it got: the end of a
// file can be cut without breaking its chain.
type tail interface {
	Tail() (name string, size int64)
}

// Verifier checks both records when the collector starts and once a day.
type Verifier struct {
	StateDir       string
	Administrative tail
	Access         tail
	Clock          clock.Clock
	Event          func(observe.Event)

	mu   sync.Mutex
	last *Chain
}

const verifyEvery = 24 * time.Hour

// Last is the last verification; nil while the first one goes on.
func (v *Verifier) Last() *Chain {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.last
}

// Run verifies until ctx ends.
func (v *Verifier) Run(ctx context.Context) {
	tick := v.Clock.NewTicker(verifyEvery)
	defer tick.Stop()
	for {
		v.Check()
		select {
		case <-ctx.Done():
			return
		case <-tick.C():
		}
	}
}

// Check verifies now. An alteration gives an event each time that it is
// found.
func (v *Verifier) Check() *Chain {
	c := &Chain{Administrative: Unaltered, Access: Unaltered, Where: []string{}}
	for _, x := range []struct {
		dir   string
		of    tail
		state *string
		check func(string) string
	}{
		{admin.AuditDir, v.Administrative, &c.Administrative, func(dir string) string { return admin.VerifyAudit(dir).Error }},
		{accesslog.Dir, v.Access, &c.Access, func(dir string) string { return accesslog.Verify(dir).Error }},
	} {
		cut := shorter(filepath.Join(v.StateDir, x.dir), x.of)
		where := x.check(v.StateDir)
		if where == "" {
			where = cut
		}
		if where != "" {
			*x.state = Altered
			c.Where = append(c.Where, where)
			v.Event(observe.Event{Type: observe.EventRecordAltered, Subject: where})
		}
	}
	c.CheckedAt = v.Clock.Now().UTC()
	v.mu.Lock()
	defer v.mu.Unlock()
	v.last = c
	return c
}

// shorter tells whether the file that is written is not as long as it was
// left.
func shorter(dir string, of tail) string {
	if of == nil {
		return ""
	}
	name, size := of.Tail()
	if name == "" {
		return ""
	}
	st, err := os.Stat(filepath.Join(dir, name))
	if err == nil && st.Size() >= size {
		return ""
	}
	if now, _ := of.Tail(); now != name { // it was deleted by its age meanwhile
		return ""
	}
	return name + ": the last records were removed"
}
