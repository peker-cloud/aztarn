// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package html

import (
	"encoding/json"
	"testing"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Requirements: 005/FR-004, 009/FR-012
func TestTree(t *testing.T) {
	n := Group(
		Div(Class("card"), Reached(), H2(Data(`<b> & "x"`+"\u202e")), Group(B(Data("1")), Data(" of 2"))),
		nil, P(),
	)
	b, err := json.Marshal(Tree(i18n.Localizer{}, n))
	if err != nil {
		t.Fatal(err)
	}
	const want = `[["div",{"class":"card","tabindex":"0"},["h2",{},"\u003cb\u003e \u0026 \"x\"\\u{202E}"],["b",{},"1"]," of 2"],["p",{}]]`
	if string(b) != want {
		t.Errorf("%s, want %s", b, want)
	}
	defer func() {
		if recover() == nil {
			t.Error("an icon is in a tree")
		}
	}()
	Tree(i18n.Localizer{}, Icon("alerts"))
}
