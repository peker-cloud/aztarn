// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/testkit/openapi"
)

func parsed(t testing.TB) *openapi.Document {
	t.Helper()
	d, err := openapi.Parse(document)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Requirements: 004/FR-011
func TestDocumentHasEveryEndpoint(t *testing.T) {
	var want []string
	for _, e := range Describe() {
		want = append(want, e.Method+" "+e.Path)
		for _, v := range e.Vars {
			if v.Doc == "" {
				t.Errorf("%s: no description of {%s}", e.Path, v.Name)
			}
		}
	}
	slices.Sort(want)
	if got := parsed(t).Endpoints(); !slices.Equal(got, want) {
		t.Errorf("the document has %v\nwant %v", got, want)
	}
}

// Generators of clients write a constructor NewX for each schema X, so a
// schema with such a name gives a client that does not compile.
//
// Requirements: 004/FR-011
func TestSchemaNamesLeaveRoomForConstructors(t *testing.T) {
	var d struct {
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(Document(), &d); err != nil || len(d.Components.Schemas) == 0 {
		t.Fatalf("%d schemas, %v", len(d.Components.Schemas), err)
	}
	for name := range d.Components.Schemas {
		if of, ok := strings.CutPrefix(name, "New"); ok && d.Components.Schemas[of] != nil {
			t.Errorf("the schema %s has the name of the constructor of %s", name, of)
		}
	}
}

// The baseline is the document of the last release. Clients of it must go on
// working, so what it has can only be added to.
//
// Requirements: 004/FR-029
func TestDocumentKeepsThatOfTheLastRelease(t *testing.T) {
	b, err := os.ReadFile("testdata/openapi-baseline.json")
	if err != nil {
		t.Fatal(err)
	}
	was, err := openapi.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if l := parsed(t).Breaks(was); len(l) > 0 {
		t.Errorf("breaks the clients of the last release:\n%s", strings.Join(l, "\n"))
	}
}

// Requirements: 004/FR-011, 004/FR-027
func TestDocumentIsServedWithoutAToken(t *testing.T) {
	r := newRig(t)
	w := r.do(asked{path: "/openapi.json"})
	if w.Code != 200 || w.Body.String() != string(document) || w.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Errorf("%d %v, %d bytes", w.Code, w.Header(), w.Body.Len())
	}
}
