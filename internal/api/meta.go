// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/build"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// table declares every endpoint.
func table(o *Options) []endpoint {
	return slices.Concat([]endpoint{
		{
			method: http.MethodGet, path: "/version", doc: "The version of the collector and where its source code is.",
			rule: access.Rule{Public: true}, answer: Version{},
			serve: func(c *call) error { return c.answer(http.StatusOK, version(o.SourceURL)) },
		},
		{
			method: http.MethodGet, path: "/openapi.json", doc: "This document, which describes the API.",
			rule: access.Rule{Public: true}, answer: json.RawMessage{},
			serve: func(c *call) error {
				w, err := c.begin(http.StatusOK)
				if err == nil {
					_, err = w.Write(document)
				}
				return err
			},
		},
		{
			method: http.MethodGet, path: "/fields", doc: "The fields of the search language.",
			rule: access.Rule{Permission: access.ViewCalls}, answer: Fields{},
			serve: func(c *call) error {
				out := Fields{}
				for _, f := range query.Fields() {
					f.Aliases, f.Values = array(f.Aliases), array(f.Values)
					out.Fields = append(out.Fields, Field{Field: f, Unit: text(f.Unit), Description: i18n.English(f.Description)})
				}
				return c.answer(http.StatusOK, &out)
			},
		},
	}, callEndpoints(), groupEndpoints(), correlationEndpoints(), findingEndpoints(), suppressionEndpoints(), aggregateEndpoints(), qualityEndpoints(), concurrencyEndpoints(), transactionEndpoints(o), liveEndpoints(o), deepEndpoints(), savedEndpoints(), nodeEndpoints(), definitionEndpoints(), trunkEndpoints(), tenantEndpoints(), collectorEndpoints(), meEndpoints(), userEndpoints(), tokenEndpoints(), roleEndpoints(), ssoEndpoints(), auditEndpoints(), alertEndpoints(), historyEndpoints(), silenceEndpoints(), setupEndpoints(), integrationEndpoints())
}

// Fields is the answer of GET /fields.
type Fields struct {
	Fields []Field `json:"fields"`
}

// Field is an entry of the catalog of fields.
type Field struct {
	query.Field
	Unit        *string `json:"unit"` // of a number without one
	Description string  `json:"description"`
}

// Version is the answer of GET /version. The license requires the address
// of the source code.
type Version struct {
	Version   string  `json:"version"`
	Commit    *string `json:"commit"` // of the source code that was built
	License   string  `json:"license"`
	SourceURL string  `json:"source_url"`
}

func version(sourceURL string) Version {
	made, v := build.Read(), storage.BinaryVersion()
	out := Version{Version: v, License: build.License, SourceURL: made.SourceURL(sourceURL, v)}
	if made.Commit != "" {
		out.Commit = &made.Commit
	}
	return out
}
