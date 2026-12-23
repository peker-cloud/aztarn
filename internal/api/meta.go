// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"runtime/debug"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// table declares every endpoint.
func table(o *Options) []endpoint {
	return []endpoint{
		{
			method: http.MethodGet, path: "/version", doc: "The version of the collector and where its source code is.",
			rule: access.Rule{Public: true}, answer: Version{},
			serve: func(c *call) error { return c.answer(http.StatusOK, version(o.SourceURL)) },
		},
	}
}

// Version is the answer of GET /version. The license requires the address
// of the source code.
type Version struct {
	Version   string  `json:"version"`
	Commit    *string `json:"commit"`
	License   string  `json:"license"`
	SourceURL string  `json:"source_url"`
}

func version(sourceURL string) Version {
	v := Version{Version: storage.BinaryVersion(), License: "AGPL-3.0-or-later", SourceURL: sourceURL}
	if b, ok := debug.ReadBuildInfo(); ok {
		for _, s := range b.Settings {
			if s.Key == "vcs.revision" {
				v.Commit = &s.Value
			}
		}
	}
	return v
}
