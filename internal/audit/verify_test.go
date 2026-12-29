// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package audit

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

func (b *book) verifier() *Verifier {
	return &Verifier{StateDir: b.dir, Administrative: b.admin, Access: b.access, Clock: b.clk, Event: b.event}
}

// Requirements: 008/FR-013
func TestAlterationsAreFound(t *testing.T) {
	lines := func(path string) [][]byte {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(bytes.SplitAfter(text, []byte("\n")), func(l []byte) bool { return len(l) == 0 })
	}
	put := func(path string, l ...[]byte) {
		if err := os.WriteFile(path, bytes.Join(l, nil), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, alter := range map[string]func(files []string){
		"a byte": func(f []string) {
			l := lines(f[1])
			l[0] = bytes.Replace(l[0], []byte(`"ok"`), []byte(`"oK"`), 1)
			put(f[1], l...)
		},
		"a line removed": func(f []string) { put(f[1], lines(f[1])[1:]...) },
		"a line added":   func(f []string) { l := lines(f[1]); put(f[1], slices.Insert(l, 1, l[0])...) },
		"a line moved":   func(f []string) { l := lines(f[1]); l[0], l[1] = l[1], l[0]; put(f[1], l...) },
		"a file": func(f []string) {
			if err := os.Remove(f[1]); err != nil {
				t.Fatal(err)
			}
		},
		"the first file": func(f []string) {
			if err := os.Remove(f[0]); err != nil {
				t.Fatal(err)
			}
		},
		"the last line":        func(f []string) { l := lines(f[len(f)-1]); put(f[len(f)-1], l[:len(l)-1]...) },
		"all of the last file": func(f []string) { put(f[len(f)-1]) },
	} {
		for _, dir := range []string{admin.AuditDir, accesslog.Dir} {
			t.Run(name+" of "+dir, func(t *testing.T) {
				b := newBook(t)
				b.fill(4)
				v := b.verifier()
				if c := v.Check(); c.Administrative != Unaltered || c.Access != Unaltered || len(c.Where) != 0 || len(b.events) != 0 || v.Last() != c {
					t.Fatalf("%+v %+v", c, b.events)
				}
				files, err := filepath.Glob(filepath.Join(b.dir, dir, "a*.jsonl"))
				if err != nil || len(files) < 3 {
					t.Fatal(files, err)
				}
				alter(files)
				c := v.Check()
				got, other := c.Administrative, c.Access
				if dir == accesslog.Dir {
					got, other = other, got
				}
				if got != Altered || other != Unaltered || len(c.Where) != 1 || !strings.Contains(c.Where[0], ".jsonl") {
					t.Errorf("%+v", c)
				}
				if len(b.events) != 1 || b.events[0].Type != observe.EventRecordAltered || b.events[0].Subject != c.Where[0] {
					t.Errorf("%+v", b.events)
				}
			})
		}
	}
}

// Requirements: 008/FR-013
func TestVerifiedOnceADay(t *testing.T) {
	b := newBook(t)
	b.fill(1)
	v := b.verifier()
	if v.Last() != nil {
		t.Error("before the first one")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	pending := b.clk.Pending()
	go func() { defer close(done); v.Run(ctx) }()
	wait := func(what string, cond func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !cond(); {
			if time.Now().After(end) {
				t.Fatal(what)
			}
			time.Sleep(time.Millisecond) //aztarn:allow-sleep waits for another goroutine or program
		}
	}
	wait("at start", func() bool { return v.Last() != nil && b.clk.Pending() > pending })
	first := v.Last()
	b.clk.Advance(25 * time.Hour)
	wait("a day later", func() bool { return v.Last() != first })
	if c := v.Last(); c.Administrative != Unaltered || !c.CheckedAt.After(first.CheckedAt) {
		t.Errorf("%+v", c)
	}
	cancel()
	<-done
}
