// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/peker-cloud/aztarn/tools/docslib"
)

// The docs sub-check (R-14, FR-013, contracts/docs-conventions.md):
//  1. docs/map.yaml has the 13 sections of FR-010; every page in it exists
//     in en and es, and no page exists outside it;
//  2. front matter matches the map (section, generator, status);
//  3. each en/es pair has the same heading levels, the same code blocks
//     (count and info strings), identical shell, PowerShell and
//     configuration blocks, and the same images;
//  4. es pages record the hash of the en body they translate;
//  5. internal links and anchors resolve, with the site's slug function;
//  6. no banned vocabulary (Principle XV) outside code, unless the line
//     carries <!-- vocab-ok -->;
//  7. stub pages are reported, and fail with STRICT_REQ=1.

// SectionCount is the number of sections of FR-010.
const SectionCount = 13

// identicalInfo are the code block languages whose content must be the
// same in both languages: commands and configuration that operators copy.
var identicalInfo = map[string]bool{
	"bash": true, "sh": true, "shell": true, "console": true, "powershell": true, "ps1": true, "pwsh": true,
	"yaml": true, "yml": true, "toml": true, "ini": true, "conf": true, "json": true, "nft": true, "nftables": true, "sql": true,
}

const vocabOK = "<!-- vocab-ok -->"

// spanishBanned mirrors the "Do not use" list of terminology.md.
var spanishBanned = []string{
	"veredicto", "veredictos", "dónde se rompió", "problema", "problemas", "malo", "mala", "malos", "malas",
	"bueno", "buena", "buenos", "buenas", "roto", "rota", "rotos", "rotas", "saludable", "saludables",
	"llamada muerta", "llamadas muertas", "llamada fantasma", "llamadas fantasma",
}

func init() {
	register(Check{Name: "docs", Run: func(c *Ctx) Result {
		return checkDocs(c.Root, os.Getenv("STRICT_REQ") == "1")
	}})
}

// bannedWords reads the "Do not use:" rule of terminology.md, so the
// English list has one source.
func bannedWords(root string) (map[string][]string, error) {
	b, err := os.ReadFile(filepath.Join(root, "docs", "speckit", "terminology.md"))
	if err != nil {
		return nil, err
	}
	var en []string
	for line := range strings.Lines(string(b)) {
		_, list, ok := strings.Cut(line, "Do not use:")
		if !ok {
			continue
		}
		list, _, _ = strings.Cut(list, ". Use")
		for w := range strings.SplitSeq(list, ",") {
			w = regexp.MustCompile(`\(.*?\)`).ReplaceAllString(w, "")
			if w = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(w), ".")); w != "" {
				en = append(en, w, w+"s")
			}
		}
	}
	if len(en) == 0 {
		return nil, fmt.Errorf("terminology.md has no \"Do not use:\" rule")
	}
	return map[string][]string{"en": en, "es": spanishBanned}, nil
}

func wordRegexp(words []string) *regexp.Regexp {
	alts := make([]string, len(words))
	for i, w := range words {
		alts[i] = regexp.QuoteMeta(w)
	}
	// Letters on either side mean another word (Unicode-aware boundary).
	return regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])(` + strings.Join(alts, "|") + `)([^\p{L}\p{N}]|$)`)
}

type docPage struct {
	lang, rel string // rel: path under docs/<lang>/, slash-separated
	raw       []byte
	page      *docslib.Page
	st        docslib.Structure
}

func loadDocPage(root, lang, rel string) (*docPage, error) {
	raw, err := os.ReadFile(filepath.Join(root, "docs", lang, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	p, err := docslib.ParsePage(raw)
	if err != nil {
		return nil, err
	}
	return &docPage{lang: lang, rel: rel, raw: raw, page: p, st: docslib.Analyze(p.Body, p.BodyLine)}, nil
}

func checkDocs(root string, strict bool) Result {
	var out, notes []string
	bad := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	m, err := docslib.LoadMap(root)
	if err != nil {
		return Result{Lines: []string{err.Error()}}
	}
	banned, err := bannedWords(root)
	if err != nil {
		return Result{Lines: []string{err.Error()}}
	}
	bannedRe := map[string]*regexp.Regexp{}
	for lang, ws := range banned {
		bannedRe[lang] = wordRegexp(ws)
	}

	// 1. Sections.
	ids := map[int]bool{}
	for _, s := range m.Sections {
		if s.ID < 1 || s.ID > SectionCount || ids[s.ID] {
			bad("docs/map.yaml: section id %d is out of 1–%d or repeated", s.ID, SectionCount)
		}
		ids[s.ID] = true
		for _, lang := range docslib.Languages {
			if strings.TrimSpace(s.Title[lang]) == "" {
				bad("docs/map.yaml: section %d has no %s title", s.ID, lang)
			}
		}
		if len(s.Pages) == 0 {
			bad("docs/map.yaml: section %d has no pages", s.ID)
		}
	}
	for i := 1; i <= SectionCount; i++ {
		if !ids[i] {
			bad("docs/map.yaml: section %d of FR-010 is missing", i)
		}
	}

	// Pages in the map, then pages outside it.
	inMap := map[string]docslib.MapPage{}
	for _, mp := range m.Pages() {
		if _, dup := inMap[mp.Path]; dup {
			bad("docs/map.yaml: page %s is listed twice", mp.Path)
		}
		inMap[mp.Path] = mp
	}
	pages := map[string]map[string]*docPage{} // lang → rel → page
	for _, lang := range docslib.Languages {
		pages[lang] = map[string]*docPage{}
		dir := filepath.Join(root, "docs", lang)
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
				return nil
			}
			rel, _ := filepath.Rel(dir, p)
			rel = filepath.ToSlash(rel)
			if _, ok := inMap[rel]; !ok {
				bad("docs/%s/%s: page is not in docs/map.yaml", lang, rel)
			}
			return nil
		})
	}
	stubs := 0
	paths := make([]string, 0, len(inMap))
	for p := range inMap {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, rel := range paths {
		mp := inMap[rel]
		for _, lang := range docslib.Languages {
			dp, err := loadDocPage(root, lang, rel)
			if err != nil {
				bad("docs/%s/%s: %v", lang, rel, err)
				continue
			}
			pages[lang][rel] = dp
			// 2. Front matter.
			fm := dp.page.FrontMatter
			name := "docs/" + lang + "/" + rel
			switch {
			case !dp.page.HasFront:
				bad("%s: no front matter", name)
				continue
			case strings.TrimSpace(fm.Title) == "":
				bad("%s: front matter has no title", name)
			case fm.Section != mp.Section.ID:
				bad("%s: section %d, but docs/map.yaml puts it in section %d", name, fm.Section, mp.Section.ID)
			}
			if fm.Status != "stub" && fm.Status != "complete" {
				bad("%s: status %q is not stub or complete", name, fm.Status)
			}
			if fm.Generated != mp.Generated {
				bad("%s: generated %q, but docs/map.yaml says %q", name, fm.Generated, mp.Generated)
			}
			if fm.Status == "stub" && lang == "en" {
				stubs++
				if strict {
					bad("%s: stub page (STRICT_REQ=1)", name)
				}
			}
		}
	}

	// 3 and 4. Pairs.
	for _, rel := range paths {
		en, es := pages["en"][rel], pages["es"][rel]
		if en == nil || es == nil {
			continue
		}
		out = append(out, comparePair(rel, en, es)...)
	}

	// 5 and 6. Links and vocabulary.
	anchors := map[string]map[string]bool{} // "lang/rel" → ids
	for _, lang := range docslib.Languages {
		for rel, dp := range pages[lang] {
			set := map[string]bool{}
			for _, h := range dp.st.Headings {
				set[h.ID] = true
			}
			anchors[lang+"/"+rel] = set
		}
	}
	for _, lang := range docslib.Languages {
		rels := make([]string, 0, len(pages[lang]))
		for rel := range pages[lang] {
			rels = append(rels, rel)
		}
		sort.Strings(rels)
		for _, rel := range rels {
			dp := pages[lang][rel]
			out = append(out, checkLinks(root, dp, anchors)...)
			for _, pl := range dp.st.Prose {
				if strings.Contains(pl.Text, vocabOK) {
					continue
				}
				text := regexp.MustCompile("`[^`]*`").ReplaceAllString(pl.Text, "")
				text = regexp.MustCompile(`\]\([^)]*\)`).ReplaceAllString(text, "]")
				if mm := bannedRe[lang].FindStringSubmatch(text); mm != nil {
					bad("docs/%s/%s:%d: %q is not in the project vocabulary (docs/speckit/terminology.md); use a measurement or add %s when quoting",
						lang, rel, pl.Line, strings.ToLower(mm[2]), vocabOK)
				}
			}
		}
	}
	if stubs > 0 {
		notes = append(notes, fmt.Sprintf("docs: %d of %d pages are stubs (they fail with STRICT_REQ=1)", stubs, len(paths)))
	}
	return Result{OK: len(out) == 0, Lines: append(out, notes...)}
}

func comparePair(rel string, en, es *docPage) []string {
	var out []string
	bad := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	levels := func(st docslib.Structure) []int {
		var l []int
		for _, h := range st.Headings {
			l = append(l, h.Level)
		}
		return l
	}
	if a, b := levels(en.st), levels(es.st); !slices.Equal(a, b) {
		bad("docs/es/%s: heading levels %v differ from docs/en/%s %v", rel, b, rel, a)
	}
	if len(en.st.Code) != len(es.st.Code) {
		bad("docs/es/%s: %d code blocks, docs/en/%s has %d", rel, len(es.st.Code), rel, len(en.st.Code))
	} else {
		for i := range en.st.Code {
			a, b := en.st.Code[i], es.st.Code[i]
			switch {
			case a.Info == "":
				bad("docs/en/%s:%d: code block without a language", rel, a.Line)
			case a.Info != b.Info:
				bad("docs/es/%s:%d: code block language %q, docs/en/%s:%d has %q", rel, b.Line, b.Info, rel, a.Line, a.Info)
			case identicalInfo[strings.ToLower(a.Info)] && a.Content != b.Content:
				bad("docs/es/%s:%d: %s block differs from docs/en/%s:%d (commands and configuration must be identical)", rel, b.Line, a.Info, rel, a.Line)
			case a.QuickstartStep != b.QuickstartStep:
				bad("docs/es/%s:%d: quick start step %d, docs/en/%s:%d has %d", rel, b.Line, b.QuickstartStep, rel, a.Line, a.QuickstartStep)
			}
		}
	}
	images := func(st docslib.Structure) []string {
		var l []string
		for _, k := range st.Links {
			if k.Image {
				l = append(l, k.Target)
			}
		}
		return l
	}
	if a, b := images(en.st), images(es.st); !slices.Equal(a, b) {
		bad("docs/es/%s: images %v differ from docs/en/%s %v", rel, b, rel, a)
	}
	hash, err := docslib.BodyHash(en.raw)
	if err == nil && es.page.SourceSHA256 != hash {
		bad("docs/es/%s: source_sha256 does not match docs/en/%s; update the translation, then run make docs-translated PAGE=%s", rel, rel, rel)
	}
	if en.page.SourceSHA256 != "" {
		bad("docs/en/%s: source_sha256 belongs only on es pages", rel)
	}
	if en.page.Status != es.page.Status {
		bad("docs/es/%s: status %q, docs/en/%s is %q", rel, es.page.Status, rel, en.page.Status)
	}
	return out
}

// checkLinks resolves relative links and their anchors.
func checkLinks(root string, dp *docPage, anchors map[string]map[string]bool) []string {
	var out []string
	name := "docs/" + dp.lang + "/" + dp.rel
	for _, l := range dp.st.Links {
		if docslib.IsExternal(l.Target) {
			continue
		}
		target, frag, _ := strings.Cut(l.Target, "#")
		target, _ = url.PathUnescape(target)
		if target == "" { // same page
			if frag != "" && !anchors[dp.lang+"/"+dp.rel][frag] {
				out = append(out, fmt.Sprintf("%s:%d: anchor #%s does not exist", name, l.Line, frag))
			}
			continue
		}
		if strings.HasPrefix(target, "/") {
			out = append(out, fmt.Sprintf("%s:%d: absolute link %s; use a relative path", name, l.Line, l.Target))
			continue
		}
		resolved := path.Clean(path.Join(path.Dir(dp.rel), target)) // relative to docs/<lang>/
		if strings.HasPrefix(resolved, "../") {
			// Outside the language tree (for example the repository README).
			p := filepath.Join(root, "docs", dp.lang, filepath.FromSlash(resolved))
			if _, err := os.Stat(p); err != nil {
				out = append(out, fmt.Sprintf("%s:%d: link target %s does not exist", name, l.Line, l.Target))
			}
			continue
		}
		if _, err := os.Stat(filepath.Join(root, "docs", dp.lang, filepath.FromSlash(resolved))); err != nil {
			out = append(out, fmt.Sprintf("%s:%d: link target %s does not exist", name, l.Line, l.Target))
			continue
		}
		if frag != "" && strings.HasSuffix(resolved, ".md") {
			set, ok := anchors[dp.lang+"/"+resolved]
			if ok && !set[frag] {
				out = append(out, fmt.Sprintf("%s:%d: anchor #%s does not exist in %s", name, l.Line, frag, resolved))
			}
		}
	}
	return out
}
