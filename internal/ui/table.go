// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/ui/assets"
)

// table declares every page (contracts/pages.md).
func table() []page {
	public, session := access.Rule{Public: true}, []accesslog.Action{accesslog.SessionBegin, accesslog.SessionEnd}
	return []page{
		{method: http.MethodGet, path: "/", anyone: true, monitoring: true, title: "ui.home.title", serve: home},
		{method: http.MethodGet, path: "/sign-in", rule: public, monitoring: true, params: []string{"next"}, title: "ui.sign_in.title", serve: signInPage},
		{
			method: http.MethodGet, path: "/search", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.Search}, params: searchParams,
			title: "ui.search.title", wide: true, navigation: &entry{order: 2, icon: "search", keys: "g s"}, serve: searchPage,
		},
		{
			method: http.MethodPost, path: "/sign-in", rule: public, monitoring: true, records: session, title: "ui.sign_in.title",
			form: []string{"token", "monitoring", "next", "zone"}, serve: signIn,
		},
		{method: http.MethodPost, path: "/sign-out", anyone: true, monitoring: true, records: session[1:], title: "ui.sign_out", serve: signOut},
		{method: http.MethodGet, path: "/license", rule: public, monitoring: true, file: true, serve: license},
		{
			method: http.MethodGet, path: "/assets/{hash}/{file}", rule: public, monitoring: true, file: true,
			serve: func(r *request) error {
				assets.Serve(r.w, r.vars["hash"], r.vars["file"], api.AcceptsGzip(r.r))
				return nil
			},
		},
	}
}
