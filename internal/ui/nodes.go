// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// Nodes (FR-014): the list, a new agent, a HEP source, and revoking.

var manageNodes = access.Rule{Permission: access.ManageNodes, Whole: true}

// may tells whether this person can open what has a rule.
func (q *request) may(r access.Rule) bool {
	_, err := access.Decide(q.Who, r)
	return err == nil
}

func nodesPage(q *request) error { return q.nodesView(http.StatusOK, url.Values{}, nil) }

// nodesView is the list and the form of a new agent. With x it says why no
// token was made, and the form has what was sent.
func (q *request) nodesView(status int, v url.Values, x *api.Refusal) error {
	list := q.Nodes().Nodes
	manage := q.may(manageNodes)
	var body []html.Part
	if x != nil {
		body = append(body, html.Div(html.ID("why"), html.Role("alert"), q.why(x)))
	}
	head := []html.Part{html.H2(html.ID("nodes-count"), html.T("ui.nodes.count", q.format.Number(int64(len(list)))))}
	head = append(head, html.A(html.Class("button"), html.Href(q.to("/nodes")), html.Icon("refresh"), html.T("ui.nodes.again")))
	if manage {
		head = append(head,
			html.A(html.Class("button"), html.ID("add-hep"), html.Href(q.to("/nodes/hep-source")), html.Icon("plus"), html.T("ui.nodes.add_hep")),
			html.Details(html.ID("add-agent"), html.If(x != nil, html.Open), html.Summary(html.Class("button"), html.Icon("plus"), html.T("ui.nodes.add_agent")), q.enrollForm(v, x != nil)),
		)
	}
	table := html.Div(html.Class("empty"), html.P(html.T("ui.nodes.none")))
	if len(list) > 0 {
		table = q.nodeTable(list, manage)
	}
	body = append(body, html.Div(html.Class("card"), html.Header(head...), table))
	return q.show(status, view{title: html.T("ui.nodes.title"), body: body})
}

func col(t html.Text) html.Node { return html.Th(html.Scope("col"), t) }

func colNumber(t html.Text) html.Node { return html.Th(html.Scope("col"), html.Class("number"), t) }

func (q *request) nodeTable(list []api.Node, manage bool) html.Node {
	f := q.format
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "nodes-count"), html.Table(
		html.ID("nodes"), html.Aria("labelledby", "nodes-count"),
		html.THead(html.Tr(
			col(html.T("ui.nodes.name")), col(html.T("ui.nodes.input")), col(html.T("ui.nodes.state")), col(html.T("ui.nodes.last")), colNumber(html.T("ui.nodes.clock")),
			colNumber(html.T("ui.nodes.drops")), col(html.T("ui.nodes.certificate")), html.If(manage, col(html.T("ui.nodes.actions"))),
		)),
		html.TBody(html.Each(list, func(n api.Node) html.Node {
			state := []html.Part{html.Span(html.Class("dot" + map[bool]string{false: " off"}[here(n.Connection)])), html.Data(" "), connection(n.Connection)}
			if n.RevokedAt != nil {
				state = append(state, html.Span(html.Class("caption block"), html.Data(f.Time(*n.RevokedAt))))
			}
			offset, source := q.nodeClock(n.Clock)
			action := html.Part(nil)
			if n.Kind == nodes.KindAgent && n.RevokedAt == nil {
				action = html.A(html.Class("button"), html.Href(q.to("/nodes/{id}/revoke", n.ID)), html.T("ui.nodes.revoke"), html.Span(html.Class("unseen"), html.Data(" "+n.ID)))
			}
			return html.Tr(
				html.Td(html.B(html.Data(n.ID))), html.Td(input(&n)), html.Td(state...),
				html.Td(html.Class("time"), known(n.LastDataAt, f.Time)),
				html.Td(html.Class("number"), offset, html.Span(html.Class("caption block"), source)), html.Td(html.Class("number"), q.nodeDrops(n.Drops)),
				html.Td(html.Class("time"), known(n.CertificateExpiresAt, f.Time)), html.If(manage, html.Td(action)),
			)
		})),
	))
}

// input is how the data of a node arrives.
func input(n *api.Node) html.Node {
	what, how := html.T("ui.nodes.input.agent"), html.T("ui.nodes.auth.certificate")
	if n.Kind == nodes.KindHEP {
		what = html.T("ui.nodes.input.hep")
		how = html.T("ui.nodes.auth.key")
		if n.Auth == nodes.AuthNone {
			how = html.T("ui.nodes.auth.none")
		}
	}
	return html.Group(what, html.Span(html.Class("caption block"), how))
}

// nodeClock is the offset of the clock of a node, and how it is known.
func (q *request) nodeClock(c *api.Correction) (offset, source html.Node) {
	if c == nil {
		return absent(), html.T("ui.nodes.clock.none")
	}
	offset = html.Data(cmp.Or(q.shift(time.Duration(c.OffsetNS)), "0 ms"))
	switch deref(c.Source) {
	case "measured":
		return offset, html.T("ui.detail.clock.measured")
	case "estimated":
		return offset, html.T("ui.nodes.clock.estimated", cmp.Or(deref(c.EstimatedAgainst), "–"), q.format.Percent(100*c.Confidence))
	}
	return absent(), html.T("ui.nodes.clock.none")
}

// nodeDrops is what a node dropped, with each reason by its name in the
// metrics.
func (q *request) nodeDrops(drops map[string]uint64) html.Node {
	var all uint64
	var by []string
	for _, why := range slices.Sorted(maps.Keys(drops)) {
		if n := drops[why]; n > 0 {
			all += n
			by = append(by, why+" "+q.format.Number(int64(n)))
		}
	}
	if len(by) == 0 {
		return html.Data(q.format.Number(0))
	}
	return html.Group(html.Data(q.format.Number(int64(all))), html.Span(html.Class("caption block"), html.Data(strings.Join(by, ", "))))
}

// textField is a field with its name over it, and what it is for below.
func textField(id string, label, about html.Text, value string, more ...html.Part) html.Node {
	return html.Div(
		html.Class("field about"), html.Label(html.For(id), label),
		html.Input(append([]html.Part{html.ID(id), html.Name(id), html.Type("text"), html.Value(value), html.AutoComplete("off"), html.Aria("describedby", id+"-about")}, more...)...),
		html.P(html.ID(id+"-about"), html.Class("caption"), about),
	)
}

// enrollFields are those of the form of a new agent.
var enrollFields = []string{"node", "address", "ttl"}

// reached is host:port of a listener as others reach it: when the
// configuration does not name the host, it is the one that the browser used.
func (q *request) reached(address string) string {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return ""
	}
	if ip, err := netip.ParseAddr(host); host == "" || err == nil && ip.IsUnspecified() {
		host = q.r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
	}
	return net.JoinHostPort(host, port)
}

func (q *request) enrollForm(v url.Values, sent bool) html.Node {
	setup := q.Setup()
	address := v.Get("address")
	if !sent {
		address = q.reached(setup.AgentAddress)
	}
	ttl := []html.Part{html.ID("ttl"), html.Name("ttl")}
	for _, d := range slices.Compact(slices.Sorted(slices.Values([]time.Duration{time.Hour, 24 * time.Hour, 7 * 24 * time.Hour, 30 * 24 * time.Hour, setup.TokenTTL}))) {
		text := query.LastText(d)
		ttl = append(ttl, html.Option(html.Value(text), html.If(text == cmp.Or(v.Get("ttl"), query.LastText(setup.TokenTTL)), html.Selected), html.Data(text)))
	}
	return html.Form(
		html.Class("form"), html.ID("enroll"), html.Method("post"), html.Action(q.to("/nodes/enroll")),
		html.P(html.Class("secondary"), html.T("ui.nodes.enroll.about")),
		html.Div(
			html.Class("line top"),
			textField("node", html.T("ui.nodes.enroll.node"), html.T("ui.nodes.enroll.node.about"), v.Get("node"), html.MaxLength(64)),
			textField("address", html.T("ui.nodes.enroll.address"), html.T("ui.nodes.enroll.address.about"), address, html.Required),
			html.Div(html.Class("field"), html.Label(html.For("ttl"), html.T("ui.nodes.enroll.ttl")), html.Select(ttl...)),
		),
		html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.nodes.enroll.submit"))),
	)
}

// enroll shows the command with the token. It is the only answer to an
// action that is not another page: the token is nowhere else, so reloading
// asks for another one.
func enroll(q *request) error {
	f := q.form
	t, err := q.CreateEnrollmentToken(api.EnrollmentRequest{Node: strings.TrimSpace(f.Get("node")), TTL: f.Get("ttl"), Address: strings.TrimSpace(f.Get("address"))})
	if err != nil {
		if errcode.Is(err, errcode.APIUnauthenticated) {
			return err
		}
		x := q.refusal(err)
		return q.nodesView(x.Status, f, &x)
	}
	who := html.T("ui.nodes.token.any")
	if t.Node != nil {
		who = html.T("ui.nodes.token.node", *t.Node)
	}
	return q.show(http.StatusOK, view{title: html.T("ui.nodes.token.title"), body: []html.Part{
		notice("notice-level", "key", html.P(html.B(html.T("ui.nodes.token.once"))), html.P(html.T("ui.nodes.token.until", q.format.Time(t.ExpiresAt)))),
		html.Div(
			html.Class("card"), html.Header(html.H2(html.ID("command-title"), html.T("ui.nodes.token.run")), copyButton("command")),
			html.Div(
				html.Class("body form"),
				html.Pre(html.Class("raw"), html.ID("command"), html.Reached(), html.Role("region"), html.Aria("labelledby", "command-title"), html.DataAttr("once", ""),
					html.Data(shell("sudo", "aztarn", "agent", "enroll", "--collector", t.Address, "--token", t.Token))),
				html.P(who), html.P(html.Class("caption"), html.T("ui.nodes.token.id", t.TokenID)),
			),
		),
		html.P(html.A(html.Class("button"), html.Href(q.to("/nodes")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.nodes.back"))),
	}})
}

func copyButton(id string) html.Node {
	return html.Button(html.Type("button"), html.DataAttr("copy", id), html.Icon("copy"), html.T("ui.copy"))
}

// plain are the words that a shell takes as they are.
var plain = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`) })

// quoted is a word for the shell of Linux.
func quoted(s string) string {
	if plain().MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shell(words ...string) string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = quoted(w)
	}
	return strings.Join(out, " ")
}

// agent finds an agent that can be revoked, or was.
func (q *request) agent() (*api.Node, error) {
	for _, n := range q.Nodes().Nodes {
		if n.ID == q.vars["id"] && n.Kind == nodes.KindAgent {
			return &n, nil
		}
	}
	return nil, errcode.New(errcode.APINotFound)
}

func revokePage(q *request) error {
	n, err := q.agent()
	if err != nil {
		return err
	}
	back := html.A(html.Class("button"), html.Href(q.to("/nodes")), html.DataAttr("key", "Escape"), html.T("ui.nodes.revoke.no"))
	about := []html.Part{html.Class("body form"), html.Dl(
		html.Class("pairs"), html.Dt(html.T("ui.nodes.state")), html.Dd(connection(n.Connection)), html.Dt(html.T("ui.nodes.last")), html.Dd(known(n.LastDataAt, q.format.Time)),
	)}
	if n.RevokedAt != nil {
		about = append(about, html.P(html.T("ui.nodes.revoked.already", q.format.Time(*n.RevokedAt))), html.P(back))
	} else {
		about = append(about, html.P(html.T("ui.nodes.revoke.what")), q.usedByAlerts(definitions.ByNode, n.ID), html.Form(
			html.Class("actions"), html.ID("revoke"), html.Method("post"), html.Action(q.to("/nodes/{id}/revoke", n.ID)),
			html.Button(html.Type("submit"), html.Class("danger"), html.T("ui.nodes.revoke.yes", n.ID)), back,
		))
	}
	return q.show(http.StatusOK, view{title: html.T("ui.nodes.revoke.title"), body: []html.Part{
		html.Div(html.Class("card"), html.Header(html.H2(html.ID("node"), html.Data(n.ID))), html.Div(about...)),
	}})
}

func revoke(q *request) error {
	if _, err := q.RevokeNode(q.vars["id"]); err != nil {
		return err
	}
	return q.redirect(q.to("/nodes"))
}

// A HEP source. The page writes what to run and what to add to the
// configuration, and changes nothing. The key is made by the script in the
// browser: the server neither makes it nor gets it.

var hepFields = []string{"name", "addresses", "id", "interface", "server", "transport", "no_key"}

// keyHere stands for the key until the script, or a person, puts one.
const keyHere = "KEY"

// The words before a key.
const (
	writeKey = `printf '%s\n' `
	keyFlag  = " -hp "
)

// hepPorts are those of the examples of the guide, for a listener that is
// turned off.
var hepPorts = map[string]string{"udp": "9064", "tcp": "9064", "tls": "9065"}

type hepForm struct {
	name, addresses, id, device, server, transport string
	noKey                                          bool

	prefixes []string
	capture  uint64
}

func (q *request) hepListener(transport string) string {
	s := q.Setup()
	return map[string]string{"udp": s.HEPUDP, "tcp": s.HEPTCP, "tls": s.HEPTLS}[transport]
}

// check reads the values, and says which one cannot be used.
func (f *hepForm) check() error {
	wrong := func(why errcode.Text) error { return errcode.New(errcode.APIRequestInvalid, why) }
	if !config.ValidSourceName(f.name) {
		return wrong(errcode.Say("hep_source.error.name"))
	}
	for _, a := range strings.FieldsFunc(f.addresses, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		p, err := netip.ParsePrefix(a)
		if ip, e := netip.ParseAddr(a); e == nil && ip.Zone() == "" {
			p, err = netip.PrefixFrom(ip, ip.BitLen()), nil
		}
		if err != nil {
			return wrong(errcode.Say("hep_source.error.address", a))
		}
		if !slices.Contains(f.prefixes, p.Masked().String()) {
			f.prefixes = append(f.prefixes, p.Masked().String())
		}
	}
	if len(f.prefixes) == 0 {
		return wrong(errcode.Say("hep_source.error.no_address"))
	}
	var err error
	if f.capture, err = strconv.ParseUint(f.id, 10, 32); err != nil || f.capture == 0 {
		return wrong(errcode.Say("hep_source.error.id"))
	}
	if f.device == "" || strings.ContainsFunc(f.device, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return wrong(errcode.Say("hep_source.error.interface"))
	}
	if host, port, err := net.SplitHostPort(f.server); err != nil || host == "" || port == "" {
		return wrong(errcode.Say("node.error.address"))
	}
	if hepPorts[f.transport] == "" {
		return wrong(errcode.Say("hep_source.error.transport"))
	}
	return nil
}

func hepPage(q *request) error {
	v := q.params
	f := hepForm{
		name: strings.TrimSpace(v.Get("name")), addresses: strings.TrimSpace(v.Get("addresses")), id: cmp.Or(strings.TrimSpace(v.Get("id")), "2001"), device: cmp.Or(strings.TrimSpace(v.Get("interface")), "any"),
		server: strings.TrimSpace(v.Get("server")), transport: cmp.Or(v.Get("transport"), "udp"), noKey: v.Get("no_key") == "1",
	}
	listener := q.hepListener(f.transport)
	if f.server == "" {
		f.server = q.reached(cmp.Or(listener, ":"+cmp.Or(hepPorts[f.transport], "9064")))
	}
	if len(v) == 0 {
		return q.show(http.StatusOK, view{title: html.T("ui.hep.title"), body: []html.Part{q.hepFields(&f)}})
	}
	if err := f.check(); err != nil {
		x := q.refusal(err)
		return q.show(x.Status, view{title: html.T("ui.hep.title"), body: []html.Part{html.Div(html.ID("why"), html.Role("alert"), q.why(&x)), q.hepFields(&f)}})
	}
	return q.show(http.StatusOK, view{title: html.T("ui.hep.title"), script: "hep.js", body: append(
		[]html.Part{notice("", "about", html.P(html.ID("nothing-made"), html.T("ui.hep.nothing")))}, append(q.hepSteps(&f, listener), q.hepFields(&f))...,
	)})
}

func (q *request) hepFields(f *hepForm) html.Node {
	option := func(value string, t html.Text) html.Node {
		return html.Option(html.Value(value), html.If(f.transport == value, html.Selected), t)
	}
	return html.Form(
		html.Class("card body form"), html.ID("hep-form"), html.Method("get"), html.Action(q.to("/nodes/hep-source")),
		html.P(html.Class("secondary"), html.T("ui.hep.about")),
		html.Div(
			html.Class("line top"),
			textField("name", html.T("ui.hep.name"), html.T("ui.hep.name.about"), f.name, html.Required, html.MaxLength(64)),
			textField("addresses", html.T("ui.hep.addresses"), html.T("ui.hep.addresses.about"), f.addresses, html.Required),
			textField("id", html.T("ui.hep.id"), html.T("ui.hep.id.about"), f.id, html.InputMode("numeric")),
		),
		html.Div(
			html.Class("line top"),
			html.Div(html.Class("field about"), html.Label(html.For("transport"), html.T("ui.hep.transport")),
				html.Select(html.ID("transport"), html.Name("transport"), html.Aria("describedby", "transport-about"),
					option("udp", html.T("ui.hep.transport.udp")), option("tcp", html.T("ui.hep.transport.tcp")), option("tls", html.T("ui.hep.transport.tls"))),
				html.P(html.ID("transport-about"), html.Class("caption"), html.T("ui.hep.transport.about"))),
			textField("server", html.T("ui.hep.server"), html.T("ui.hep.server.about"), f.server),
			textField("interface", html.T("ui.hep.interface"), html.T("ui.hep.interface.about"), f.device),
		),
		html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("no_key"), html.Value("1"), html.If(f.noKey, html.Checked)), html.T("ui.hep.no_key")),
		html.Div(
			html.Class("actions"), html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.hep.submit")),
			html.A(html.Class("button"), html.Href(q.to("/nodes")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.nodes.back")),
		),
	)
}

// hepSteps are what to do, in order: the key, the configuration of the
// collector, and the command of heplify.
func (q *request) hepSteps(f *hepForm, listener string) []html.Part {
	key := html.Span(html.DataAttr("secret", ""), html.DataAttr("once", ""), html.Data(keyHere))
	keyFile := "/etc/aztarn/hep-" + f.name + ".key"
	block := func(id string, title html.Text, about html.Part, text ...html.Part) html.Node {
		return html.Div(
			html.Class("card"), html.Header(html.H2(html.ID(id+"-title"), title), copyButton(id)),
			html.Div(html.Class("body form"), about,
				html.Pre(append([]html.Part{html.Class("raw"), html.ID(id), html.Reached(), html.Role("region"), html.Aria("labelledby", id+"-title")}, text...)...)),
		)
	}
	var out []html.Part
	if !f.noKey {
		out = append(out, block(
			"key-file", html.T("ui.hep.step.key"), html.Group(
				html.P(html.ID("key-made"), html.Hidden, html.T("ui.hep.key.made")),
				html.NoScript(html.P(html.T("ui.hep.key.without", keyHere), html.Data(" "), html.Code(html.Data(shell("openssl", "rand", "-hex", "24"))))),
			),
			html.Data(writeKey), key, html.Data(" | "+shell("sudo", "install", "-m", "0600", "-o", "aztarn", "-g", "aztarn", "/dev/stdin", keyFile)),
		))
	}

	var y strings.Builder
	y.WriteString("hep:\n")
	if listener == "" {
		fmt.Fprintf(&y, "  listen:\n    %s: \":%s\"\n", f.transport, hepPorts[f.transport])
	}
	list := make([]string, len(f.prefixes))
	for i, p := range f.prefixes {
		list[i] = strconv.Quote(p)
	}
	fmt.Fprintf(&y, "  sources:\n    - name: %q\n      addresses: [%s]\n      node_ids: [%d]\n", f.name, strings.Join(list, ", "), f.capture)
	action := "reload"
	if f.noKey {
		y.WriteString("      no_key: true\n")
	} else {
		fmt.Fprintf(&y, "      key_file: %q\n", keyFile)
	}
	about := html.T("ui.hep.step.config.reload")
	if listener == "" {
		about, action = html.T("ui.hep.step.config.restart"), "restart"
	}
	out = append(out, block("config", html.T("ui.hep.step.config"), html.Group(
		html.P(about, html.Data(" "), html.Code(html.Data(shell("sudo", "systemctl", action, "aztarn-collector")))),
	), html.Data(y.String())))

	command := []html.Part{html.Data(shell("sudo", "heplify", "-i", f.device, "-m", "SIPRTCP", "-hs", f.server, "-hi", strconv.FormatUint(f.capture, 10), "-nt", f.transport))}
	if !f.noKey {
		command = append(command, html.Data(keyFlag), key)
	}
	var remarks []html.Part
	switch {
	case f.transport == "tls" && q.Setup().HEPInternalCA:
		remarks = append(remarks, html.P(html.T("ui.hep.tls.internal")))
	case f.transport == "tls":
		remarks = append(remarks, html.P(html.T("ui.hep.tls.own")))
	case !f.noKey:
		remarks = append(remarks, html.P(html.T("ui.hep.readable")))
	}
	if f.noKey {
		remarks = append(remarks, html.P(html.T("ui.hep.no_key.about")))
	}
	out = append(out, block("command", html.T("ui.hep.step.command"), html.Div(append([]html.Part{html.Class("form")}, remarks...)...), command...))
	term := func(t html.Text, value html.Part) html.Node { return html.Group(html.Dt(t), html.Dd(value)) }
	return append(out, html.Details(
		html.Class("card body"), html.Summary(html.T("ui.hep.other")), html.P(html.Class("secondary"), html.T("ui.hep.other.about")),
		html.Dl(
			html.Class("pairs"), term(html.T("ui.hep.server"), html.Data(f.server)), term(html.T("ui.hep.transport"), html.Data(strings.ToUpper(f.transport))),
			term(html.T("ui.hep.id"), html.Data(strconv.FormatUint(f.capture, 10))), term(html.T("ui.hep.version"), html.Data("3")),
			html.If(!f.noKey, term(html.T("ui.hep.key"), html.Code(key))),
		),
	))
}
