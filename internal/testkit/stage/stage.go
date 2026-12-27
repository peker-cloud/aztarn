// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package stage runs parts of the tests outside of a test: the tools that
// write images or measure pages start the same collector and browser.
package stage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
)

// stage stands for the test. It has only the methods that are called;
// testing.TB is nil.
type stage struct {
	testing.TB
	out    io.Writer
	ctx    context.Context
	ends   []func()
	failed bool
}

// ended is the panic of a stage that cannot go on.
type ended struct{}

// Run runs f and then what it left to clean up. What failed is on out.
func Run(ctx context.Context, out io.Writer, f func(testing.TB)) (err error) {
	s := &stage{out: out, ctx: ctx}
	s.guard(func() { f(s) })
	for i := len(s.ends) - 1; i >= 0; i-- {
		s.guard(s.ends[i])
	}
	if s.failed {
		return errors.New("it did not finish")
	}
	return nil
}

func (s *stage) guard(f func()) {
	defer func() {
		if x := recover(); x != nil && x != any(ended{}) {
			panic(x)
		}
	}()
	f()
}

func (s *stage) Helper()                  {}
func (s *stage) Context() context.Context { return s.ctx }
func (s *stage) Failed() bool             { return s.failed }
func (s *stage) Cleanup(f func())         { s.ends = append(s.ends, f) }
func (s *stage) Logf(f string, a ...any)  { fmt.Fprintf(s.out, f+"\n", a...) }

func (s *stage) Error(a ...any) {
	s.failed = true
	fmt.Fprintln(s.out, a...)
}

func (s *stage) Fatal(a ...any) {
	s.Error(a...)
	panic(ended{})
}

func (s *stage) Fatalf(f string, a ...any) { s.Fatal(fmt.Sprintf(f, a...)) }

// Skip is for a missing browser, without which there is nothing.
func (s *stage) Skip(a ...any) { s.Fatal(a...) }

func (s *stage) TempDir() string {
	dir, err := os.MkdirTemp("", "aztarn-stage-")
	if err != nil {
		s.Fatal(err)
	}
	s.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			s.Error(err)
		}
	})
	return dir
}
