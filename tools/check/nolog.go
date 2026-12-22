// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The nolog sub-check (spec 001 FR-030) fails when a package on the
// packet path imports a logger: the agent never logs per packet or per
// message. Those packages report through counters; the runtime logs
// around them, rate limited.

// packetPath are the packages, relative to the root, that must not log.
var packetPath = []string{"internal/agent/pipeline", "internal/rtp", "internal/rtcp", "internal/sip"}

// loggers are the imports that count as logging.
var loggers = map[string]bool{"log": true, "log/slog": true}

func init() {
	register(Check{Name: "nolog", Run: func(c *Ctx) Result { return checkNoLog(c.Root) }})
}

func checkNoLog(root string) Result {
	var out []string
	fset := token.NewFileSet()
	for _, dir := range packetPath {
		base := filepath.Join(root, filepath.FromSlash(dir))
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := walkGo(base, false, func(path, _ string) error {
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range f.Imports {
				if p, _ := strconv.Unquote(imp.Path.Value); loggers[p] || strings.HasPrefix(p, "log/") {
					rel, _ := filepath.Rel(root, path)
					out = append(out, fmt.Sprintf("%s:%d: imports %s; the packet path reports through counters, never logs (001 FR-030)",
						filepath.ToSlash(rel), fset.Position(imp.Pos()).Line, p))
				}
			}
			return nil
		})
		if err != nil {
			out = append(out, err.Error())
		}
	}
	return Result{OK: len(out) == 0, Lines: out}
}
