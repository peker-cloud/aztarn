// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accesslog

import (
	"sync"
	"time"
)

// Bounds of what is remembered (008 data-model.md).
const (
	maxOnce = 10_000
	onceFor = time.Hour
)

// Once remembers what was recorded in the last hour, so that what somebody
// goes on doing leaves one record.
type Once struct {
	mu       sync.Mutex
	recorded map[string]struct{}
	order    []recordedAt // the oldest first
}

type recordedAt struct {
	what string
	at   time.Time
}

// Do calls record for what has no record yet. It waits for another one that
// is being written, so that two at the same time leave one.
func (o *Once) Do(what string, now time.Time, record func() error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	old := 0
	for old < len(o.order) && now.Sub(o.order[old].at) >= onceFor {
		delete(o.recorded, o.order[old].what)
		old++
	}
	o.order = o.order[old:]
	if _, ok := o.recorded[what]; ok {
		return nil
	}
	if err := record(); err != nil {
		return err
	}
	if o.recorded == nil {
		o.recorded = map[string]struct{}{}
	}
	if len(o.order) >= maxOnce {
		delete(o.recorded, o.order[0].what)
		o.order = o.order[1:]
	}
	o.recorded[what] = struct{}{}
	o.order = append(o.order, recordedAt{what, now})
	return nil
}
