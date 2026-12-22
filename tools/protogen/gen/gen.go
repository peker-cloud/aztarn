// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package gen regenerates the Go code of the Protobuf definitions under
// internal/proto (`make proto`, spec 001 T002). buf, pinned in
// tools/devtools/go.mod, compiles the .proto files; protoc-gen-go is built
// from the product module, so the generator always matches the runtime
// version in go.mod. The proto sub-check of tools/check regenerates into
// a temporary directory and compares.
package gen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// ProtoDir is the buf module root, relative to the repository.
const ProtoDir = "internal/proto"

func run(dir string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, out.String())
	}
	return nil
}

// Generate writes the generated .pb.go files of every .proto file under
// root/internal/proto into outDir, keeping the directory layout.
func Generate(root, outDir string) error {
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	plugin := filepath.Join(root, "build", "tools", "protoc-gen-go"+exe)
	if err := run(root, "go", "build", "-o", plugin, "google.golang.org/protobuf/cmd/protoc-gen-go"); err != nil {
		return err
	}
	tmpl, err := json.Marshal(map[string]any{
		"version": "v2",
		"plugins": []map[string]any{{
			"local": filepath.ToSlash(plugin),
			"out":   filepath.ToSlash(outDir),
			"opt":   []string{"paths=source_relative"},
		}},
	})
	if err != nil {
		return err
	}
	return run(root, "go", "tool", "-modfile=tools/devtools/go.mod", "buf", "generate", ProtoDir, "--template", string(tmpl))
}

// Files lists the .pb.go files under dir, relative to it.
func Files(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".pb.go") {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// Drift regenerates into a temporary directory and returns the files that
// differ from, or are missing in, root/internal/proto.
func Drift(root string) ([]string, error) {
	tmp, err := os.MkdirTemp("", "aztarn-proto-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := Generate(root, tmp); err != nil {
		return nil, err
	}
	fresh, err := Files(tmp)
	if err != nil {
		return nil, err
	}
	committed, err := Files(filepath.Join(root, ProtoDir))
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, f := range fresh {
		seen[f] = true
		want, _ := os.ReadFile(filepath.Join(tmp, filepath.FromSlash(f)))
		have, err := os.ReadFile(filepath.Join(root, ProtoDir, filepath.FromSlash(f)))
		switch {
		case err != nil:
			out = append(out, ProtoDir+"/"+f+": missing; run make proto")
		case !bytes.Equal(normalize(have), normalize(want)):
			out = append(out, ProtoDir+"/"+f+": differs from a fresh generation; run make proto")
		}
	}
	for _, f := range committed {
		if !seen[f] {
			out = append(out, ProtoDir+"/"+f+": no .proto file generates it")
		}
	}
	return out, nil
}

// normalize ignores line-ending differences from checkouts on Windows.
func normalize(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
