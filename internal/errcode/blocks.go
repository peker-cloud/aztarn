// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Every specification owns one block of 100 codes:
//
//	spec NNN  →  AZ-(900 + 100·NNN) … AZ-(999 + 100·NNN)
//
// so 001 owns AZ-1000–1099, 002 owns AZ-1100–1199 and 012 owns AZ-2100–2199.
// A code outside its specification's block is rejected at registration.

// Block returns the first and last code of a specification's block.
func Block(spec int) (first, last int) {
	first = 900 + 100*spec
	return first, first + 99
}

// SpecOf returns the specification that owns code, or 0 when no
// specification can own it.
func SpecOf(code int) int {
	if code < 1000 {
		return 0
	}
	return (code - 900) / 100
}
