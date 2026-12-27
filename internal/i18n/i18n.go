// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package i18n holds the message catalogs for every user-facing string
// (constitution Principle VIII). Catalogs live in catalog/<lang>.yaml, are
// embedded in the binary, and are flat maps from a dotted key to a
// fmt-style template. English is the fallback language.
//
// Keys are always written as string literals in calls to T, Tf or Key, so
// tools/check can find every key used in code and verify that both catalogs
// contain it.
package i18n

import (
	"embed"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

//go:embed catalog/*.yaml
var catalogFS embed.FS

// Fallback is the language used when a key or a language is missing.
const Fallback = "en"

// Languages lists the supported languages, fallback first.
var Languages = []string{"en", "es"}

// catalogs parses each language when it is first asked for: an agent needs
// none while it runs, and most of them would keep the memory.
var catalogs = func() map[string]func() map[string]string {
	out := make(map[string]func() map[string]string, len(Languages))
	for _, lang := range Languages {
		out[lang] = sync.OnceValue(func() map[string]string { return load(lang) })
	}
	return out
}()

// load panics when the embedded data is broken: caught by the unit tests.
func load(lang string) map[string]string {
	raw, err := catalogFS.ReadFile("catalog/" + lang + ".yaml")
	if err != nil {
		panic(fmt.Errorf("i18n: read catalog %s: %w", lang, err))
	}
	m := map[string]string{}
	if err := yaml.Unmarshal(raw, &m); err != nil {
		panic(fmt.Errorf("i18n: parse catalog %s: %w", lang, err))
	}
	return m
}

func catalog(lang string) map[string]string {
	if of := catalogs[lang]; of != nil {
		return of()
	}
	return nil
}

// Keys returns the sorted keys of one language's catalog.
func Keys(lang string) []string {
	m := catalog(lang)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Lookup returns the raw template for key in lang, and whether it exists in
// that language (no fallback).
func Lookup(lang, key string) (string, bool) {
	s, ok := catalog(lang)[key]
	return s, ok
}

// Localizer renders messages in one language.
type Localizer struct{ lang string }

// For returns a Localizer for lang ("es", "es_AR.UTF-8", "en-US"...).
// Unknown languages use the fallback.
func For(lang string) Localizer { return Localizer{lang: normalize(lang)} }

// Lang returns the resolved language.
func (l Localizer) Lang() string { return l.lang }

// T renders key with fmt-style args. A key missing in the language falls
// back to English; a key missing everywhere renders as the key itself, which
// the catalog tests and `make check` reject.
func (l Localizer) T(key string, args ...any) string {
	tmpl, ok := catalog(l.lang)[key]
	if !ok {
		tmpl, ok = catalog(Fallback)[key]
	}
	if !ok {
		return key
	}
	if len(args) == 0 {
		return tmpl
	}
	return fmt.Sprintf(tmpl, args...)
}

var (
	defaultMu  sync.RWMutex
	defaultLoc = For(detect())
)

// Default returns the process-wide Localizer chosen from the environment.
func Default() Localizer {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultLoc
}

// SetDefault replaces the process-wide Localizer.
func SetDefault(l Localizer) {
	defaultMu.Lock()
	defaultLoc = l
	defaultMu.Unlock()
}

// T renders key in the default language.
func T(key string, args ...any) string { return Default().T(key, args...) }

// English renders key in English. Logs and error text on stderr use it.
func English(key string, args ...any) string { return For(Fallback).T(key, args...) }

// Key marks a string literal as a catalog key when it is stored for later
// rendering (for example in a command table). It returns key unchanged.
func Key(key string) string { return key }

// detect picks the language from AZTARN_LANG, then the POSIX locale variables.
func detect() string {
	for _, v := range []string{"AZTARN_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if s := os.Getenv(v); s != "" && s != "C" && s != "POSIX" {
			return s
		}
	}
	return Fallback
}

func normalize(lang string) string {
	lang = strings.ToLower(lang)
	if i := strings.IndexAny(lang, "_-.@"); i >= 0 {
		lang = lang[:i]
	}
	for _, l := range Languages {
		if l == lang {
			return l
		}
	}
	return Fallback
}
