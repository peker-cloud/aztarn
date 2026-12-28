// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlgen

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/querytest"
)

var update = flag.Bool("update", false, "write the expected statements")

var dialects = map[string]Dialect{"postgresql": PostgreSQL, "sqlite": SQLite}

func parse(t *testing.T, s string, p query.Place) *query.Query {
	t.Helper()
	q, err := query.Parse(s, p)
	if err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	q, err = q.WithLegs(func(call string) ([]string, error) {
		return []string{call, "00000000-0000-0000-0000-0000000000ff"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return q
}

// The statement of every field and operator in both dialects.
//
// Requirements: 004/FR-002, 004/FR-016
func TestStatements(t *testing.T) {
	for _, name := range []string{"postgresql", "sqlite"} {
		var b bytes.Buffer
		for _, set := range []struct {
			place query.Place
			texts []string
		}{{query.Calls, querytest.Queries}, {query.Transactions, querytest.Transactions}} {
			for _, s := range set.texts {
				f := Compile(dialects[name], parse(t, s, set.place), access.Everything(), 1)
				if err := querytest.CheckStatement(f.SQL); err != nil {
					t.Errorf("%s: %v", s, err)
				}
				numbered(t, f, 1)
				fmt.Fprintf(&b, "%s: %s\n\t%s\n\t%v\n", set.place, s, strings.TrimPrefix(f.SQL, "(TRUE) AND "), f.Args)
			}
		}
		path := filepath.Join("testdata", name+".txt")
		if *update {
			if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")); !bytes.Equal(want, b.Bytes()) {
			got, w := strings.Split(b.String(), "\n"), strings.Split(string(want), "\n")
			for i := range min(len(got), len(w)) {
				if got[i] != w[i] {
					t.Errorf("%s:%d differs (-update writes it):\n%s\nwant\n%s", path, i+1, got[i], w[i])
					break
				}
			}
			if len(got) != len(w) {
				t.Errorf("%s has %d lines, want %d", path, len(w), len(got))
			}
		}
	}
}

var parameter = regexp.MustCompile(`[$?]([0-9]+)`)

// numbered checks that the statement uses exactly its parameters.
func numbered(t *testing.T, f Filter, first int) {
	t.Helper()
	used := map[string]bool{}
	for _, m := range parameter.FindAllStringSubmatch(f.SQL, -1) {
		used[m[1]] = true
	}
	for i := range f.Args {
		if !used[fmt.Sprint(first+i)] {
			t.Errorf("parameter %d is not used: %s", first+i, f.SQL)
		}
	}
	if len(used) != len(f.Args) {
		t.Errorf("%d parameters are used of %d: %s", len(used), len(f.Args), f.SQL)
	}
}

// Whatever a value or a node name contains, it is only a parameter.
//
// Requirements: 004/FR-002
func TestInjection(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "query", "injection.txt"))
	if err != nil {
		t.Fatal(err)
	}
	corpus := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n")), "\n")
	if len(corpus) < 30 {
		t.Fatalf("%d texts", len(corpus))
	}
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	texts := []string{"from", "number", "from.raw", "callid", "node", "ua", "codec", "trunk", "trunk.in", "trunk.out", "destination", "finding", "node.first", "tenant"}
	for name, d := range dialects {
		for _, field := range texts {
			same := ""
			for _, s := range corpus {
				scope, err := access.Nodes(s, "edge-a")
				if err != nil {
					t.Fatal(err)
				}
				f := Compile(d, parse(t, field+`:"`+quote.Replace(s)+`"`, query.Calls), scope, 3)
				if err := querytest.CheckStatement(f.SQL); err != nil {
					t.Errorf("%s: %v", name, err)
				}
				numbered(t, f, 3)
				if !strings.Contains(strings.ToLower(fmt.Sprint(f.Args)), strings.ToLower(s)) && !strings.Contains(s, `"`) {
					t.Errorf("%s %s: %q is not a parameter: %v", name, field, s, f.Args)
				}
				// One statement serves every text, but for the quick test
				// of lists in SQLite.
				if same == "" {
					same = f.SQL
				}
				if f.SQL != same && !(d == SQLite && slices.Contains([]string{"node", "ua", "codec", "finding"}, field)) {
					t.Errorf("%s %s: the statement depends on the value %q:\n%s\n%s", name, field, s, f.SQL, same)
				}
			}
		}
	}
}

// The scope is a part of every statement, also of an empty query.
//
// Requirements: 004/FR-026, 004/FR-035
func TestScopeInStatements(t *testing.T) {
	some, _ := access.Nodes("edge-a")
	for name, d := range dialects {
		for _, p := range []query.Place{query.Calls, query.Transactions, query.DeepSearch} {
			for _, s := range []string{"", "code:200 OR code:486", "-code:200"} {
				q := parse(t, s, p)
				if f := Compile(d, q, access.Scope{}, 1); !strings.HasPrefix(f.SQL, "(FALSE)") {
					t.Errorf("%s %s %q: nothing allowed gives %s", name, p, s, f.SQL)
				}
				if f := Compile(d, q, some, 1); !strings.Contains(fmt.Sprint(f.Args[0]), "edge-a") || !strings.Contains(strings.SplitN(f.SQL, ") AND (", 2)[0], "node") {
					t.Errorf("%s %s %q: %s %v", name, p, s, f.SQL, f.Args)
				}
				// The query stands in its own parentheses beside the scope.
				if f := Compile(d, q, some, 1); s != "" && !strings.Contains(f.SQL, ") AND ((") {
					t.Errorf("%s: %s", name, f.SQL)
				}
			}
		}
	}
}

// A header does not limit the calls that are read.
//
// Requirements: 004/FR-016
func TestHeaderReadsEveryCall(t *testing.T) {
	f := Compile(PostgreSQL, parse(t, "code:200 header:X-Campaign", query.DeepSearch), access.Everything(), 1)
	if want := "(TRUE) AND (((final_status = $1::bigint) AND TRUE))"; f.SQL != want {
		t.Errorf("%s", f.SQL)
	}
}
