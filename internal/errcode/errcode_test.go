// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

import (
	"errors"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Requirements: 012/FR-011
func TestEveryCodeHasMessageAndExplanationInBothLanguages(t *testing.T) {
	codes := All()
	if len(codes) == 0 {
		t.Fatal("no codes registered")
	}
	for _, c := range codes {
		for _, lang := range i18n.Languages {
			for _, key := range []string{c.MessageKey(), c.ExplanationKey()} {
				if _, ok := i18n.Lookup(lang, key); !ok {
					t.Errorf("%s: catalog %s has no key %q", c.ID(), lang, key)
				}
			}
		}
	}
}

// Requirements: 012/FR-011
func TestCodesAreInsideTheirSpecificationBlock(t *testing.T) {
	for _, c := range All() {
		first, last := Block(c.Spec)
		if c.Number < first || c.Number > last {
			t.Errorf("%s is outside the block of spec %03d", c.ID(), c.Spec)
		}
		if SpecOf(c.Number) != c.Spec {
			t.Errorf("SpecOf(%d) = %d, want %d", c.Number, SpecOf(c.Number), c.Spec)
		}
	}
}

func TestBlockRule(t *testing.T) {
	for spec, want := range map[int][2]int{1: {1000, 1099}, 2: {1100, 1199}, 12: {2100, 2199}} {
		f, l := Block(spec)
		if f != want[0] || l != want[1] {
			t.Errorf("Block(%d) = %d–%d, want %d–%d", spec, f, l, want[0], want[1])
		}
	}
}

func TestRegisterRejectsDuplicatesAndOutOfBlockCodes(t *testing.T) {
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: no panic", name)
			}
		}()
		f()
	}
	mustPanic("out of block", func() { Register(1, 2100) })
	mustPanic("duplicate", func() { Register(12, CLIUsage.Number) })
}

func TestErrorRendersCodeAndEnglishText(t *testing.T) {
	cause := errors.New("boom")
	err := Wrap(InputUnparseable, cause, "in.pcap")
	s := err.Error()
	if !strings.HasPrefix(s, "AZ-2110: ") || !strings.HasSuffix(s, ": boom") || !strings.Contains(s, "in.pcap") {
		t.Errorf("unexpected rendering %q", s)
	}
	if !Is(err, InputUnparseable) || Is(err, CLIUsage) {
		t.Error("Is does not match codes correctly")
	}
	if !errors.Is(err, cause) {
		t.Error("cause is not unwrapped")
	}
	if es := err.Localized(i18n.For("es")); es == s || !strings.HasPrefix(es, "AZ-2110: ") {
		t.Errorf("localized rendering %q", es)
	}
}
