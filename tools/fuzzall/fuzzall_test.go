// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRunner answers go list / go test -list from fixed output and, for a
// fuzz run of a crashing target, writes a crasher as Go would.
type fakeRunner struct {
	root  string
	crash string // target name that crashes
	calls [][]string
}

func (f *fakeRunner) Go(dir string, args ...string) ([]byte, bool) {
	f.calls = append(f.calls, args)
	switch {
	case args[0] == "list":
		return []byte("example.com/m/a " + filepath.Join(f.root, "a") + "\nexample.com/m/b " + filepath.Join(f.root, "b") + "\nexample.com/m/c " + filepath.Join(f.root, "c") + "\n"), true
	case args[0] == "test" && args[1] == "-list":
		return []byte("FuzzParse\nFuzzHeader\nok  \texample.com/m/a\t0.01s\n" +
			"?   \texample.com/m/c\t[no test files]\n" +
			"FuzzDecode\nok  \texample.com/m/b\t0.02s\n"), true
	case args[0] == "test":
		name := strings.Trim(args[4], "^$")
		if name == f.crash {
			d := filepath.Join(dir, "testdata", "fuzz", name)
			_ = os.MkdirAll(d, 0o755)
			_ = os.WriteFile(filepath.Join(d, "771e938e4458e983"), []byte("go test fuzz v1\n[]byte(\"x\")\n"), 0o644)
			return []byte("--- FAIL: " + name + "\n    Failing input written to testdata/fuzz/" + name + "/771e938e4458e983"), false
		}
		return []byte("ok"), true
	}
	return nil, false
}

// Requirements: 012/FR-004
func TestTargetsListedAndFiltered(t *testing.T) {
	f := &fakeRunner{root: t.TempDir()}
	targets, err := List(f, f.root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range targets {
		names = append(names, x.Package+"."+x.Name)
	}
	if strings.Join(names, ",") != "example.com/m/a.FuzzParse,example.com/m/a.FuzzHeader,example.com/m/b.FuzzDecode" {
		t.Errorf("targets %v", names)
	}
	if targets[2].CorpusDir() != filepath.Join(f.root, "b", "testdata", "fuzz", "FuzzDecode") {
		t.Errorf("corpus dir %s", targets[2].CorpusDir())
	}
	if got, _ := Filter(targets, `m/a\.FuzzH`); len(got) != 1 || got[0].Name != "FuzzHeader" {
		t.Errorf("FUZZ filter: %v", got)
	}
	if got, _ := Filter(targets, "."); len(got) != 3 {
		t.Errorf("FUZZ=. (the default) must select every target: %v", got)
	}
	if _, err := Filter(targets, "("); err == nil {
		t.Error("invalid FUZZ regex accepted")
	}
}

// Requirements: 012/FR-004
func TestCrasherGivesExit1AndIsListed(t *testing.T) {
	f := &fakeRunner{root: t.TempDir(), crash: "FuzzDecode"}
	targets, _ := List(f, f.root)
	var buf bytes.Buffer
	crashers, failed := RunAll(f, &buf, targets, "7s")
	if !failed || len(crashers) != 1 || !strings.HasSuffix(filepath.ToSlash(crashers[0]), "b/testdata/fuzz/FuzzDecode/771e938e4458e983") {
		t.Fatalf("failed=%v crashers=%v\n%s", failed, crashers, buf.String())
	}
	for _, c := range f.calls {
		if c[0] == "test" && c[1] == "-run" && (c[5] != "-fuzztime" || c[6] != "7s") {
			t.Errorf("FUZZTIME not applied: %v", c)
		}
	}
	f2 := &fakeRunner{root: t.TempDir()}
	targets, _ = List(f2, f2.root)
	if crashers, failed := RunAll(f2, &buf, targets, "1s"); failed || len(crashers) != 0 {
		t.Error("clean run reported a failure")
	}
}

func TestParseSeedMap(t *testing.T) {
	m := parseSeedMap("sip=internal/sip.FuzzParse, hep=internal/hep.FuzzHEPDecode")
	if m["sip"] != "internal/sip.FuzzParse" || m["hep"] != "internal/hep.FuzzHEPDecode" {
		t.Errorf("%v", m)
	}
}
