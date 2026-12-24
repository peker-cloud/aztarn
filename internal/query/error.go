// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Error is a mistake in a query or a time range. Position and Length count
// bytes of the text; both are 0 when the mistake is not at one place.
type Error struct {
	Code     errcode.Code
	Position int
	Length   int
	Accepted []string // what would be accepted there, when it is a short list
	args     []any
}

// text is an argument of a message that is translated itself.
type text struct {
	key  string
	args []any
}

func say(key string, args ...any) text { return text{key, args} }

// Error renders the English message.
func (e *Error) Error() string { return e.Localized(i18n.For(i18n.Fallback)) }

// Localized renders the message in the language of l.
func (e *Error) Localized(l i18n.Localizer) string { return e.Coded(l).Localized(l) }

// Coded returns the same mistake as an error with a code, whose details are
// in the language of l.
func (e *Error) Coded(l i18n.Localizer) *errcode.Error {
	args := make([]any, len(e.args))
	for i, a := range e.args {
		if t, ok := a.(text); ok {
			a = l.T(t.key, t.args...)
		}
		args[i] = a
	}
	return errcode.New(e.Code, args...)
}

// At returns a mistake at one place of a text that is not a query, such as
// the expression of a deep search.
func At(code errcode.Code, pos, length int, args ...any) *Error {
	return &Error{Code: code, Position: pos, Length: length, args: args}
}

func invalid(pos, length int, why text, accepted ...string) *Error {
	return &Error{Code: errcode.QueryInvalid, Position: pos, Length: length, Accepted: accepted, args: []any{pos, why}}
}

func badRange(why text) *Error {
	return &Error{Code: errcode.SearchRangeInvalid, args: []any{why}}
}
