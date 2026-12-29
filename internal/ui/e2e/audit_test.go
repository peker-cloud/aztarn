// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// A customer asks who opened a call: from the call to the answer. Then a
// change from outside shows.
//
// Requirements: 008/FR-012, 008/FR-013, 008/FR-025
func TestAuditViewer(t *testing.T) {
	for _, x := range []struct {
		lang string
		dark bool
	}{{"en", false}, {"es", true}} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := webrig.Start(t, "../../../testdata/golden")
			var call string
			for _, l := range r.Calls {
				call = l[0].String()
				break
			}
			ann, bea := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin), r.Person("bea", accounts.Limits{}, accounts.RoleOperator)
			// What came from outside, in every field.
			hostile := `<img src=x onerror="document.title='run'">` + "\u202e\x00" + strings.Repeat("w", 300)
			if err := r.Audit.Write(admin.Record{
				At: r.Clock.Now(), Actor: state.Actor{Kind: state.ActorUser, ID: hostile, User: hostile, From: hostile, Client: hostile, Token: hostile},
				Action: hostile, Target: hostile, Result: hostile, Code: hostile, Changes: []string{hostile, hostile},
			}); err != nil {
				t.Fatal(err)
			}
			their := browser.Open(t, browser.Options{Lang: x.lang, Height: 1000})
			enter(their, r, bea)
			their.Go(r.URL + "/calls/" + call)
			r.Until("the reading has its record", func() bool {
				files, _ := filepath.Glob(filepath.Join(r.Config().State.Dir, accesslog.Dir, "*.jsonl"))
				return slices.ContainsFunc(files, func(f string) bool {
					b, _ := os.ReadFile(f)
					return strings.Contains(string(b), string(accesslog.CallOpen))
				})
			})
			if browser.Eval[bool](their, `!!document.querySelector("#opened, a[href='/audit']")`) {
				t.Error("an operator has the audit")
			}

			p := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1000})
			see := func(what string) {
				t.Helper()
				browser.Accessible(t, p)
				shot(p, what+"-"+name)
				if red := browser.Eval[[]string](p, alarming); len(red) > 0 {
					t.Errorf("%s: %q", what, red)
				}
			}
			enter(p, r, ann)
			p.Go(r.URL + "/calls/" + call)
			p.Follow("#opened")
			if text := p.Text("#records"); !strings.Contains(text, "bea") || !strings.Contains(text, "127.0.0.1") {
				t.Errorf("not who opened it: %q", text)
			}
			see("audit-call")

			p.Follow("a[href='/audit']")
			r.Until("the records are verified", func() bool { return r.Verifier.Last() != nil })
			p.Go(r.URL + "/audit")
			if p.Text("title") == "run" || browser.Eval[int](p, `document.querySelectorAll("#records img").length`) != 0 {
				t.Error("a record was run as markup")
			}
			if browser.Eval[bool](p, `document.documentElement.scrollWidth > document.documentElement.clientWidth`) {
				t.Error("a long text widens the page")
			}
			if browser.Eval[bool](p, `(() => { const s = document.querySelector("#records").parentElement; return s.scrollWidth > s.clientWidth })()`) {
				t.Error("a long text widens the table")
			}
			p.Click("#records details summary")
			see("audit")
			p.Type("#user", "bea")
			p.Follow("#choose button.primary")
			if text := p.Text("#records"); strings.Contains(text, "ann") && !strings.Contains(text, "bea") {
				t.Errorf("not of bea: %q", text)
			}

			file := filepath.Join(r.Config().State.Dir, admin.AuditDir, "audit-0001.jsonl")
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, b[:len(b)-10], 0o600); err != nil {
				t.Fatal(err)
			}
			r.Verifier.Check()
			r.Clock.Forward(time.Minute)
			p.Go(r.URL + "/audit")
			if !strings.Contains(p.Text("#chain"), "audit-0001.jsonl") {
				t.Errorf("%q", p.Text("#chain"))
			}
			see("audit-altered")
		})
	}
}
