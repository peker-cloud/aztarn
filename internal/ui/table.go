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
	person := access.Rule{Person: true}
	public, session := access.Rule{Public: true}, []accesslog.Action{accesslog.SessionBegin, accesslog.SessionEnd}
	return []page{
		{method: http.MethodGet, path: "/", rule: access.Rule{Anyone: true}, monitoring: true, title: "ui.home.title", serve: home},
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
			method: http.MethodGet, path: "/calls/{uuid}", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.CallOpen}, params: []string{"m", "page"},
			title: "ui.detail.title", wide: true, serve: callPage,
		},
		{
			method: http.MethodGet, path: "/calls/{uuid}/whole", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.CallOpen}, params: []string{"leg", "m", "page"}, several: "leg",
			title: "ui.whole.title", wide: true, serve: wholePage,
		},
		{
			method: http.MethodGet, path: "/calls/{uuid}/analysis", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.CallOpen}, params: []string{"profile"},
			title: "ui.analysis.title", serve: analysisPage,
		},
		{
			method: http.MethodGet, path: "/findings", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.Search}, params: findingParams,
			title: "ui.findings.title", wide: true, navigation: &entry{order: 4, icon: "findings", keys: "g f"}, serve: findingsPage,
		},
		{
			method: http.MethodPost, path: "/calls/{uuid}/acknowledge", rule: access.Rule{Permission: access.Acknowledge}, records: []accesslog.Action{accesslog.FindingAcknowledge, accesslog.FindingUndo},
			form: acknowledgeFields, title: "ui.detail.title", serve: acknowledge,
		},
		{method: http.MethodPost, path: "/suppressions", rule: manageRules, form: suppressFields, title: "ui.rules.title", wide: true, serve: suppress},
		{method: http.MethodPost, path: "/suppressions/{id}/end", rule: manageRules, title: "ui.rules.title", serve: endSuppression},
		{method: http.MethodGet, path: "/calls/{uuid}/state", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.CallOpen}, passive: true, file: true, serve: callState},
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
			records: []accesslog.Action{accesslog.CallReadRaw, accesslog.CallOpen}, title: "ui.compare.title", wide: true, serve: comparePage,
		},
		{
			method: http.MethodGet, path: "/deep-searches", rule: access.Rule{Permission: access.DeepSearch}, params: deepFields,
			title: "ui.deep.title", wide: true, navigation: &entry{order: 6, icon: "deep", keys: "g d"}, serve: deepPage,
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
		{method: http.MethodGet, path: "/nodes", rule: access.Rule{Permission: access.ViewCalls}, title: "ui.nodes.title", wide: true, navigation: &entry{order: 8, icon: "nodes", keys: "g n"}, serve: nodesPage},
		{method: http.MethodPost, path: "/nodes/enroll", rule: manageNodes, form: enrollFields, title: "ui.nodes.token.title", wide: true, serve: enroll},
		{method: http.MethodGet, path: "/nodes/hep-source", rule: manageNodes, params: hepFields, title: "ui.hep.title", wide: true, serve: hepPage},
		{method: http.MethodGet, path: "/nodes/{id}/revoke", rule: manageNodes, title: "ui.nodes.revoke.title", serve: revokePage},
		{method: http.MethodPost, path: "/nodes/{id}/revoke", rule: manageNodes, title: "ui.nodes.revoke.title", serve: revoke},
		{
			method: http.MethodGet, path: "/rules", rule: access.Rule{Permission: access.ViewCalls}, params: []string{"saved"},
			title: "ui.rules.title", wide: true, navigation: &entry{order: 10, icon: "rules", keys: "g r"}, serve: rulesPage,
		},
		{method: http.MethodPost, path: "/rules/confirm", rule: manageRules, form: confirmFields, title: "ui.rules.title", wide: true, serve: confirmRules},
		{method: http.MethodGet, path: "/rules/profiles", rule: manageRules, params: []string{"saved"}, title: "ui.profiles.title", serve: profilesPage},
		{method: http.MethodPost, path: "/rules/profiles", rule: manageRules, form: profileFields, title: "ui.profiles.title", serve: saveProfiles},
		{method: http.MethodGet, path: "/rules/{rule}", rule: manageRules, params: []string{"scope", "saved"}, title: "ui.rules.title", serve: rulePage},
		{method: http.MethodPost, path: "/rules/{rule}", rule: manageRules, form: ruleFields, title: "ui.rules.title", serve: saveRule},
		{
			method: http.MethodGet, path: "/quality", rule: access.Rule{Permission: access.ViewCalls}, params: mapParams,
			title: "ui.quality.title", wide: true, navigation: &entry{order: 5, icon: "quality", keys: "g q"}, serve: qualityPage,
		},
		{method: http.MethodGet, path: "/quality/trend", rule: access.Rule{Permission: access.ViewCalls}, params: trendParams, title: "ui.quality.trend", wide: true, serve: trendPage},
		{method: http.MethodGet, path: "/concurrency", rule: access.Rule{Permission: access.ViewCalls}, params: concurrencyParams, title: "ui.concurrency.title", wide: true, serve: concurrencyPage},
		{
			method: http.MethodGet, path: "/trunks", rule: access.Rule{Permission: access.ViewCalls}, params: []string{"saved"},
			title: "ui.trunks.title", wide: true, navigation: &entry{order: 9, icon: "trunks", keys: "g t"}, serve: trunksPage,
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
			method: http.MethodGet, path: "/alerts", rule: access.Rule{Permission: access.ViewCalls}, params: alertFilterParams,
			title: "ui.alerts.title", wide: true, group: "alerts", navigation: &entry{order: 3, icon: "alerts", keys: "g e"}, serve: alertsPage,
		},
		{
			method: http.MethodGet, path: "/alerts/live", rule: access.Rule{Permission: access.ViewCalls}, passive: true, records: []accesslog.Action{accesslog.LiveSubscribe, accesslog.LiveEnd},
			params: alertFilterParams, file: true, serve: alertsLive,
		},
		{method: http.MethodGet, path: "/alerts/history", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.AlertView}, params: historyParams, title: "ui.alerts.history.title", wide: true, group: "alerts", serve: historyPage},
		{method: http.MethodGet, path: "/alerts/silences", rule: access.Rule{Permission: access.ViewCalls}, params: silenceParams, title: "ui.alerts.silences.title", wide: true, group: "alerts", serve: silencesPage},
		{method: http.MethodPost, path: "/alerts/silences", rule: silenceAlerts, form: silenceFields, many: silenceNames, title: "ui.alerts.silences.title", wide: true, serve: createSilence},
		{method: http.MethodPost, path: "/alerts/silences/{id}/end", rule: silenceAlerts, title: "ui.alerts.silences.title", wide: true, serve: endSilence},
		{method: http.MethodGet, path: "/alerts/rules", rule: readAlertRules, params: []string{"rule", "saved"}, title: "ui.alerts.rules.title", wide: true, group: "alerts", serve: alertRulesPage},
		{method: http.MethodPost, path: "/alerts/rules", rule: manageAlerts, form: alertFields, many: alertLists, title: "ui.alerts.rules.new", serve: saveAlertRule},
		{method: http.MethodGet, path: "/alerts/rules/edit", rule: manageAlerts, params: []string{"rule", "template", "type"}, title: "ui.alerts.rules.new", serve: alertRulePage},
		{method: http.MethodPost, path: "/alerts/rules/preview", rule: manageAlerts, records: []accesslog.Action{accesslog.Search}, form: alertFields, many: alertLists, title: "ui.alerts.rules.new", serve: previewAlertRule},
		{method: http.MethodPost, path: "/alerts/rules/{id}/action", rule: manageAlerts, form: []string{"version", "do"}, title: "ui.alerts.rules.title", wide: true, serve: actOnAlertRule},
		{method: http.MethodGet, path: "/alerts/setup", rule: manageAlerts, title: "ui.alerts.setup.title", serve: setupPage},
		{method: http.MethodPost, path: "/alerts/setup", rule: manageAlerts, form: []string{"version", "rule", "destination"}, many: []string{"rule", "destination"}, title: "ui.alerts.setup.title", serve: enableSystemRules},
		{method: http.MethodPost, path: "/alerts/setup/dismiss", rule: manageAlerts, form: []string{"version"}, title: "ui.alerts.setup.title", serve: dismissSetup},
		{method: http.MethodGet, path: "/alerts/destinations", rule: manageAlerts, title: "ui.alerts.destinations", group: "alerts", serve: destinationsPage},
		{method: http.MethodPost, path: "/alerts/destinations/{name}/test", rule: manageAlerts, title: "ui.alerts.destinations", serve: testDestination},
		{method: http.MethodGet, path: "/alerts/files/{name}", rule: manageAlerts, file: true, serve: integrationFile},
		{method: http.MethodGet, path: "/alerts/{id}", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.AlertView}, title: "ui.alerts.alert", wide: true, serve: alertPage},
		{
			method: http.MethodGet, path: "/correlation", rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.Search}, params: linkParams,
			title: "ui.links.title", wide: true, navigation: &entry{order: 7, icon: "legs", keys: "g c"}, serve: linksPage,
		},
		{method: http.MethodPost, path: "/calls/{uuid}/links/{other}", rule: reviewLinks, form: reviewFields, title: "ui.detail.title", serve: saveReview},
		{method: http.MethodGet, path: "/correlation/settings", rule: manageCorrelation, params: []string{"saved"}, title: "ui.correlation.settings", wide: true, serve: correlationSettings},
		{method: http.MethodPost, path: "/correlation/settings", rule: manageCorrelation, form: correlationFields, most: 2 * definitions.MaxBytes, title: "ui.correlation.settings", wide: true, serve: saveCorrelation},
		{method: http.MethodGet, path: "/correlation/similarity", rule: manageCorrelation, params: []string{"saved"}, title: "ui.similarity.title", wide: true, serve: similarityPage},
		{method: http.MethodPost, path: "/correlation/similarity", rule: manageCorrelation, form: similarityFields, records: []accesslog.Action{accesslog.Search}, title: "ui.similarity.title", wide: true, serve: changeSimilarity},
		{method: http.MethodGet, path: "/system", rule: manageSettings, title: "ui.system.title", wide: true, navigation: &entry{order: 11, icon: "system"}, serve: systemPage},
		{
			method: http.MethodPost, path: "/sign-in", rule: public, monitoring: true, records: session, title: "ui.sign_in.title",
			form: []string{"token", "name", "password", "with", "monitoring", "next", "zone"}, serve: signIn,
		},
		{method: http.MethodGet, path: "/sso/{name}", rule: public, params: []string{"next", "zone", "trial"}, title: "ui.sign_in.title", serve: goToProvider},
		{method: http.MethodGet, path: "/sso/{name}/callback", rule: public, records: session, params: []string{"code", "state", "error"}, foreign: true, title: "ui.sign_in.title", serve: comeBack},
		{method: http.MethodGet, path: "/sign-in/code", rule: person, setup: true, params: []string{"next"}, title: "ui.setup.code.title", serve: codePage},
		{method: http.MethodPost, path: "/sign-in/code", rule: person, setup: true, records: session, form: []string{"code", "next"}, title: "ui.setup.code.title", serve: enterCode},
		{method: http.MethodGet, path: "/sign-in/password", rule: person, setup: true, params: []string{"next"}, title: "ui.setup.password.title", serve: passwordPage},
		{method: http.MethodPost, path: "/sign-in/password", rule: person, setup: true, records: session, form: []string{"username", "new", "again", "next"}, title: "ui.setup.password.title", serve: enterPassword},
		{method: http.MethodGet, path: "/sign-in/enroll", rule: person, setup: true, params: []string{"next"}, title: "ui.setup.enroll.title", serve: enrollPage},
		{method: http.MethodPost, path: "/sign-in/enroll", rule: person, setup: true, records: session, form: []string{"code", "next"}, title: "ui.setup.enroll.title", serve: enterEnrolment},
		{method: http.MethodPost, path: "/sign-in/cancel", rule: person, setup: true, records: session[1:], title: "ui.sign_out", serve: signOut},
		{method: http.MethodGet, path: "/account", rule: person, params: []string{"saved"}, title: "ui.account.title", serve: accountPage},
		{method: http.MethodPost, path: "/account/password", rule: person, form: []string{"username", "current", "new", "again"}, title: "ui.account.title", serve: changePassword},
		{method: http.MethodGet, path: "/account/second-factor", rule: person, title: "ui.account.factor", serve: factorPage},
		{method: http.MethodPost, path: "/account/second-factor", rule: person, form: []string{"current", "code"}, title: "ui.account.factor", serve: setFactor},
		{method: http.MethodPost, path: "/account/second-factor/remove", rule: person, form: []string{"current"}, title: "ui.account.title", serve: removeFactor},
		{method: http.MethodPost, path: "/account/recovery-codes", rule: person, form: []string{"current"}, title: "ui.codes.title", serve: newCodes},
		{method: http.MethodPost, path: "/account/sessions/end", rule: person, records: session[1:], form: []string{"id"}, title: "ui.account.title", serve: endMySession},
		{method: http.MethodPost, path: "/account/tokens", rule: person, form: ownTokenFields, many: tokenLists, title: "ui.account.title", serve: createMyToken},
		{method: http.MethodGet, path: "/account/tokens/{id}", rule: person, params: []string{"saved"}, title: "ui.token.title", serve: myTokenPage},
		{method: http.MethodPost, path: "/account/tokens/{id}/action", rule: person, form: []string{"do", "ttl"}, title: "ui.token.title", serve: actOnMyToken},
		{method: http.MethodGet, path: "/users", rule: manageUsers, params: []string{"find", "state", "saved"}, title: "ui.users.title", wide: true, group: "access", navigation: &entry{order: 12, icon: "users", title: "ui.access.title"}, serve: usersPage},
		{method: http.MethodPost, path: "/users", rule: manageUsers, form: newUserFields, many: userLists, title: "ui.users.title", wide: true, serve: createUser},
		{method: http.MethodPost, path: "/users/sign-in-tokens", rule: manageUsers, form: []string{"state"}, title: "ui.users.title", wide: true, serve: setSignInTokens},
		{method: http.MethodGet, path: "/users/{id}", rule: manageUsers, params: []string{"saved"}, title: "ui.user.title", serve: userPage},
		{method: http.MethodPost, path: "/users/{id}", rule: manageUsers, form: changeUserFields, many: userLists, title: "ui.user.title", serve: changeUser},
		{method: http.MethodPost, path: "/users/{id}/action", rule: manageUsers, form: []string{"do"}, title: "ui.user.title", serve: actOnUser},
		{method: http.MethodGet, path: "/users/{id}/delete", rule: manageUsers, title: "ui.user.delete.title", serve: deletePage},
		{method: http.MethodPost, path: "/users/{id}/delete", rule: manageUsers, title: "ui.user.delete.title", serve: deleteUser},
		{method: http.MethodGet, path: "/tokens", rule: manageUsers, params: []string{"saved"}, title: "ui.tokens.title", wide: true, group: "access", serve: tokensPage},
		{method: http.MethodPost, path: "/tokens", rule: manageUsers, form: newTokenFields, many: tokenLists, title: "ui.tokens.title", wide: true, serve: createToken},
		{method: http.MethodGet, path: "/tokens/{id}", rule: manageUsers, params: []string{"saved", "owner"}, title: "ui.token.title", serve: tokenPage},
		{method: http.MethodPost, path: "/tokens/{id}/action", rule: manageUsers, form: []string{"do", "ttl"}, title: "ui.token.title", serve: actOnToken},
		{method: http.MethodPost, path: "/tokens/{id}/owner", rule: manageUsers, form: []string{"user"}, title: "ui.token.title", serve: giveToken},
		{method: http.MethodGet, path: "/tenants", rule: manageUsers, params: []string{"saved"}, title: "ui.tenants.title", wide: true, group: "access", serve: tenantsPage},
		{method: http.MethodGet, path: "/tenants/edit", rule: manageUsers, params: []string{"tenant"}, title: "ui.tenants.new", serve: tenantPage},
		{method: http.MethodPost, path: "/tenants", rule: manageUsers, form: tenantFields, many: tenantLists, most: 2 * definitions.MaxBytes, title: "ui.tenants.new", serve: saveTenant},
		{method: http.MethodPost, path: "/tenants/preview", rule: manageUsers, records: []accesslog.Action{accesslog.Search}, form: tenantFields, many: tenantLists, most: 2 * definitions.MaxBytes, title: "ui.tenants.new", serve: previewTenant},
		{method: http.MethodGet, path: "/roles", rule: manageUsers, params: []string{"like", "saved"}, title: "ui.roles.title", wide: true, group: "access", serve: rolesPage},
		{method: http.MethodPost, path: "/roles", rule: manageUsers, form: newRoleFields, many: roleLists, title: "ui.roles.title", wide: true, serve: createRole},
		{method: http.MethodGet, path: "/roles/{id}", rule: manageUsers, params: []string{"saved"}, title: "ui.role.title", serve: rolePage},
		{method: http.MethodPost, path: "/roles/{id}", rule: manageUsers, form: changeRoleFields, many: roleLists, title: "ui.role.title", serve: changeRole},
		{method: http.MethodPost, path: "/roles/{id}/delete", rule: manageUsers, title: "ui.role.title", serve: deleteRole},
		{
			method: http.MethodGet, path: "/sso", rule: manageUsers, records: []accesslog.Action{accesslog.SSOTest}, params: []string{"trial", "provider", "group", "saved"},
			title: "ui.sso.title", wide: true, group: "access", serve: ssoPage,
		},
		{method: http.MethodPost, path: "/sso-mappings", rule: manageUsers, form: newMappingFields, many: userLists, title: "ui.sso.title", wide: true, serve: createMapping},
		{method: http.MethodGet, path: "/sso-mappings/{id}", rule: manageUsers, params: []string{"saved"}, title: "ui.sso.mapping", serve: mappingPage},
		{method: http.MethodPost, path: "/sso-mappings/{id}", rule: manageUsers, form: changeMappingFields, many: userLists, title: "ui.sso.mapping", serve: changeMapping},
		{method: http.MethodPost, path: "/sso-mappings/{id}/delete", rule: manageUsers, title: "ui.sso.mapping", serve: deleteMapping},
		{method: http.MethodPost, path: "/sso-providers/{name}/test", rule: manageUsers, records: []accesslog.Action{accesslog.SSOTest}, form: []string{"name"}, title: "ui.sso.title", wide: true, serve: testProvider},
		{
			method: http.MethodGet, path: "/audit", rule: viewAudit, records: []accesslog.Action{accesslog.AuditSearch}, params: auditParams,
			title: "ui.audit.title", wide: true, navigation: &entry{order: 13, icon: "audit", keys: "g a"}, serve: auditPage,
		},
		{method: http.MethodGet, path: "/audit/export", rule: viewAudit, params: exportParams, file: true, serve: auditExport},
		{method: http.MethodPost, path: "/sign-in/display", rule: public, monitoring: true, form: displayFields, title: "ui.sign_in.title", serve: chooseDisplay},
		{method: http.MethodGet, path: "/preferences", rule: access.Rule{Anyone: true}, monitoring: true, params: []string{"saved"}, title: "ui.preferences.title", serve: preferencesPage},
		{method: http.MethodPost, path: "/preferences", rule: access.Rule{Anyone: true}, monitoring: true, form: preferenceFields, title: "ui.preferences.title", serve: savePreferences},
		{method: http.MethodPost, path: "/sign-out", rule: access.Rule{Anyone: true}, monitoring: true, records: session[1:], title: "ui.sign_out", serve: signOut},
		{method: http.MethodGet, path: "/about", rule: access.Rule{Anyone: true}, monitoring: true, title: "ui.about.title", serve: aboutPage},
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
