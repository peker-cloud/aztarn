// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/ui/assets"
)

// table declares every page (contracts/pages.md).
func table() []page {
	public, session := access.Rule{Public: true}, []accesslog.Action{accesslog.SessionBegin, accesslog.SessionEnd}
	return []page{
		{method: http.MethodGet, path: "/", anyone: true, monitoring: true, title: "ui.home.title", serve: home},
		{method: http.MethodGet, path: "/sign-in", rule: public, monitoring: true, params: []string{"next"}, title: "ui.sign_in.title", serve: signInPage},
		{
			method: http.MethodGet, path: "/live", rule: access.Rule{Permission: access.ViewCalls}, monitoring: true, records: []accesslog.Action{accesslog.LiveSearch}, params: []string{"q"},
			title: "ui.live.title", wide: true, navigation: &entry{order: 1, icon: "live", keys: "g l"}, serve: livePage,
		},
		{
			method: http.MethodGet, path: "/live/panel", rule: access.Rule{Permission: access.ViewCalls}, monitoring: true, passive: true,
			records: []accesslog.Action{accesslog.LiveSubscribe, accesslog.LiveEnd}, params: []string{"q", "size"}, file: true, serve: livePanel,
		},
		{
			method: http.MethodGet, path: "/search", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.Search}, params: searchParams,
			title: "ui.search.title", wide: true, navigation: &entry{order: 2, icon: "search", keys: "g s"}, serve: searchPage,
		},
		{
			method: http.MethodGet, path: "/calls/{uuid}", rule: access.Rule{Permission: access.ViewCalls}, params: []string{"m", "page"},
			title: "ui.detail.title", wide: true, serve: callPage,
		},
		{
			method: http.MethodGet, path: "/calls/{uuid}/whole", rule: access.Rule{Permission: access.ViewCalls}, params: []string{"leg", "m", "page"}, several: "leg",
			title: "ui.whole.title", wide: true, serve: wholePage,
		},
		{
			method: http.MethodGet, path: "/calls/{uuid}/analysis", rule: access.Rule{Permission: access.ViewCalls}, params: []string{"profile"},
			title: "ui.analysis.title", serve: analysisPage,
		},
		{
			method: http.MethodGet, path: "/findings", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.Search}, params: findingParams,
			title: "ui.findings.title", wide: true, navigation: &entry{order: 3, icon: "findings", keys: "g f"}, serve: findingsPage,
		},
		{
			method: http.MethodPost, path: "/calls/{uuid}/acknowledge", rule: access.Rule{Permission: access.Acknowledge}, records: []accesslog.Action{accesslog.FindingAcknowledge, accesslog.FindingUndo},
			form: acknowledgeFields, title: "ui.detail.title", serve: acknowledge,
		},
		{method: http.MethodPost, path: "/suppressions", rule: manageRules, form: suppressFields, title: "ui.rules.title", wide: true, serve: suppress},
		{method: http.MethodPost, path: "/suppressions/{id}/end", rule: manageRules, title: "ui.rules.title", serve: endSuppression},
		{method: http.MethodGet, path: "/calls/{uuid}/state", rule: access.Rule{Permission: access.ViewCalls}, passive: true, file: true, serve: callState},
		{
			method: http.MethodGet, path: "/calls/{uuid}/raw", rule: access.Rule{Permission: access.ViewRaw}, params: []string{"visit"},
			records: []accesslog.Action{accesslog.CallReadRaw}, file: true, serve: callRaw,
		},
		{
			method: http.MethodGet, path: "/calls/{uuid}/messages/{seq}", rule: access.Rule{Permission: access.ViewRaw},
			records: []accesslog.Action{accesslog.CallReadRaw}, title: "ui.detail.message.title", wide: true, serve: messagePage,
		},
		{
			method: http.MethodGet, path: "/compare", rule: access.Rule{Permission: access.ViewCalls}, params: []string{"a", "b", "all", "call"}, several: "call",
			records: []accesslog.Action{accesslog.CallReadRaw}, title: "ui.compare.title", wide: true, serve: comparePage,
		},
		{
			method: http.MethodGet, path: "/deep-searches", rule: access.Rule{Permission: access.DeepSearch}, params: deepFields,
			title: "ui.deep.title", wide: true, navigation: &entry{order: 5, icon: "deep", keys: "g d"}, serve: deepPage,
		},
		{
			method: http.MethodPost, path: "/deep-searches", rule: access.Rule{Permission: access.DeepSearch}, records: []accesslog.Action{accesslog.DeepSearchCreate}, form: deepFields,
			title: "ui.deep.title", wide: true, serve: createDeep,
		},
		{
			method: http.MethodGet, path: "/deep-searches/{id}", rule: access.Rule{Permission: access.DeepSearch}, records: []accesslog.Action{accesslog.DeepSearchMatches}, params: []string{"cursor"},
			title: "ui.deep.one", wide: true, serve: deepResult,
		},
		{
			method: http.MethodGet, path: "/deep-searches/{id}/state", rule: access.Rule{Permission: access.DeepSearch}, passive: true, params: []string{"cursor"},
			file: true, serve: deepState,
		},
		{
			method: http.MethodPost, path: "/deep-searches/{id}/cancel", rule: access.Rule{Permission: access.DeepSearch}, records: []accesslog.Action{accesslog.DeepSearchCancel},
			title: "ui.deep.one", wide: true, serve: cancelDeep,
		},
		{method: http.MethodPost, path: "/saved-searches", rule: access.Rule{Permission: access.ViewCalls}, form: savedFields, title: "ui.saved.title", wide: true, serve: createSaved},
		{method: http.MethodPost, path: "/saved-searches/{id}", rule: access.Rule{Permission: access.ViewCalls}, form: savedFields, title: "ui.saved.title", wide: true, serve: changeSaved},
		{method: http.MethodPost, path: "/saved-searches/{id}/delete", rule: access.Rule{Permission: access.ViewCalls}, title: "ui.saved.title", serve: deleteSaved},
		{method: http.MethodGet, path: "/nodes", rule: access.Rule{Permission: access.ViewCalls}, title: "ui.nodes.title", wide: true, navigation: &entry{order: 7, icon: "nodes", keys: "g n"}, serve: nodesPage},
		{method: http.MethodPost, path: "/nodes/enroll", rule: manageNodes, form: enrollFields, title: "ui.nodes.token.title", wide: true, serve: enroll},
		{method: http.MethodGet, path: "/nodes/hep-source", rule: manageNodes, params: hepFields, title: "ui.hep.title", wide: true, serve: hepPage},
		{method: http.MethodGet, path: "/nodes/{id}/revoke", rule: manageNodes, title: "ui.nodes.revoke.title", serve: revokePage},
		{method: http.MethodPost, path: "/nodes/{id}/revoke", rule: manageNodes, title: "ui.nodes.revoke.title", serve: revoke},
		{
			method: http.MethodGet, path: "/rules", rule: access.Rule{Permission: access.ViewCalls}, params: []string{"saved"},
			title: "ui.rules.title", wide: true, navigation: &entry{order: 9, icon: "rules", keys: "g r"}, serve: rulesPage,
		},
		{method: http.MethodPost, path: "/rules/confirm", rule: manageRules, form: confirmFields, title: "ui.rules.title", wide: true, serve: confirmRules},
		{method: http.MethodGet, path: "/rules/profiles", rule: manageRules, params: []string{"saved"}, title: "ui.profiles.title", serve: profilesPage},
		{method: http.MethodPost, path: "/rules/profiles", rule: manageRules, form: profileFields, title: "ui.profiles.title", serve: saveProfiles},
		{method: http.MethodGet, path: "/rules/{rule}", rule: manageRules, params: []string{"scope", "saved"}, title: "ui.rules.title", serve: rulePage},
		{method: http.MethodPost, path: "/rules/{rule}", rule: manageRules, form: ruleFields, title: "ui.rules.title", serve: saveRule},
		{
			method: http.MethodGet, path: "/quality", rule: access.Rule{Permission: access.ViewCalls}, params: mapParams,
			title: "ui.quality.title", wide: true, navigation: &entry{order: 4, icon: "quality", keys: "g q"}, serve: qualityPage,
		},
		{method: http.MethodGet, path: "/quality/trend", rule: access.Rule{Permission: access.ViewCalls}, params: trendParams, title: "ui.quality.trend", wide: true, serve: trendPage},
		{method: http.MethodGet, path: "/concurrency", rule: access.Rule{Permission: access.ViewCalls}, params: concurrencyParams, title: "ui.concurrency.title", wide: true, serve: concurrencyPage},
		{
			method: http.MethodGet, path: "/trunks", rule: access.Rule{Permission: access.ViewCalls}, params: []string{"saved"},
			title: "ui.trunks.title", wide: true, navigation: &entry{order: 8, icon: "trunks", keys: "g t"}, serve: trunksPage,
		},
		{method: http.MethodGet, path: "/trunks/edit", rule: manageSettings, params: []string{"trunk", "network"}, title: "ui.trunks.new", serve: trunkPage},
		{method: http.MethodPost, path: "/trunks", rule: manageSettings, form: trunkFields, most: 2 * definitions.MaxBytes, title: "ui.trunks.new", serve: saveTrunks},
		{
			method: http.MethodPost, path: "/trunks/preview", rule: manageSettings, records: []accesslog.Action{accesslog.Search}, form: trunkFields, most: 2 * definitions.MaxBytes,
			title: "ui.trunks.new", serve: previewTrunks,
		},
		{method: http.MethodGet, path: "/numbers", rule: manageSettings, params: []string{"saved"}, title: "ui.numbers.title", serve: numbersPage},
		{method: http.MethodPost, path: "/numbers", rule: manageSettings, form: trunkFields, most: 2 * definitions.MaxBytes, title: "ui.numbers.title", serve: saveTrunks},
		{
			method: http.MethodGet, path: "/correlation", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.Search}, params: linkParams,
			title: "ui.links.title", wide: true, navigation: &entry{order: 6, icon: "legs", keys: "g c"}, serve: linksPage,
		},
		{method: http.MethodPost, path: "/calls/{uuid}/links/{other}", rule: reviewLinks, form: reviewFields, title: "ui.detail.title", serve: saveReview},
		{method: http.MethodGet, path: "/correlation/settings", rule: manageCorrelation, params: []string{"saved"}, title: "ui.correlation.settings", wide: true, serve: correlationSettings},
		{method: http.MethodPost, path: "/correlation/settings", rule: manageCorrelation, form: correlationFields, most: 2 * definitions.MaxBytes, title: "ui.correlation.settings", wide: true, serve: saveCorrelation},
		{method: http.MethodGet, path: "/correlation/similarity", rule: manageCorrelation, params: []string{"saved"}, title: "ui.similarity.title", wide: true, serve: similarityPage},
		{method: http.MethodPost, path: "/correlation/similarity", rule: manageCorrelation, form: similarityFields, records: []accesslog.Action{accesslog.Search}, title: "ui.similarity.title", wide: true, serve: changeSimilarity},
		{method: http.MethodGet, path: "/system", rule: manageSettings, title: "ui.system.title", wide: true, navigation: &entry{order: 10, icon: "system"}, serve: systemPage},
		{
			method: http.MethodPost, path: "/sign-in", rule: public, monitoring: true, records: session, title: "ui.sign_in.title",
			form: []string{"token", "monitoring", "next", "zone"}, serve: signIn,
		},
		{method: http.MethodPost, path: "/sign-in/display", rule: public, monitoring: true, form: displayFields, title: "ui.sign_in.title", serve: chooseDisplay},
		{method: http.MethodGet, path: "/preferences", anyone: true, monitoring: true, params: []string{"saved"}, title: "ui.preferences.title", serve: preferencesPage},
		{method: http.MethodPost, path: "/preferences", anyone: true, monitoring: true, form: preferenceFields, title: "ui.preferences.title", serve: savePreferences},
		{method: http.MethodPost, path: "/sign-out", anyone: true, monitoring: true, records: session[1:], title: "ui.sign_out", serve: signOut},
		{method: http.MethodGet, path: "/about", anyone: true, monitoring: true, title: "ui.about.title", serve: aboutPage},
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
