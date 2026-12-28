// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package i18n

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Requirements: 012/FR-011
func TestCatalogsHaveTheSameKeys(t *testing.T) {
	en, es := Keys("en"), Keys("es")
	for _, k := range en {
		if _, ok := Lookup("es", k); !ok {
			t.Errorf("key %q is missing in the es catalog", k)
		}
	}
	for _, k := range es {
		if _, ok := Lookup("en", k); !ok {
			t.Errorf("key %q is missing in the en catalog", k)
		}
	}
	if len(en) == 0 {
		t.Fatal("the en catalog is empty")
	}
}

var verbRe = regexp.MustCompile(`%[-+# 0]*[0-9]*(?:\.[0-9]+)?[vTtbcdoOqxXUeEfFgGsp%]`)

// Requirements: 012/FR-011
func TestTranslationsUseTheSameFormatVerbs(t *testing.T) {
	for _, k := range Keys("en") {
		en, _ := Lookup("en", k)
		es, ok := Lookup("es", k)
		if !ok {
			continue // reported by TestCatalogsHaveTheSameKeys
		}
		a, b := verbRe.FindAllString(en, -1), verbRe.FindAllString(es, -1)
		if !slices.Equal(a, b) {
			t.Errorf("key %q: en uses %v, es uses %v", k, a, b)
		}
		if es == "" || en == "" {
			t.Errorf("key %q has an empty translation", k)
		}
	}
}

// A script writes its values where a {0} is.
func TestTextsOfScripts(t *testing.T) {
	for _, lang := range []string{"en", "es"} {
		for _, k := range Keys(lang) {
			if s, _ := Lookup(lang, k); strings.HasPrefix(k, "ui.js.") && strings.Contains(s, "%s") {
				t.Errorf("key %q in %s: %q", k, lang, s)
			}
		}
	}
}

var keyRe = regexp.MustCompile(`^[a-z0-9_]+(\.[A-Za-z0-9_-]+)+$`)

func TestKeysAreWellFormed(t *testing.T) {
	for _, k := range Keys("en") {
		if !keyRe.MatchString(k) {
			t.Errorf("key %q does not match %s", k, keyRe)
		}
	}
}

func TestLocalizerFallbackAndNormalization(t *testing.T) {
	cases := map[string]string{"es_AR.UTF-8": "es", "es-ES": "es", "en_US": "en", "fr_FR": "en", "": "en"}
	for in, want := range cases {
		if got := For(in).Lang(); got != want {
			t.Errorf("For(%q).Lang() = %q, want %q", in, got, want)
		}
	}
	if got := For("es").T("no.such.key"); got != "no.such.key" {
		t.Errorf("missing key rendered as %q", got)
	}
	en, _ := Lookup("en", "cli.usage")
	if got := For("fr").T("cli.usage"); got != en {
		t.Errorf("fallback rendered %q, want %q", got, en)
	}
}
