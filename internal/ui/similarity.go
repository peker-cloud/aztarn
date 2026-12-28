// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The values of similarity (007 FR-003, FR-007): their weights, a proposal
// from the links that people reviewed, and the way back to others.

func weightField(signal string) string { return "weight_" + signal }

var similarityFields = func() []string {
	out := []string{"version", "do", "threshold", "earlier"}
	for _, s := range correlation.SignalNames {
		out = append(out, weightField(s))
	}
	return out
}()

func similarityPage(q *request) error { return q.similarityView(http.StatusOK, nil, nil) }

func (q *request) similarityView(status int, sent *typed, p *api.Recalibration) error {
	use := q.InUse().Correlation()
	body := []html.Part{q.unsaved(sent, html.T("ui.correlation.kept"))}
	if use.Off[correlation.BySimilarity] {
		body = append(body, html.Div(html.ID("similarity-off"), notice("", "about", html.P(html.T("ui.similarity.off")))))
	}
	body = append(body,
		html.P(html.Class("secondary"), html.T("ui.similarity.about")),
		html.P(html.A(html.Href(q.to("/correlation/settings")), html.T("ui.correlation.settings"))),
		q.weightsForm(&use.Similarity, sent), q.recalibration(p, sent), q.earlier(),
	)
	return q.show(status, view{title: html.T("ui.similarity.title"), body: body})
}

func (q *request) similarityForm(id, do string, sent *typed, parts ...html.Part) html.Node {
	return html.Form(append([]html.Part{
		html.Class("card form"), html.ID(id), html.Method("post"), html.Action(q.to("/correlation/similarity")),
		hidden("version", q.shownVersion(sent)), hidden("do", do),
	}, parts...)...)
}

func (q *request) weightsForm(use *correlation.Similarity, sent *typed) html.Node {
	if sent != nil && sent.values.Get("do") != "save" {
		sent = &typed{values: nil, err: sent.err, x: sent.x} // it was of another form
	}
	first := correlation.Defaults().Similarity
	fields := []html.Part{html.Class("line top weights")}
	for i, name := range correlation.SignalNames {
		id, now := weightField(name), strconv.Itoa(use.Weights[i])
		shown := now
		if sent != nil && sent.values.Has(id) {
			shown = sent.values.Get(id)
		}
		fields = append(fields, q.inputField(id, html.T(signalNames[name]),
			html.Input(html.ID(id), html.Name(id), html.Type("text"), html.InputMode("numeric"), html.AutoComplete("off"), html.Value(shown), html.Aria("describedby", id+"-about"), sent.wrong(id)),
			html.T("ui.similarity.first", strconv.Itoa(first.Weights[i])), now, sent))
	}
	return q.similarityForm("weights", "save", sent,
		html.Header(html.H2(html.T("ui.similarity.weights"))),
		html.Div(html.Class("body form"), html.P(html.Class("secondary"), html.T("ui.similarity.weights.about")), html.Div(fields...),
			html.Div(html.Class("line"), html.Button(html.Type("submit"), html.ID("save"), html.Class("primary"), html.T("ui.preferences.save")))),
	)
}

// recalibration asks for a proposal, or shows the one that was asked for
// next to what is in use.
func (q *request) recalibration(p *api.Recalibration, sent *typed) html.Node {
	about := []html.Part{
		html.Header(html.H2(html.ID("recalibration-title"), html.T("ui.similarity.recalibration"))),
		html.P(html.Class("body secondary"), html.T("ui.similarity.recalibration.about", correlation.MinReviewed, correlation.MinReviewed)),
	}
	ask := html.Div(html.Class("body line"), html.Button(html.Type("submit"), html.ID("propose"), html.T("ui.similarity.propose")))
	if p == nil {
		return q.similarityForm("recalibration", "propose", sent, append(about, ask)...)
	}
	f := q.format
	percent := func(v *float64) *string {
		if v == nil {
			return nil
		}
		return new(f.Percent(*v))
	}
	row := func(id string, name html.Text, now, next *string) html.Node {
		return html.Tr(html.DataAttr("value", id), html.Td(name), html.Td(html.Class("number"), or(now)), html.Td(html.Class("number"), or(next)))
	}
	number := func(n int) *string { return new(f.Number(int64(n))) }
	rows := []html.Part{
		row("precision", html.T("ui.similarity.precision"), percent(p.Current.Precision), percent(p.Proposed.Precision)),
		row("found", html.T("ui.similarity.found"), percent(p.Current.Found), percent(p.Proposed.Found)),
		row("threshold", html.T("ui.correlation.similarity.threshold"), number(p.Current.Threshold), number(p.Proposed.Threshold)),
	}
	apply := []html.Part{hidden("threshold", strconv.Itoa(p.Proposed.Threshold))}
	same := p.Current.Threshold == p.Proposed.Threshold
	for _, s := range correlation.SignalNames {
		now, next := p.Current.Weights[s], p.Proposed.Weights[s]
		same = same && now == next
		rows = append(rows, row(s, html.T("ui.similarity.weight", q.in(html.T(signalNames[s]))), number(now), number(next)))
		apply = append(apply, hidden(weightField(s), strconv.Itoa(next)))
	}
	parts := append(about,
		html.P(html.Class("body"), html.ID("measured"), html.T("ui.similarity.measured", f.Number(int64(p.Reviewed.Confirmed)), f.Number(int64(p.Reviewed.Rejected)), f.Number(int64(p.Measured.Confirmed)), f.Number(int64(p.Measured.Rejected)))),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "recalibration-title"), html.Table(
			html.ID("proposal"), html.Aria("labelledby", "recalibration-title"),
			html.THead(html.Tr(col(html.T("ui.correlation.value")), colNumber(html.T("ui.similarity.now")), colNumber(html.T("ui.similarity.proposed")))),
			html.TBody(rows...),
		)))
	if same {
		return html.Div(append([]html.Part{html.Class("card"), html.ID("recalibration")}, append(parts, html.P(html.Class("body"), html.ID("same"), html.T("ui.similarity.same")))...)...)
	}
	parts = append(append(parts, apply...), html.Div(html.Class("body line"), html.Button(html.Type("submit"), html.ID("apply"), html.Class("primary"), html.T("ui.similarity.apply")),
		html.A(html.Href(q.to("/correlation/similarity")), html.T("ui.similarity.leave"))))
	return q.similarityForm("recalibration", "save", sent, parts...)
}

// earlier are the values that were in use before, and those of the product.
func (q *request) earlier() html.Node {
	f, first := q.format, correlation.Defaults().Similarity
	version := strconv.FormatInt(q.InUse().Document().Version, 10)
	back := func(do string, n int64, when html.Node, threshold, margin int, weights map[string]int) html.Node {
		cells := []html.Part{
			html.DataAttr("version", strconv.FormatInt(n, 10)), html.Td(when), html.Td(html.Class("number"), html.Data(strconv.Itoa(threshold))), html.Td(html.Class("number"), html.Data(strconv.Itoa(margin))),
		}
		for _, s := range correlation.SignalNames {
			cells = append(cells, html.Td(html.Class("number"), html.Data(strconv.Itoa(weights[s]))))
		}
		return html.Tr(append(cells, html.Td(html.Form(
			html.Method("post"), html.Action(q.to("/correlation/similarity")), hidden("version", version), hidden("do", do), hidden("earlier", strconv.FormatInt(n, 10)),
			html.Button(html.Type("submit"), html.T("ui.similarity.use")),
		)))...)
	}
	head := []html.Part{col(html.T("ui.similarity.until")), colNumber(html.T("ui.similarity.threshold")), colNumber(html.T("ui.similarity.margin"))}
	for _, s := range correlation.SignalNames {
		head = append(head, colNumber(html.T(signalNames[s])))
	}
	rows := []html.Part{back("initial", 0, html.T("ui.similarity.initial"), first.Threshold, first.Margin, definitions.WeightsByName(first.Weights))}
	for _, p := range q.InUse().Document().Correlation.Similarity.Previous {
		rows = append(rows, back("earlier", p.Version, html.Data(f.Time(p.Until)), p.Threshold, p.Margin, p.Weights))
	}
	return html.Div(
		html.Class("card"), html.ID("earlier"), html.Header(html.H2(html.ID("earlier-title"), html.T("ui.similarity.earlier"))),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "earlier-title"), html.Table(
			html.Aria("labelledby", "earlier-title"), html.THead(html.Tr(append(head, col(html.T("ui.similarity.return")))...)), html.TBody(rows...),
		)),
	)
}

// sentSimilarity is the document that a form of the page asks for.
func (q *request) sentSimilarity() (*definitions.Document, map[string]func(string) string, error) {
	d, f, first := q.InUse().Document().Clone(), q.form, correlation.Defaults().Similarity
	s := &d.Correlation.Similarity
	// What is as the product has it is left out, as in the settings.
	set := func(to **int, n, first int) {
		if *to = nil; n != first {
			*to = &n
		}
	}
	switch f.Get("do") {
	case "initial":
		s.Threshold, s.Margin, s.Weights = nil, nil, nil
		return d, nil, nil
	case "earlier":
		for _, p := range s.Previous {
			if strconv.FormatInt(p.Version, 10) == f.Get("earlier") {
				set(&s.Threshold, p.Threshold, first.Threshold)
				set(&s.Margin, p.Margin, first.Margin)
				s.Weights = p.Weights
				return d, nil, nil
			}
		}
		return nil, nil, errcode.New(errcode.DefinitionsChanged)
	}
	places, wrong := map[string]func(string) string{}, definitions.Errors{}
	number := func(field, path string, low, high int) int {
		places["correlation."+path] = func(string) string { return field }
		n, err := strconv.Atoi(strings.TrimSpace(f.Get(field)))
		if err != nil {
			wrong = append(wrong, definitions.Error{Path: field, Key: i18n.Key("definitions.error.whole"), Args: []any{low, high}})
		}
		return n
	}
	if f.Has("threshold") {
		set(&s.Threshold, number("threshold", "similarity.threshold", 50, 99), first.Threshold)
	}
	var w correlation.Weights
	for i, name := range correlation.SignalNames {
		w[i] = number(weightField(name), "similarity.weights."+name, 0, 100)
	}
	if s.Weights = definitions.WeightsByName(w); w == first.Weights {
		s.Weights = nil
	}
	return d, places, wrong.Err()
}

func changeSimilarity(q *request) error {
	again := func(status int, sent *typed) error { return q.similarityView(status, sent, nil) }
	switch q.form.Get("do") {
	case "propose":
		p, err := q.Recalibrate()
		if errcode.Is(err, errcode.FewReviewedLinks) {
			x := q.refusal(err)
			return again(x.Status, &typed{q.form, err, x})
		}
		if err != nil {
			return err
		}
		return q.similarityView(http.StatusOK, nil, p)
	case "save", "initial", "earlier":
	default:
		return errcode.New(errcode.APIRequestInvalid, "do")
	}
	next, places, err := q.sentSimilarity()
	if err == nil {
		err = located(q.change(next), places)
	}
	if err != nil {
		return q.notChanged(err, again)
	}
	return q.redirect(q.to("/correlation/similarity").With("saved", "1"))
}
