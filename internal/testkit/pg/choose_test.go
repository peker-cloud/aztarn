// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pg

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeEnv struct {
	vars   map[string]string
	paths  map[string]bool // files found by LookPath
	images map[string]bool // engines whose image inspect succeeds
}

func (f fakeEnv) Getenv(k string) string { return f.vars[k] }
func (f fakeEnv) LookPath(p string) (string, error) {
	if f.paths[filepath.ToSlash(p)] {
		return "/usr/lib/postgresql/17/bin/" + filepath.Base(p), nil
	}
	return "", errors.New("not found")
}

func (f fakeEnv) Run(name string, args ...string) bool {
	return f.images[name] && strings.Join(args[:2], " ") == "image inspect" && args[2] == Image
}

// Requirements: 012/FR-001
func TestChooseFollowsTheOrderOfR04(t *testing.T) {
	all := fakeEnv{
		vars:   map[string]string{"AZTARN_TEST_PG_DSN": "postgres://localhost/x"},
		paths:  map[string]bool{"initdb": true, "postgres": true, "docker": true},
		images: map[string]bool{"docker": true},
	}
	if c := Choose(all); c.Option != DSN || c.Detail != "postgres://localhost/x" {
		t.Errorf("with DSN: %+v", c)
	}
	all.vars = nil
	if c := Choose(all); c.Option != Binaries {
		t.Errorf("with binaries: %+v", c)
	}
	pgbin := fakeEnv{vars: map[string]string{"AZTARN_PG_BIN": "/opt/pg/bin"}, paths: map[string]bool{"/opt/pg/bin/initdb": true, "/opt/pg/bin/postgres": true}}
	if c := Choose(pgbin); c.Option != Binaries || c.Detail != "/opt/pg/bin" {
		t.Errorf("with AZTARN_PG_BIN: %+v", c)
	}
	onlyInitdb := fakeEnv{paths: map[string]bool{"initdb": true, "podman": true}, images: map[string]bool{"podman": true}}
	if c := Choose(onlyInitdb); c.Option != Container || c.Detail != "podman" {
		t.Errorf("container fallback: %+v", c)
	}
	noImage := fakeEnv{paths: map[string]bool{"docker": true}}
	if c := Choose(noImage); c.Option != None {
		t.Errorf("container without the image must not be used (it would download): %+v", c)
	}
	if !strings.Contains(SkipReason, "docs/en/testing/prerequisites.md") || !strings.Contains(SkipReason, "make pull-test-images") {
		t.Errorf("skip reason does not say how to fix it: %s", SkipReason)
	}
	if !strings.Contains(Image, "@sha256:") {
		t.Errorf("image %q is not pinned by digest", Image)
	}
}

func TestWithDatabase(t *testing.T) {
	if got := withDatabase("postgres://u@127.0.0.1:5432/postgres?sslmode=disable", "db1"); got != "postgres://u@127.0.0.1:5432/db1?sslmode=disable" {
		t.Errorf("url: %s", got)
	}
	if got := withDatabase("host=/tmp/x user=postgres dbname=postgres", "db1"); got != "host=/tmp/x user=postgres dbname=db1" {
		t.Errorf("keyword: %s", got)
	}
}

// Requirements: 012/FR-001
func TestExpiredContainers(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	list := "aaa 1799999940\nbbb 1799999941\nccc 1800003600\nddd\neee x\n\n"
	if got := expired(list, now); !slices.Equal(got, []string{"aaa"}) {
		t.Errorf("expired: %q", got)
	}
}
