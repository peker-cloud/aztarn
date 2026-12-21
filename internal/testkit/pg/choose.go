// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package pg gives storage tests a disposable PostgreSQL database without
// network access (spec 012 R-04). It uses the first available option:
//
//  1. AZTARN_TEST_PG_DSN, an existing server;
//  2. initdb and postgres on PATH (or in AZTARN_PG_BIN): a temporary
//     cluster on a Unix socket with fsync off;
//  3. docker or podman with the image pinned in image.txt, only when that
//     image is already present locally.
//
// With none available the test is skipped with SkipReason, which STRICT=1
// turns into a failure of `make test`.
package pg

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed image.txt
var imageFile string

// Image is the pinned PostgreSQL image (name@sha256:digest).
var Image = strings.TrimSpace(imageFile)

// SkipReason is the message of a skipped storage test.
const SkipReason = "no PostgreSQL: set AZTARN_TEST_PG_DSN, install initdb and postgres (or set AZTARN_PG_BIN), or run make pull-test-images (docs/en/testing/prerequisites.md)"

// Option identifies how the server is provided.
type Option int

// Options, in order of preference.
const (
	None Option = iota
	DSN
	Binaries
	Container
)

func (o Option) String() string {
	return [...]string{"none", "AZTARN_TEST_PG_DSN", "initdb/postgres", "container"}[o]
}

// Choice is the selected option and its parameter: the DSN, the directory
// of the binaries, or the container engine.
type Choice struct {
	Option Option
	Detail string
}

// Env is the part of the environment that Choose looks at.
type Env interface {
	Getenv(key string) string
	LookPath(file string) (string, error)
	// Run runs a command and reports whether it exited with status 0.
	Run(name string, args ...string) bool
}

type osEnv struct{}

func (osEnv) Getenv(k string) string               { return os.Getenv(k) }
func (osEnv) LookPath(f string) (string, error)    { return exec.LookPath(f) }
func (osEnv) Run(name string, args ...string) bool { return exec.Command(name, args...).Run() == nil }

// OSEnv is the real environment.
var OSEnv Env = osEnv{}

// Choose returns the first available option.
func Choose(env Env) Choice {
	if dsn := env.Getenv("AZTARN_TEST_PG_DSN"); dsn != "" {
		return Choice{DSN, dsn}
	}
	if dir := env.Getenv("AZTARN_PG_BIN"); dir != "" {
		_, e1 := env.LookPath(filepath.Join(dir, "initdb"))
		_, e2 := env.LookPath(filepath.Join(dir, "postgres"))
		if e1 == nil && e2 == nil {
			return Choice{Binaries, dir}
		}
	}
	if p, err := env.LookPath("initdb"); err == nil {
		if _, err := env.LookPath("postgres"); err == nil {
			return Choice{Binaries, filepath.Dir(p)}
		}
	}
	for _, engine := range []string{"docker", "podman"} {
		if _, err := env.LookPath(engine); err == nil && env.Run(engine, "image", "inspect", Image) {
			return Choice{Container, engine}
		}
	}
	return Choice{Option: None}
}
