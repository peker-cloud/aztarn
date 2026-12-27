// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/build"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Requirements: 005/FR-017, 005/FR-017a, 005/FR-023
func TestAbout(t *testing.T) {
	const source = "https://git.example.com/aztarn"
	s := open(t, func(c *config.Config) { c.Server.SourceURL = source })
	_, secret := s.Token("person", nil)
	normal, monitoring := s.signIn(secret, false), s.signIn(secret, true)
	read := func(cookie, lang string) (string, seen) {
		t.Helper()
		r := s.do(asked{path: "/about", cookie: cookie, header: map[string]string{"Accept-Language": lang}})
		x := seen{status: r.StatusCode, body: text(r)}
		x.Node = parsed(t, x.body)
		if x.status != 200 {
			t.Fatal(x.status, x.body)
		}
		var links []string
		for a := range x.Descendants() {
			if href, ok := attr(a, "href"); ok && a.Data == "a" {
				links = append(links, href+" "+words(a))
			}
		}
		for _, want := range []string{"/license GNU AGPL-3.0-or-later", "https://peker.cloud https://peker.cloud"} {
			if !slices.Contains(links, want) {
				t.Errorf("no link %q in %q", want, links)
			}
		}
		if n := strings.Count(x.body, `href="`+source+`"`); n != 2 { // here and in the footer
			t.Errorf("%d links to the source code", n)
		}
		return x.one("about"), x
	}
	// The words of FR-017.
	want := map[string][]string{
		"en": {
			"Aztarn", storage.BinaryVersion(), "“All the business of war, and indeed all the business of life, is to endeavour to find out what you don't know by what you do.”", "Duke of Wellington",
			"GNU AGPL-3.0-or-later", "Source code", "Benjamín Peker · https://peker.cloud",
		},
		"es": {
			"Aztarn", storage.BinaryVersion(), "“Todo el oficio de la guerra, y en verdad todo el oficio de la vida, consiste en tratar de descubrir lo que no se sabe a partir de lo que se sabe.”", "Duque de Wellington",
			"GNU AGPL-3.0-or-later", "Código fuente", "Benjamín Peker · https://peker.cloud",
		},
	}
	for lang, words := range want {
		for _, cookie := range []string{normal, monitoring} {
			got, _ := read(cookie, lang)
			for _, w := range words {
				if !strings.Contains(got, w) {
					t.Errorf("%s: no %q in %q", lang, w, got)
				}
			}
			if unknown := map[string]string{"en": "not known", "es": "no se conoce"}[lang]; strings.Count(got, unknown) != 2 {
				t.Errorf("%s: without a commit and its date: %q", lang, got)
			}
		}
	}

	s.build = build.Info{Commit: "0123456789abcdef0123456789abcdef01234567", Date: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), Modified: true}
	s.with()
	got, page := read(normal, "en")
	if page.fact("commit") == "" || !strings.HasPrefix(page.fact("commit"), s.build.Commit) || !strings.Contains(page.fact("commit"), "changes") || !strings.Contains(page.fact("date"), "2026") || strings.Contains(got, "not known") {
		t.Errorf("%q", got)
	}

	// The same address without the UI, and the dialog on another page.
	var v api.Version
	s.get(secret, "/version", &v)
	if v.SourceURL != source || v.License != build.License {
		t.Errorf("%+v", v)
	}
	if x := s.see("/preferences", normal); !strings.Contains(x.one("about"), s.build.Commit) {
		t.Error("no dialog")
	}
}
