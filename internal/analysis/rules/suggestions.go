// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Suggestion is what the catalog has for the findings of a version of a
// rule: possible causes and next checks. The rule is the only link, so a
// suggestion never depends on the call.
type Suggestion struct {
	Rule    string
	Version int
	Causes  []string // keys of the message catalogs
	Checks  []string
}

// Suggestions is the whole catalog.
var Suggestions = []Suggestion{
	{"media.one-way", 1, []string{i18n.Key("suggestion.media.one-way.1.cause1"), i18n.Key("suggestion.media.one-way.1.cause2"), i18n.Key("suggestion.media.one-way.1.cause3")}, []string{i18n.Key("suggestion.media.one-way.1.check1"), i18n.Key("suggestion.media.one-way.1.check2")}},
	{"media.none", 1, []string{i18n.Key("suggestion.media.none.1.cause1"), i18n.Key("suggestion.media.none.1.cause2")}, []string{i18n.Key("suggestion.media.none.1.check1"), i18n.Key("suggestion.media.none.1.check2")}},
	{"media.loss", 1, []string{i18n.Key("suggestion.media.loss.1.cause1"), i18n.Key("suggestion.media.loss.1.cause2")}, []string{i18n.Key("suggestion.media.loss.1.check1"), i18n.Key("suggestion.media.loss.1.check2")}},
	{"media.jitter", 1, []string{i18n.Key("suggestion.media.jitter.1.cause1"), i18n.Key("suggestion.media.jitter.1.cause2")}, []string{i18n.Key("suggestion.media.jitter.1.check1"), i18n.Key("suggestion.media.jitter.1.check2")}},
	{"media.mos", 1, []string{i18n.Key("suggestion.media.mos.1.cause1"), i18n.Key("suggestion.media.mos.1.cause2")}, []string{i18n.Key("suggestion.media.mos.1.check1"), i18n.Key("suggestion.media.mos.1.check2")}},
	{"media.early-missing", 1, []string{i18n.Key("suggestion.media.early-missing.1.cause1"), i18n.Key("suggestion.media.early-missing.1.cause2")}, []string{i18n.Key("suggestion.media.early-missing.1.check1")}},
	{"sdp.address-mismatch", 1, []string{i18n.Key("suggestion.sdp.address-mismatch.1.cause1"), i18n.Key("suggestion.sdp.address-mismatch.1.cause2")}, []string{i18n.Key("suggestion.sdp.address-mismatch.1.check1")}},
	{"sdp.negotiation-failure", 1, []string{i18n.Key("suggestion.sdp.negotiation-failure.1.cause1"), i18n.Key("suggestion.sdp.negotiation-failure.1.cause2")}, []string{i18n.Key("suggestion.sdp.negotiation-failure.1.check1")}},
	{"sip.ack-timeout", 1, []string{i18n.Key("suggestion.sip.ack-timeout.1.cause1"), i18n.Key("suggestion.sip.ack-timeout.1.cause2")}, []string{i18n.Key("suggestion.sip.ack-timeout.1.check1"), i18n.Key("suggestion.sip.ack-timeout.1.check2")}},
	{"sip.retransmissions", 1, []string{i18n.Key("suggestion.sip.retransmissions.1.cause1"), i18n.Key("suggestion.sip.retransmissions.1.cause2")}, []string{i18n.Key("suggestion.sip.retransmissions.1.check1")}},
	{"sip.auth-loop", 1, []string{i18n.Key("suggestion.sip.auth-loop.1.cause1"), i18n.Key("suggestion.sip.auth-loop.1.cause2")}, []string{i18n.Key("suggestion.sip.auth-loop.1.check1")}},
	{"session.srd", 1, []string{i18n.Key("suggestion.session.srd.1.cause1"), i18n.Key("suggestion.session.srd.1.cause2")}, []string{i18n.Key("suggestion.session.srd.1.check1")}},
	{"clock.offset-applied", 1, []string{i18n.Key("suggestion.clock.offset-applied.1.cause1")}, []string{i18n.Key("suggestion.clock.offset-applied.1.check1")}},
}

// SuggestionFor returns that of a finding, or nil if the version has none.
func SuggestionFor(rule string, version int) *Suggestion {
	if i := slices.IndexFunc(Suggestions, func(s Suggestion) bool { return s.Rule == rule && s.Version == version }); i >= 0 {
		return &Suggestions[i]
	}
	return nil
}
