// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package errcode is the registry of stable error codes (AZ-NNNN). Each code
// has a catalog key for its one-line message and one for its explanation;
// the error-code reference in the documentation is generated from this
// registry (spec 012 FR-011).
package errcode

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Code describes one registered error code.
type Code struct {
	Number int // the NNNN in AZ-NNNN
	Spec   int // owning specification (1 for 001, 12 for 012)
}

// ID returns the printable code, for example "AZ-2101".
func (c Code) ID() string { return fmt.Sprintf("AZ-%04d", c.Number) }

// MessageKey is the catalog key of the one-line message.
func (c Code) MessageKey() string { return "err." + c.ID() + ".message" }

// ExplanationKey is the catalog key of the longer explanation.
func (c Code) ExplanationKey() string { return "err." + c.ID() + ".explanation" }

var (
	mu       sync.RWMutex
	registry = map[int]Code{}
)

// Register adds a code owned by spec. It panics on a duplicate or on a code
// outside the specification's block; both are programming errors that the
// unit tests catch.
func Register(spec, number int) Code {
	first, last := Block(spec)
	if number < first || number > last {
		panic(fmt.Sprintf("errcode: AZ-%04d is outside the block of spec %03d (AZ-%04d–AZ-%04d)", number, spec, first, last))
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[number]; dup {
		panic(fmt.Sprintf("errcode: AZ-%04d registered twice", number))
	}
	c := Code{Number: number, Spec: spec}
	registry[number] = c
	return c
}

// All returns every registered code, sorted by number.
func All() []Code {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Code, 0, len(registry))
	for _, c := range registry {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out
}

// Error is an error carrying a code, the arguments for its message and an
// optional cause.
type Error struct {
	Code  Code
	Args  []any
	Cause error
}

// New returns an *Error for c with message arguments.
func New(c Code, args ...any) *Error { return &Error{Code: c, Args: args} }

// Wrap returns an *Error for c that wraps cause.
func Wrap(c Code, cause error, args ...any) *Error {
	return &Error{Code: c, Args: args, Cause: cause}
}

// Text is an argument of a message that is translated itself.
type Text struct {
	key  string
	args []any
}

// Say returns an argument with the text of a catalog key.
func Say(key string, args ...any) Text { return Text{key, args} }

// String renders the English text.
func (t Text) String() string { return i18n.English(t.key, t.args...) }

// Error renders "AZ-NNNN: <English message>[: cause]". Text on stderr and in
// logs is English (constitution, language rules).
func (e *Error) Error() string {
	s := e.Code.ID() + ": " + i18n.English(e.Code.MessageKey(), e.Args...)
	if e.Cause != nil {
		s += ": " + e.Cause.Error()
	}
	return s
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Cause }

// Localized renders the message in l's language, without the cause.
func (e *Error) Localized(l i18n.Localizer) string {
	args := slices.Clone(e.Args)
	for i, a := range args {
		if t, ok := a.(Text); ok {
			args[i] = l.T(t.key, t.args...)
		}
	}
	return e.Code.ID() + ": " + l.T(e.Code.MessageKey(), args...)
}

// Is reports whether err carries code c.
func Is(err error, c Code) bool {
	var e *Error
	return errors.As(err, &e) && e.Code.Number == c.Number
}
