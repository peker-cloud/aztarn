// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accesslog

import (
	"errors"
	"strconv"
	"testing"
	"time"
)

// Requirements: 005/FR-011, 008/FR-012
func TestOnce(t *testing.T) {
	var o Once
	now, n := time.Unix(1_800_000_000, 0), 0
	count := func() error { n++; return nil }
	do := func(what string, at time.Duration, want int) {
		t.Helper()
		if err := o.Do(what, now.Add(at), count); err != nil || n != want {
			t.Errorf("%s: %d, want %d; %v", what, n, want, err)
		}
	}
	if err := o.Do("a", now, func() error { return errors.New("full") }); err == nil {
		t.Error("a record that was not written counts")
	}
	do("a", 0, 1)
	do("a", time.Hour-1, 1)
	do("b", time.Hour-1, 2)
	do("a", time.Hour, 3)
	for i := range maxOnce {
		do(strconv.Itoa(i), time.Hour, 4+i)
	}
	if len(o.recorded) != maxOnce || len(o.order) != maxOnce {
		t.Errorf("%d are known", len(o.recorded))
	}
	do("a", time.Hour, maxOnce+4) // the oldest were forgotten
}
