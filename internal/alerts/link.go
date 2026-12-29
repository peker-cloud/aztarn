// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/query"
)

// margin is added around a range by the start of calls, whose ends have no
// margin.
const margin = time.Second

// behind is the search of the calls behind an alert, without its object,
// limits and time (contracts/rules.md, Calls behind an alert). The engine
// counts with it at the close of a call, so its number and that of the search
// are the same. counts is false where nothing is counted with it.
func behind(r *definitions.AlertRule, threshold *float64) (search string, counts bool) {
	p := &r.Parameters
	limit := func(field, op, unit string) string {
		if threshold == nil {
			return ""
		}
		return field + ":" + op + strconv.FormatFloat(*threshold, 'f', -1, 64) + unit
	}
	name := r.Type
	if m, ok := r.Measured(); ok {
		name = m.Name
	}
	compares := definitions.TypeOf(r.Type).Compares()
	switch name {
	case "asr", "ner", "ser", "seer":
		return "partial:no (code:none OR code:>=300)", true
	case "ineffective":
		return "partial:no (code:408 OR code:500 OR code:503 OR code:504)", true
	case "one_way":
		return "media:one_way", true
	case "no_media":
		return "media:no_media", true
	case "acd":
		return "code:200..299", true
	case "loss":
		if compares { // the threshold is a change, not a loss
			return "loss:>0", true
		}
		return limit("loss", ">", ""), true
	case "srd":
		if compares {
			return "srd:>=0ms", true
		}
		return limit("srd", ">", "s"), true
	case "jitter":
		if compares {
			return "jitter:>=0ms", true
		}
		return limit("jitter", ">", "ms"), true
	case "mos_p50":
		if compares {
			return "mos:>=1", true
		}
		return limit("mos", "<", ""), true
	case definitions.AlertCodes:
		var out []string
		for _, c := range p.Codes {
			if class, ok := strings.CutSuffix(c, "xx"); ok {
				c = class + "00.." + class + "99"
			}
			out = append(out, "code:"+c)
		}
		return join(out, " OR "), true
	case definitions.AlertFindings:
		out := "severity:" + p.FindingSeverity()
		if p.Finding != "" {
			out = "finding:" + p.Finding + " " + out
		}
		return out, true
	case definitions.AlertMediaInProgress:
		return "(finding:media.one-way OR finding:media.none)", false
	}
	return "", false // only the object
}

func join(list []string, with string) string {
	if len(list) == 1 {
		return list[0]
	}
	return "(" + strings.Join(list, with) + ")"
}

// fieldOf is the field of the search for a kind of object.
var fieldOf = map[string]string{definitions.ByTrunk: "trunk", definitions.ByNode: "node.first", definitions.ByTenant: "tenant", definitions.ByDestination: "destination"}

func named(kind string, names []string, live bool) string {
	field := fieldOf[kind]
	if live && kind == definitions.ByNode {
		field = "node" // the calls in progress are not counted under one yet
	}
	var out []string
	for _, n := range names {
		if n != "none" {
			n = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(n) + `"`
		}
		out = append(out, field+":"+n)
	}
	return join(out, " OR ")
}

// searchOf is the whole search of an alert: its object, the limits of its
// rule, and the calls behind its value.
func searchOf(r *definitions.AlertRule, o Object, calls string, live bool) string {
	var out []string
	l := &r.Limits
	if o.Kind != definitions.ByAll && o.Kind != KindSystem {
		out = append(out, named(o.Kind, []string{o.Name}, live))
	}
	for _, x := range []struct {
		kind  string
		names []string
	}{{definitions.ByTenant, l.Tenants}, {definitions.ByTrunk, l.Trunks}, {definitions.ByNode, l.Nodes}, {definitions.ByDestination, l.Destinations}} {
		if len(x.names) > 0 && x.kind != o.Kind && !(live && x.kind == definitions.ByDestination) {
			out = append(out, named(x.kind, x.names, live))
		}
	}
	if l.Query != "" {
		out = append(out, "("+l.Query+")")
	}
	if calls != "" {
		out = append(out, calls)
	}
	text := strings.Join(out, " ")
	place := query.Calls
	if live {
		place = query.Live
	}
	if q, err := query.Parse(text, place); err == nil {
		return q.String() // without the parentheses that say nothing
	}
	return text
}

// times are those of the calls in a window.
type times struct {
	first, last time.Time // earliest start and latest end; zero without calls
	since       time.Time // when the window begins
	now         time.Time
}

// linkOf makes the link of an alert about calls.
func linkOf(r *definitions.AlertRule, o Object, calls string, t times) Link {
	switch r.Basis() {
	case definitions.BasisNow:
		return Link{Kind: LinkLive, Query: searchOf(r, o, calls, true)}
	case definitions.BasisStarted:
		from := t.since
		if r.Type == definitions.AlertNoCalls {
			from = t.now.Add(-2 * time.Hour)
		}
		return Link{Kind: LinkSearch, Query: searchOf(r, o, calls, false), From: from.UTC().Truncate(time.Second), To: t.now.UTC().Truncate(time.Second).Add(time.Second)}
	}
	out := Link{Kind: LinkSearch, From: t.since, To: t.now}
	ended := []time.Time{t.since, t.now}
	if !t.first.IsZero() {
		out.From, ended[1] = t.first.Add(-margin), t.last
		out.To = t.last.Add(margin)
	}
	out.From, out.To = out.From.UTC().Truncate(time.Second), out.To.UTC().Truncate(time.Second).Add(time.Second)
	at := func(t time.Time) string { return `"` + t.UTC().Format("2006-01-02T15:04:05.999999Z07:00") + `"` }
	out.Query = strings.TrimSpace(searchOf(r, o, calls, false) + " ended:" + at(ended[0]) + ".." + at(ended[1]))
	return out
}

// Path is the page of the link, within the installation.
func (l Link) Path() string {
	v := url.Values{}
	switch l.Kind {
	case LinkNode:
		return "/nodes"
	case LinkState:
		return "/system"
	case LinkLive:
		v.Set("q", l.Query)
		return "/live?" + v.Encode()
	case LinkSearch:
		v.Set("q", l.Query)
		v.Set("from", l.From.Format(time.RFC3339))
		v.Set("to", l.To.Format(time.RFC3339))
		return "/search?" + v.Encode()
	}
	return ""
}

// Counted tells whether the value of an alert is of calls.
func (a *Alert) Counted() bool { return a.Basis != definitions.BasisState && a.Basis != "" }
