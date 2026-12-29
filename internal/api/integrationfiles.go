// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/integrations"
)

func integrationEndpoints() []endpoint {
	var names []string
	for _, f := range integrations.Files() {
		names = append(names, "`"+f.Name+"`")
	}
	return []endpoint{{
		method: http.MethodGet, path: "/integration-files/{name}", doc: "A Grafana dashboard or the Zabbix template, with the public address of Aztarn in its links: " + strings.Join(names, ", ") + ".",
		rule: access.Rule{Permission: access.ManageAlerts, Whole: true}, answer: json.RawMessage{}, text: "application/yaml",
		params: []param{{name: "language", doc: "Of its titles: `en`, which is the default, or `es`."}},
		serve: func(c *call) error {
			lang := i18n.Fallback
			if c.params.Has("language") {
				if lang = c.params.Get("language"); !slices.Contains(i18n.Languages, lang) {
					return invalid("language is en or es")
				}
			}
			b, f, err := c.IntegrationFile(c.vars["name"], i18n.For(lang))
			if err != nil {
				return err
			}
			FileHeaders(c.w.Header(), f)
			w, err := c.begin(http.StatusOK)
			if err == nil {
				_, err = w.Write(b)
			}
			return err
		},
	}}
}

// IntegrationFile is a dashboard or the template of Zabbix.
func (c *Caller) IntegrationFile(name string, l i18n.Localizer) ([]byte, integrations.File, error) {
	f, ok := integrations.Find(name)
	if !ok {
		return nil, f, errcode.New(errcode.AlertNotFound)
	}
	b, err := f.Render(l, c.s.o.Alerts.Public())
	return b, f, err
}

// FileHeaders say what a file is and how it is called.
func FileHeaders(h http.Header, f integrations.File) {
	h.Set("Content-Type", f.Type+"; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="`+f.Name+`"`)
}
