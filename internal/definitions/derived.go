// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import "sync/atomic"

// Derived keeps what somebody makes of the definitions in use, until they
// change. Its zero value with Make is ready.
type Derived[T any] struct {
	Make func(*Document) T
	last atomic.Pointer[derived[T]]
}

type derived[T any] struct {
	set   *Set
	value T
}

// Of returns what Make gives for the document of a Set.
func (d *Derived[T]) Of(s *Set) T {
	if x := d.last.Load(); x != nil && x.set == s {
		return x.value
	}
	x := &derived[T]{s, d.Make(s.Document())}
	d.last.Store(x)
	return x.value
}
