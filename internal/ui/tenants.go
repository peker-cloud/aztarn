// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

var (
	tenantLists  = []string{"trunk", "node"}
	tenantFields = append([]string{"version", "tenant", "name", "label", "last", "remove"}, tenantLists...)
)

// hasTenants tells whether an administrator defined some. Without any,
// nothing but their own page mentions them.
func (q *request) hasTenants() bool { return len(q.InUse().Document().Tenants) > 0 }

// tenantName is how a tenant is shown: its label, or its name.
func (q *request) tenantName(name string) string {
	if t := q.InUse().Tenant(name); t != nil {
		return cmp.Or(t.Label, t.Name)
	}
	return name
}

// tenantsOf writes whose a call is, for who sees the names of all.
func (q *request) tenantsOf(w *api.Whose) string {
	var l []string
	for _, n := range []*string{w.Tenant, w.TenantOut} {
		if n != nil {
			l = append(l, q.tenantName(*n))
		}
	}
	return strings.Join(l, ", ")
}

func (q *request) tenantNames() (out []string) {
	for _, t := range q.InUse().Document().Tenants {
		if q.SeesTenant(t.Name) {
			out = append(out, t.Name)
		}
	}
	return out
}

func (q *request) nodeNames() (out []string) {
	for _, n := range q.Nodes().Nodes {
		out = append(out, n.ID)
	}
	return out
}

func tenantAt(d *definitions.Document, name string) int {
	return slices.IndexFunc(d.Tenants, func(t definitions.Tenant) bool { return t.Name == name })
}

func tenantsPage(q *request) error {
	all, f := q.Tenants(), q.format
	calls := func(n int, text string) html.Node {
		return html.Td(html.Class("number"), html.A(html.Href(q.to("/live").With("q", text)), html.Data(f.Number(int64(n)))))
	}
	stored := func(text string) html.Node {
		return html.Td(html.A(html.Href(q.again(text, 24*time.Hour)), html.T("ui.trunks.stored")))
	}
	var table html.Node = html.Div(html.Class("empty"), html.P(html.T("ui.tenants.none")))
	if len(all.Tenants) > 0 {
		names := func(l []string, name func(string) string) html.Node {
			n := min(len(l), shownNetworks)
			return html.Td(html.Each(l[:n], func(x string) html.Node { return html.Div(html.Data(name(x))) }),
				html.If(len(l) == 0, absent()), html.If(len(l) > n, html.Span(html.Class("caption"), html.T("ui.trunks.networks.more", f.Number(int64(len(l)-n))))))
		}
		rows := make([]html.Part, 0, len(all.Tenants)+1)
		for _, t := range all.Tenants {
			rows = append(rows, html.Tr(
				html.DataAttr("tenant", t.Name),
				html.Td(html.A(html.Href(q.to("/tenants/edit").With("tenant", t.Name)), html.B(html.Data(t.Label))), html.If(t.Label != t.Name, html.Span(html.Class("caption block"), html.Data(t.Name)))),
				names(t.Trunks, q.trunkName), names(t.Nodes, func(s string) string { return s }), html.Td(html.Class("time"), known(t.Since, f.Time)),
				calls(t.Calls, "tenant:"+t.Name), stored("tenant:"+t.Name),
			))
		}
		rows = append(rows, html.Tr(html.DataAttr("tenant", "none"), html.Td(html.T("ui.tenants.without")), html.Td(), html.Td(), html.Td(), calls(all.Without, "tenant:none"), stored("tenant:none")))
		table = html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "tenants-title"), html.Table(
			html.ID("tenants"), html.Aria("labelledby", "tenants-title"),
			html.THead(html.Tr(col(html.T("ui.tenants.tenant")), col(html.T("ui.trunks.title")), col(html.T("ui.nodes.title")), col(html.T("ui.tenants.since")), colNumber(html.T("ui.trunks.now")), col(html.T("ui.trunks.day")))),
			html.TBody(rows...),
		))
	}
	return q.show(http.StatusOK, view{title: html.T("ui.tenants.title"), body: []html.Part{
		q.accessPages(), q.saved(html.T("ui.tenants.kept")),
		html.P(html.Class("secondary"), html.T("ui.tenants.about")), html.P(html.ID("shared-calls"), html.Class("secondary"), html.T("ui.tenants.shared")),
		html.Div(html.Class("card"), html.Header(
			html.H2(html.ID("tenants-title"), html.T("ui.tenants.count", f.Number(int64(len(all.Tenants))))),
			html.A(html.Class("button primary"), html.ID("add"), html.Href(q.to("/tenants/edit")), html.Icon("plus"), html.T("ui.tenants.add")),
		), table),
	}})
}

func tenantPage(q *request) error {
	name := q.params.Get("tenant")
	if name != "" && tenantAt(q.InUse().Document(), name) < 0 {
		return errcode.New(errcode.DefinitionNotFound, name)
	}
	return q.tenantView(http.StatusOK, name, nil, nil)
}

func (q *request) tenantView(status int, name string, sent *typed, p *api.Preview) error {
	d, t, title := q.InUse().Document(), definitions.Tenant{}, html.T("ui.tenants.new")
	if i := tenantAt(d, name); i >= 0 {
		t = d.Tenants[i]
		title = html.T("ui.tenants.one", cmp.Or(t.Label, name))
	}
	trunks, nodes := t.Trunks, t.Nodes
	if sent != nil && !sent.values.Has("remove") {
		trunks, nodes = sent.values["trunk"], sent.values["node"]
	}
	all := make([]string, len(d.Trunks))
	for i := range d.Trunks {
		all[i] = d.Trunks[i].Name
	}
	ofTrunk, ofNode := map[string]string{}, map[string]string{}
	for i := range d.Tenants {
		if x := &d.Tenants[i]; x.Name != name {
			for _, n := range x.Trunks {
				ofTrunk[n] = cmp.Or(x.Label, x.Name)
			}
			for _, n := range x.Nodes {
				ofNode[n] = cmp.Or(x.Label, x.Name)
			}
		}
	}
	label := func(show func(string) string, of map[string]string) func(string) html.Node {
		return func(n string) html.Node {
			return html.Span(html.Data(show(n)), html.If(of[n] != "", html.Span(html.Class("caption block"), html.T("ui.tenants.in", of[n]))))
		}
	}
	field := func(id string, title, about html.Text, value string, more ...html.Part) html.Node {
		in := append([]html.Part{html.ID(id), html.Name(id), html.Type("text"), html.AutoComplete("off"), html.Value(sent.text(id, value)), html.Aria("describedby", id+"-about"), sent.wrong(id)}, more...)
		return q.inputField(id, title, html.Input(in...), about, value, sent)
	}
	form := html.Form(
		html.Class("card body form"), html.ID("tenant"), html.Method("post"), html.Action(q.to("/tenants")), hidden("version", q.shownVersion(sent)), hidden("tenant", name),
		html.Div(
			html.Class("line top"),
			field("name", html.T("ui.trunks.name"), html.T("ui.tenants.name.about"), name, html.MaxLength(64), html.Required, html.If(name != "", html.ReadOnly)),
			field("label", html.T("ui.trunks.label"), html.T("ui.trunks.label.about"), t.Label, html.MaxLength(definitions.MaxLabel)),
		),
		q.checks("trunk", html.T("ui.trunks.title"), html.T("ui.trunks.none"), all, trunks, label(q.trunkName, ofTrunk), false),
		q.checks("node", html.T("ui.nodes.title"), html.T("ui.nodes.none"), q.nodeNames(), nodes, label(func(s string) string { return s }, ofNode), false),
		html.P(html.Class("caption"), html.T("ui.tenants.nodes.about")),
		q.previewButtons(sent, "/tenants", html.T("ui.tenants.back")),
	)
	remove := html.Group()
	own := slices.ContainsFunc(d.Overrides, func(o definitions.Override) bool { return o.Scope.Tenant == name })
	switch {
	case name == "":
	case own && !q.may(manageRules):
		remove = html.P(html.Class("caption"), html.ID("remove-rules"), html.T("ui.tenants.remove.rules"))
	default:
		remove = html.Form(
			html.Class("card body form"), html.ID("remove"), html.Method("post"), html.Action(q.to("/tenants")), hidden("version", strconv.FormatInt(d.Version, 10)), hidden("tenant", name), hidden("remove", "1"),
			html.P(html.Class("secondary"), html.T("ui.tenants.remove.about")), q.usedByAlerts(definitions.ByTenant, name),
			html.P(html.Button(html.Type("submit"), html.Icon("trash"), html.T("ui.tenants.remove"))),
		)
	}
	return q.show(status, view{title: title, body: []html.Part{q.unsaved(sent, html.T("ui.tenants.kept")), q.previewOfTenants(p), form, remove}})
}

// changedTenant is the document that the form asks for, and says where in
// the form an error of it is.
func (q *request) changedTenant() (*definitions.Document, map[string]func(string) string, error) {
	d, f := q.InUse().Document().Clone(), q.form
	name := f.Get("tenant")
	i := tenantAt(d, name)
	if f.Has("remove") {
		if i < 0 {
			return nil, nil, errcode.New(errcode.DefinitionNotFound, name)
		}
		d.Tenants = slices.Delete(d.Tenants, i, i+1)
		d.Overrides = slices.DeleteFunc(d.Overrides, func(o definitions.Override) bool { return o.Scope.Tenant == name })
		return d, nil, nil
	}
	t := definitions.Tenant{Name: cmp.Or(name, strings.TrimSpace(f.Get("name"))), Label: strings.TrimSpace(f.Get("label")), Trunks: f["trunk"], Nodes: f["node"]}
	if i < 0 {
		i = len(d.Tenants)
		d.Tenants = append(d.Tenants, t)
	} else {
		t.Since = d.Tenants[i].Since
		d.Tenants[i] = t
	}
	path := fmt.Sprintf("tenants[%d].", i)
	same := func(field string) func(string) string { return func(string) string { return field } }
	return d, map[string]func(string) string{path + "name": same("name"), path + "label": same("label"), path + "trunks": same("trunks"), path + "nodes": same("nodes")}, nil
}

func (q *request) tenantForm(status int, sent *typed) error {
	return q.tenantView(status, q.form.Get("tenant"), sent, nil)
}

func saveTenant(q *request) error {
	next, places, err := q.changedTenant()
	if err == nil {
		err = located(q.change(next), places)
	}
	if err != nil {
		return q.notChanged(err, q.tenantForm)
	}
	return q.redirect(q.to("/tenants").With("saved", "1"))
}

func previewTenant(q *request) error {
	next, places, err := q.changedTenant()
	var p *api.Preview
	if err == nil {
		p, err = q.PreviewDefinitions(next, q.form.Get("last"))
		err = located(err, places)
	}
	if err != nil {
		return q.notChanged(err, q.tenantForm)
	}
	return q.tenantView(http.StatusOK, q.form.Get("tenant"), &typed{values: q.form}, p)
}

// previewOfTenants is whose recent calls would be.
func (q *request) previewOfTenants(p *api.Preview) html.Node {
	if p == nil {
		return html.Group()
	}
	f := q.format
	number := func(n int) html.Node { return html.Td(html.Class("number"), html.Data(f.Number(int64(n)))) }
	row := func(x *api.PreviewTenant, name html.Node) html.Node {
		return html.Tr(html.DataAttr("preview", cmp.Or(x.Name, "none")), html.Td(name), number(x.Calls), html.Td(html.Class("number"), html.Data(f.Percent(x.Share))), number(x.Before))
	}
	rows := make([]html.Part, 0, len(p.Tenants)+1)
	for i := range p.Tenants {
		rows = append(rows, row(&p.Tenants[i], html.Data(q.tenantName(p.Tenants[i].Name))))
	}
	rows = append(rows, row(&p.WithoutTenant, html.T("ui.tenants.without")))
	return html.Div(
		html.Class("card"), html.ID("preview"), html.Role("status"), html.Header(html.H2(html.ID("preview-title"), html.T("ui.trunks.preview.title"))),
		html.Div(
			html.Class("body form"), html.P(html.ID("looked"), html.T("ui.trunks.preview.looked", f.Number(int64(p.Stored)), f.Time(p.Range.From), f.Number(int64(p.Live)))),
			html.If(p.More, html.P(html.Class("secondary"), html.T("ui.trunks.preview.newest"))),
			html.P(html.ID("shared"), html.T("ui.tenants.preview.shared", f.Number(int64(p.Shared)))),
		),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "preview-title"), html.Table(
			html.Aria("labelledby", "preview-title"),
			html.THead(html.Tr(col(html.T("ui.tenants.tenant")), colNumber(html.T("ui.trunks.preview.calls")), colNumber(html.T("ui.trunks.preview.share")), colNumber(html.T("ui.trunks.preview.before")))),
			html.TBody(rows...),
		)),
	)
}
