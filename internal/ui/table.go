// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/ui/assets"
)

// table declares every page (contracts/pages.md).
func table() []page {
	return []page{
		{
			method: http.MethodGet, path: "/assets/{hash}/{file}", rule: access.Rule{Public: true}, monitoring: true, file: true,
			serve: func(r *request) error {
				assets.Serve(r.w, r.vars["hash"], r.vars["file"], api.AcceptsGzip(r.r))
				return nil
			},
		},
	}
}
