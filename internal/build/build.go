// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package build says what this binary was made from (spec 005 R-18).
package build

import (
	"regexp"
	"runtime/debug"
	"sync"
	"time"
)

// License of Aztarn, as SPDX writes it.
const License = "AGPL-3.0-or-later"

// Repository is where the source code of unmodified versions is.
const Repository = "https://github.com/peker-cloud/aztarn"

// Info is what Go recorded of the source code. All of it is empty in a
// binary that was not built from a repository.
type Info struct {
	Commit   string
	Date     time.Time // of the commit, not of the build: builds of the same source are equal
	Modified bool      // it has changes that are not in the commit
}

// Read returns the one of this binary.
func Read() Info {
	b, ok := debug.ReadBuildInfo()
	if !ok {
		return Info{}
	}
	return of(b.Settings)
}

func of(settings []debug.BuildSetting) (out Info) {
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			out.Commit = s.Value
		case "vcs.time":
			out.Date, _ = time.Parse(time.RFC3339, s.Value) // zero is not known
		case "vcs.modified":
			out.Modified = s.Value == "true"
		}
	}
	return out
}

var release = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^v\d+\.\d+\.\d+(-[a-z]+(\.\d+)?)?$`) })

// SourceURL is the address of the source code of a version: the configured
// one, or the repository at the release or the commit of this binary.
func (i Info) SourceURL(configured, version string) string {
	switch {
	case configured != "" && configured != Repository:
		return configured
	case release().MatchString(version):
		return Repository + "/tree/" + version
	case i.Commit != "":
		return Repository + "/tree/" + i.Commit
	}
	return Repository
}
