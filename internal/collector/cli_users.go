// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

func maybe(at *time.Time) string {
	if at == nil {
		return "-"
	}
	return stamp(*at)
}

// RenderUsers is the list of accounts.
func RenderUsers(loc i18n.Localizer, r *admin.UsersReply) string {
	if len(r.Users) == 0 {
		return loc.T(view+"users.none") + "\n"
	}
	var b strings.Builder
	b.WriteString(loc.T(view+"users.header") + "\n")
	for _, u := range r.Users {
		kind := loc.T(view + "users.kind." + string(u.Kind))
		if u.Provider != "" {
			kind += " (" + u.Provider + ")"
		}
		roles := strings.Join(u.Roles, ", ")
		if roles == "" {
			roles = "-"
		}
		b.WriteString(loc.T(view+"users.row", u.Name, kind, loc.T(view+"users.state."+string(u.State)), roles, userLimits(loc, &u.Limits), maybe(u.LastSignInAt)))
		if u.Pending != "" {
			b.WriteString("  " + loc.T(view+"users.pending"))
		}
		if u.LockedUntil != nil {
			b.WriteString("  " + loc.T(view+"users.waits", stamp(*u.LockedUntil)))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func userLimits(loc i18n.Localizer, l *accounts.Limits) string {
	if l.None() {
		return loc.T(view + "users.no_limits")
	}
	var out []string
	for _, x := range []struct {
		key  string
		list []string
	}{{"tenants", l.Tenants}, {"trunks", l.Trunks}, {"nodes", l.Nodes}} {
		if len(x.list) > 0 {
			out = append(out, loc.T(view+"users.limits."+x.key, strings.Join(x.list, ", ")))
		}
	}
	return strings.Join(out, "; ")
}

// RenderUser says what a command did with an account. A one-time password is
// shown only here.
func RenderUser(loc i18n.Localizer, cmd string, r *admin.UserReply) string {
	var b strings.Builder
	switch cmd {
	case admin.CmdUserCreateAdmin, admin.CmdUserRecover:
		key := "user.created"
		if cmd == admin.CmdUserRecover {
			key = "user.recovered"
		}
		b.WriteString(loc.T(view+key, r.Name) + "\n\n  " + r.OneTimePassword + "\n\n" + loc.T(view+"user.one_time", maybe(r.PasswordUntil)) + "\n")
	case admin.CmdUserUnlock:
		if !r.Waited {
			return loc.T(view+"user.no_wait", r.Name) + "\n"
		}
		b.WriteString(loc.T(view+"user.unlocked", r.Name) + "\n")
	case admin.CmdUserDisable:
		b.WriteString(loc.T(view+"user.disabled", r.Name) + "\n")
	case admin.CmdUserEnable:
		b.WriteString(loc.T(view+"user.enabled", r.Name) + "\n")
	}
	if r.Ended != nil {
		b.WriteString(loc.T(view+"user.ended", r.Ended[access.EndedSessions], r.Ended[access.EndedStreams], r.Ended[access.EndedDeepSearches]) + "\n")
	}
	return b.String()
}

// RenderSignInTokens says what a token opens in the web interface.
func RenderSignInTokens(loc i18n.Localizer, r *admin.SignInTokensReply) string {
	return loc.T(view+"sign_in.tokens."+string(r.State)) + "\n"
}
