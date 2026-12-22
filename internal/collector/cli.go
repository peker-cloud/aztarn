// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func init() {
	cli.CollectorAdmin = func(ctx context.Context, socket string, req cli.AdminRequest) ([]byte, error) {
		return admin.Query(ctx, socket, admin.Request{Cmd: req.Cmd, Node: req.Node, TTL: req.TTL, Address: req.Address})
	}
	cli.CollectorPrint = printReply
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
