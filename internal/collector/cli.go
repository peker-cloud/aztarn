// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func init() {
	cli.CollectorAdmin = func(ctx context.Context, socket string, req cli.AdminRequest) ([]byte, error) {
		r, err := adminRequest(&req)
		if err != nil {
			return nil, err
		}
		return admin.Query(ctx, socket, r)
	}
	cli.CollectorPrint = printReply
}

// adminRequest is the request of a command as the socket takes it. Both are
// the same JSON, so no field of a new command can be left out.
func adminRequest(req *cli.AdminRequest) (out admin.Request, err error) {
	b, err := json.Marshal(req)
	if err != nil {
		return out, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return out, d.Decode(&out)
}

// view is the catalog prefix of the human views.
const view = "cli.collector.view."

// printReply renders an admin reply for people in the user's language.
func printReply(env *cli.Env, cmd string, reply []byte) int {
	var (
		out string
		err error
	)
	switch cmd {
	case admin.CmdStatus:
		var s Status
		if err = json.Unmarshal(reply, &s); err == nil {
			out = RenderStatus(env.Loc, &s)
		}
	case admin.CmdTokenCreate:
		var t admin.TokenReply
		if err = json.Unmarshal(reply, &t); err == nil {
			out = RenderToken(env.Loc, &t)
		}
	case admin.CmdAgentList:
		var a admin.AgentsReply
		if err = json.Unmarshal(reply, &a); err == nil {
			out = RenderAgents(env.Loc, &a)
		}
	case admin.CmdAgentRevoke:
		var r admin.RevokeReply
		if err = json.Unmarshal(reply, &r); err == nil {
			out = env.Loc.T(view+"revoked", r.Node, stamp(r.RevokedAt)) + "\n"
		}
	case admin.CmdAPITokenCreate:
		var t admin.APITokenReply
		if err = json.Unmarshal(reply, &t); err == nil {
			out = RenderAPIToken(env.Loc, &t)
		}
	case admin.CmdAPITokenList:
		var a admin.APITokensReply
		if err = json.Unmarshal(reply, &a); err == nil {
			out = RenderAPITokens(env.Loc, &a)
		}
	case admin.CmdAPITokenRevoke:
		var r admin.APITokenRevokeReply
		if err = json.Unmarshal(reply, &r); err == nil {
			out = RenderAPITokenRevoked(env.Loc, &r)
		}
	case admin.CmdAPITokenRenew:
		var r admin.APITokenRenewReply
		if err = json.Unmarshal(reply, &r); err == nil {
			out = RenderAPITokenRenewed(env.Loc, &r)
		}
	case admin.CmdAPITokenPermissions:
		var r admin.APITokenPermissionsReply
		if err = json.Unmarshal(reply, &r); err == nil {
			out = RenderAPITokenPermissions(env.Loc, &r)
		}
	case admin.CmdAPITokenOwner:
		var r admin.APITokenOwnerReply
		if err = json.Unmarshal(reply, &r); err == nil {
			out = RenderAPITokenOwner(env.Loc, &r)
		}
	case admin.CmdUserList:
		var r admin.UsersReply
		if err = json.Unmarshal(reply, &r); err == nil {
			out = RenderUsers(env.Loc, &r)
		}
	case admin.CmdUserCreateAdmin, admin.CmdUserRecover, admin.CmdUserUnlock, admin.CmdUserDisable, admin.CmdUserEnable:
		var r admin.UserReply
		if err = json.Unmarshal(reply, &r); err == nil {
			out = RenderUser(env.Loc, cmd, &r)
		}
	case admin.CmdAlertList:
		var r admin.AlertsReply
		if err = json.Unmarshal(reply, &r); err == nil {
			out = RenderAlerts(env.Loc, &r)
		}
	case admin.CmdAlertTest:
		var r admin.AlertTestReply
		if err = json.Unmarshal(reply, &r); err == nil && r.Delivered {
			out = env.Loc.T(view+"alerts.delivered", r.Destination, r.Took) + "\n"
		} else if err == nil {
			out = env.Loc.T(view+"alerts.not_delivered", r.Destination, r.Took, r.Reason) + "\n"
		}
	case admin.CmdSignInTokens:
		var r admin.SignInTokensReply
		if err = json.Unmarshal(reply, &r); err == nil {
			out = RenderSignInTokens(env.Loc, &r)
		}
	default:
		out = string(reply) + "\n"
	}
	if err != nil {
		fmt.Fprintln(env.Stdout, string(reply))
		return cli.ExitOK
	}
	fmt.Fprint(env.Stdout, out)
	return cli.ExitOK
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

func yesNo(loc i18n.Localizer, v bool) string {
	if v {
		return loc.T(view + "yes")
	}
	return loc.T(view + "no")
}

// RenderStatus is the human status view. It states values with their
// caps; it judges nothing.
func RenderStatus(loc i18n.Localizer, s *Status) string {
	var b strings.Builder
	line := func(key string, args ...any) {
		b.WriteString(loc.T(view+key, args...))
		b.WriteByte('\n')
	}
	line("status.header", s.Version, (time.Duration(s.UptimeS) * time.Second).String(), yesNo(loc, s.Ready))
	if len(s.Failing) > 0 {
		line("status.failing", strings.Join(s.Failing, ", "))
	}
	line("status.agents", s.Agents.Connected, s.Agents.Enrolled, s.Agents.Revoked)
	line("status.calls", s.Calls.Active, s.Calls.Cap)
	line("status.write_queue", s.WriteQ.Bytes>>10, s.WriteQ.MaxBytes>>10, yesNo(loc, s.WriteQ.SinkReady))
	if st := s.Storage; st != nil {
		line("status.storage", st.Backend, loc.T(view+"storage."+st.State))
		if st.Bytes != nil {
			line("status.storage_size", *st.Bytes>>20, st.Days[storage.TypeCall], st.Days[storage.TypeDetail])
		}
		if st.FreePct != nil {
			line("status.storage_free", *st.FreePct, st.MinFreePct)
		}
		if st.MaxBytes > 0 {
			line("status.storage_max", st.MaxBytes>>20)
		}
		if st.PreparedUntil != "" {
			line("status.storage_prepared", st.PreparedUntil)
		}
		if st.WaitingArchive > 0 {
			line("status.storage_waiting", st.WaitingArchive)
		}
		if m := st.LastMaintenance; m != nil {
			line("status.storage_maintenance_"+m.Result, m.At.UTC().Format(time.RFC3339))
		}
	}
	if a := s.API; a != nil {
		line("status.api", a.Listen, yesNo(loc, a.Encrypted), a.Tokens, a.Connections, a.Streams)
		if len(a.DeepSearches) > 0 {
			var states []string
			for _, s := range slices.Sorted(maps.Keys(a.DeepSearches)) {
				states = append(states, fmt.Sprintf("%s %d", s, a.DeepSearches[s]))
			}
			line("status.api_deep_searches", strings.Join(states, ", "))
		}
		if a.CertificateNotAfter != nil {
			line("status.api_certificate", stamp(*a.CertificateNotAfter))
		}
		if a.CertificateError != "" {
			line("status.api_certificate_error", a.CertificateError)
		}
	}
	if u := s.UI; u != nil {
		line("status.ui", yesNo(loc, u.Enabled), u.Sessions["normal"], u.Sessions["monitoring"])
	}
	line("status.analysis", s.Analysis.Profile, s.Analysis.Version)
	if s.Analysis.Unreadable != "" {
		line("status.analysis_defaulted", s.Analysis.Unreadable)
	}
	if c := &s.Correlation; !c.Enabled {
		line("status.correlation_off")
	} else {
		line("status.correlation", c.Legs, float64(c.MemoryBytes)/(1<<20), c.MaxBytes>>20)
		if len(c.Links) > 0 {
			var found []string
			for _, m := range slices.Sorted(maps.Keys(c.Links)) {
				found = append(found, fmt.Sprintf("%s %d", m, c.Links[m]))
			}
			line("status.correlation_links", strings.Join(found, ", "))
		}
		if c.Pending != nil {
			line("status.correlation_pending", *c.Pending)
		}
		if c.SetAside > 0 {
			line("status.correlation_aside", c.SetAside)
		}
		for i := range c.Sources {
			p := &c.Sources[i]
			line("status.correlation_source", p.Name, loc.T(view+"platform."+p.State), stamp(p.Since), p.Linked)
			if p.Error != "" {
				line("status.correlation_source_error", p.Error)
			}
		}
	}
	if a := &s.Alerts; len(a.Rules) > 0 || len(a.Destinations) > 0 {
		enabled := 0
		for state, n := range a.Rules {
			if state != alerts.StateDisabled {
				enabled += n
			}
		}
		line("status.alerts", a.Active, a.Silenced, enabled, a.Rules[alerts.StateNotEvaluated])
		for i := range a.Destinations {
			d := &a.Destinations[i]
			line("status.alerts_destination", d.Name, d.Kind, loc.T(view+"destination."+d.State), maybe(d.Since), d.Queued, d.Dropped)
			if d.Error != "" {
				line("status.alerts_destination_error", d.Error)
			}
		}
	}
	if m := &s.Metrics; m.Names != "" {
		line("status.metrics", loc.T(view+"names."+m.Names))
		if m.PlainToken {
			line("status.metrics_plain")
		}
	}
	if len(s.HEP) > 0 {
		line("status.hep")
		for _, h := range s.HEP {
			line("status.hep_row", h.Name, h.Auth, loc.T(view+"state."+string(h.State)))
		}
	}
	if len(s.Events) > 0 {
		line("status.events")
		for _, e := range s.Events {
			line("status.event_row", stamp(e.At), e.Type, e.Subject, e.Value, e.Threshold, e.Unit)
		}
	}
	return b.String()
}

// RenderToken shows a new token once, with its expiry.
func RenderToken(loc i18n.Localizer, t *admin.TokenReply) string {
	var b strings.Builder
	if t.Node != "" {
		b.WriteString(loc.T(view+"token.header_node", t.Node))
	} else {
		b.WriteString(loc.T(view + "token.header"))
	}
	b.WriteString("\n\n  " + t.Token + "\n\n")
	b.WriteString(loc.T(view+"token.expires", stamp(t.ExpiresAt)) + "\n")
	b.WriteString(loc.T(view+"token.address", t.Address) + "\n")
	return b.String()
}

// RenderAgents is the agent list.
func RenderAgents(loc i18n.Localizer, a *admin.AgentsReply) string {
	if len(a.Agents) == 0 {
		return loc.T(view+"agents.none") + "\n"
	}
	var b strings.Builder
	b.WriteString(loc.T(view+"agents.header") + "\n")
	for _, x := range a.Agents {
		b.WriteString(loc.T(view+"agents.row", x.ID, loc.T(view+"state."+string(x.Connection)), stamp(x.CertNotAfter), yesNo(loc, x.Revoked), stamp(x.LastDataAt)))
		b.WriteByte('\n')
	}
	return b.String()
}

// apiTokenLimits are the limits of an API token, or that it has none.
func apiTokenLimits(loc i18n.Localizer, t *admin.APIToken) string {
	var out []string
	for _, x := range []struct {
		kind  string
		names []string
	}{{"tenant", t.Tenants}, {"trunk", t.Trunks}, {"node", t.Nodes}} {
		for _, n := range x.names {
			out = append(out, x.kind+":"+n)
		}
	}
	if len(out) == 0 {
		return loc.T(view + "api_token.no_limit")
	}
	return strings.Join(out, ", ")
}

func apiTokenOwner(loc i18n.Localizer, t *admin.APIToken) string {
	if t.Owner == nil {
		return loc.T(view + "api_token.no_owner")
	}
	return cmp.Or(t.Owner.Name, t.Owner.ID)
}

// RenderAPITokenOwner says to whom a token belongs now.
func RenderAPITokenOwner(loc i18n.Localizer, r *admin.APITokenOwnerReply) string {
	return loc.T(view+"api_token.owned", r.ID, r.Name, apiTokenOwner(loc, &r.APIToken)) + "\n" +
		loc.T(view+"api_token.owned.ended", r.Ended[access.EndedStreams], r.Ended[access.EndedDeepSearches]) + "\n"
}

func apiTokenPermissions(t *admin.APIToken) string {
	var out []string
	for _, p := range t.Permissions {
		out = append(out, string(p))
	}
	return strings.Join(out, ", ")
}

// writeAPIToken shows a token once, with what it allows.
func writeAPIToken(b *strings.Builder, loc i18n.Localizer, text string, t *admin.APIToken) {
	b.WriteString("\n\n  " + text + "\n\n")
	b.WriteString(loc.T(view+"api_token.id", t.ID) + "\n")
	b.WriteString(loc.T(view+"api_token.permissions", apiTokenPermissions(t)) + "\n")
	b.WriteString(loc.T(view+"api_token.limits", apiTokenLimits(loc, t)) + "\n")
	b.WriteString(loc.T(view+"api_token.owner", apiTokenOwner(loc, t)) + "\n")
	b.WriteString(loc.T(view+"api_token.expires", stamp(t.ExpiresAt)) + "\n")
}

// RenderAPITokenRenewed shows the new secret of a token, and what ended with
// the previous one.
func RenderAPITokenRenewed(loc i18n.Localizer, r *admin.APITokenRenewReply) string {
	var b strings.Builder
	b.WriteString(loc.T(view+"api_token.renewed", r.Name))
	writeAPIToken(&b, loc, r.Token, &r.APIToken)
	b.WriteString("\n" + loc.T(view+"api_token.previous", r.Ended[access.EndedSessions], r.Ended[access.EndedStreams]) + "\n")
	return b.String()
}

// RenderAPITokenPermissions shows what a token may do now and could before,
// and what ended with the permissions that are gone.
func RenderAPITokenPermissions(loc i18n.Localizer, r *admin.APITokenPermissionsReply) string {
	was := make([]string, len(r.Before))
	for i, p := range r.Before {
		was[i] = string(p)
	}
	return loc.T(view+"api_token.changed", r.ID, r.Name) + "\n" +
		loc.T(view+"api_token.permissions.before", strings.Join(was, ", ")) + "\n" +
		loc.T(view+"api_token.permissions.now", apiTokenPermissions(&r.APIToken)) + "\n" +
		loc.T(view+"api_token.changed.ended", r.Ended[access.EndedStreams], r.Ended[access.EndedDeepSearches]) + "\n"
}

// RenderAPIToken shows a new API token once, with what it allows.
func RenderAPIToken(loc i18n.Localizer, t *admin.APITokenReply) string {
	var b strings.Builder
	b.WriteString(loc.T(view+"api_token.header", t.Name))
	writeAPIToken(&b, loc, t.Token, &t.APIToken)
	if len(t.Nodes) > 0 {
		b.WriteString("\n" + loc.T(view+"api_token.scope") + "\n")
	}
	for _, n := range t.NotEnrolled {
		b.WriteString(loc.T(view+"api_token.not_enrolled", n) + "\n")
	}
	return b.String()
}

// RenderAPITokens is the list of API tokens. Those that expire soon are
// marked.
func RenderAPITokens(loc i18n.Localizer, a *admin.APITokensReply) string {
	if len(a.Tokens) == 0 {
		return loc.T(view+"api_tokens.none") + "\n"
	}
	var b strings.Builder
	b.WriteString(loc.T(view+"api_tokens.header") + "\n")
	for _, t := range a.Tokens {
		used := "-"
		if t.LastUsedAt != nil {
			used = stamp(*t.LastUsedAt)
		}
		b.WriteString(loc.T(view+"api_tokens.row", t.ID, t.Name, apiTokenOwner(loc, &t), loc.T(view+"api_tokens.state."+string(t.State)), apiTokenPermissions(&t), apiTokenLimits(loc, &t), stamp(t.CreatedAt), used, stamp(t.ExpiresAt)))
		if t.ExpiresSoon {
			b.WriteString("  " + loc.T(view+"api_tokens.soon"))
		}
		if t.Stopped != "" {
			b.WriteString("  " + loc.T(view+"api_tokens.stopped", loc.T("token.stopped."+t.Stopped)))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// RenderAPITokenRevoked confirms a revocation, with what it ended.
func RenderAPITokenRevoked(loc i18n.Localizer, r *admin.APITokenRevokeReply) string {
	var at time.Time
	if r.RevokedAt != nil {
		at = *r.RevokedAt
	}
	return loc.T(view+"api_token.revoked", r.ID, r.Name, stamp(at)) + "\n" +
		loc.T(view+"api_token.ended", r.Ended[access.EndedSessions], r.Ended[access.EndedStreams], r.Ended[access.EndedDeepSearches], r.Ended[access.EndedSaved], r.Ended[access.EndedPreferences]) + "\n"
}
