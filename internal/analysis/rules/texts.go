// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import "github.com/peker-cloud/aztarn/internal/i18n"

// Text of a rule: keys of the message catalogs.
type Text struct {
	Name  string
	What  string // the condition, in a sentence
	Needs string // what must have been observed
}

// Texts of the rules, in the order of definitions.Rules.
var Texts = []Text{
	{i18n.Key("rule.media.one-way.name"), i18n.Key("rule.media.one-way.what"), i18n.Key("rule.media.one-way.needs")},
	{i18n.Key("rule.media.none.name"), i18n.Key("rule.media.none.what"), i18n.Key("rule.media.none.needs")},
	{i18n.Key("rule.media.loss.name"), i18n.Key("rule.media.loss.what"), i18n.Key("rule.media.loss.needs")},
	{i18n.Key("rule.media.jitter.name"), i18n.Key("rule.media.jitter.what"), i18n.Key("rule.media.jitter.needs")},
	{i18n.Key("rule.media.mos.name"), i18n.Key("rule.media.mos.what"), i18n.Key("rule.media.mos.needs")},
	{i18n.Key("rule.media.early-missing.name"), i18n.Key("rule.media.early-missing.what"), i18n.Key("rule.media.early-missing.needs")},
	{i18n.Key("rule.sdp.address-mismatch.name"), i18n.Key("rule.sdp.address-mismatch.what"), i18n.Key("rule.sdp.address-mismatch.needs")},
	{i18n.Key("rule.sdp.negotiation-failure.name"), i18n.Key("rule.sdp.negotiation-failure.what"), i18n.Key("rule.sdp.negotiation-failure.needs")},
	{i18n.Key("rule.sip.ack-timeout.name"), i18n.Key("rule.sip.ack-timeout.what"), i18n.Key("rule.sip.ack-timeout.needs")},
	{i18n.Key("rule.sip.retransmissions.name"), i18n.Key("rule.sip.retransmissions.what"), i18n.Key("rule.sip.retransmissions.needs")},
	{i18n.Key("rule.sip.auth-loop.name"), i18n.Key("rule.sip.auth-loop.what"), i18n.Key("rule.sip.auth-loop.needs")},
	{i18n.Key("rule.session.srd.name"), i18n.Key("rule.session.srd.what"), i18n.Key("rule.session.srd.needs")},
	{i18n.Key("rule.clock.offset-applied.name"), i18n.Key("rule.clock.offset-applied.what"), i18n.Key("rule.clock.offset-applied.needs")},
}

// Parameters are the names of the parameters.
var Parameters = map[string]string{
	"min_duration":     i18n.Key("rule.parameter.min_duration"),
	"min_duration_vad": i18n.Key("rule.parameter.min_duration_vad"),
	"max_loss_pct":     i18n.Key("rule.parameter.max_loss_pct"),
	"source":           i18n.Key("rule.parameter.source"),
	"min_packets":      i18n.Key("rule.parameter.min_packets"),
	"max_jitter_ms":    i18n.Key("rule.parameter.max_jitter_ms"),
	"min_mos":          i18n.Key("rule.parameter.min_mos"),
	"contact":          i18n.Key("rule.parameter.contact"),
	"min_count":        i18n.Key("rule.parameter.min_count"),
	"max_srd":          i18n.Key("rule.parameter.max_srd"),
	"max_offset_ms":    i18n.Key("rule.parameter.max_offset_ms"),
}

// Options are those of the parameter "source".
var Options = map[string]string{
	"network":  i18n.Key("rule.source.network"),
	"endpoint": i18n.Key("rule.source.endpoint"),
	"either":   i18n.Key("rule.source.either"),
}

// Reasons say why a rule was not evaluated.
var Reasons = map[string]string{
	"short":                   i18n.Key("rule.reason.short"),
	"not_answered":            i18n.Key("rule.reason.not_answered"),
	"no_media_point":          i18n.Key("rule.reason.no_media_point"),
	"not_covered":             i18n.Key("rule.reason.not_covered"),
	"one_direction_observed":  i18n.Key("rule.reason.one_direction_observed"),
	"node_dropped":            i18n.Key("rule.reason.node_dropped"),
	"partial_call":            i18n.Key("rule.reason.partial_call"),
	"on_hold":                 i18n.Key("rule.reason.on_hold"),
	"not_voice":               i18n.Key("rule.reason.not_voice"),
	"no_rtcp":                 i18n.Key("rule.reason.no_rtcp"),
	"codec_without_reference": i18n.Key("rule.reason.codec_without_reference"),
	"no_sdp":                  i18n.Key("rule.reason.no_sdp"),
	"pressure":                i18n.Key("rule.reason.pressure"),
	"overflow":                i18n.Key("rule.reason.overflow"),
	"failed":                  i18n.Key("rule.reason.failed"),
	"disabled":                i18n.Key("rule.reason.disabled"),
}
