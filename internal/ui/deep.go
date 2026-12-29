// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// Deep searches (FR-012). The page of one has its state and the first
// matches; the script brings the progress, and the matches that are found
// meanwhile until the page is full.

const (
	matchesPerPage = 100
	matchesAtOnce  = 25 // with the progress
)

// deepFields are those of the form, which an address can bring filled in.
var deepFields = []string{"text", "regex", "case_sensitive", "header", "method", "code", "q", "last", "from", "to"}

func deepPage(q *request) error { return q.deepView(http.StatusOK, q.params, nil) }

func createDeep(q *request) error {
	f := q.form
	in := api.DeepSearchRequest{
		Query: query.Plain(f.Get("q")), Last: f.Get("last"), Text: f.Get("text"), Regex: f.Get("regex") != "", CaseSensitive: f.Get("case_sensitive") != "",
		Header: strings.TrimSpace(f.Get("header")), Method: strings.TrimSpace(f.Get("method")),
	}
	if in.Last == "" {
		in.From, in.To, in.TZ = f.Get("from"), f.Get("to"), q.zone()
	}
	if code := strings.TrimSpace(f.Get("code")); code != "" {
		var err error
		if in.Code, err = strconv.Atoi(code); err != nil || in.Code == 0 {
			in.Code = -1 // refused with the reason
		}
	}
	j, err := q.CreateDeepSearch(in)
	if err != nil {
		x := q.refusal(err)
		return q.deepView(x.Status, f, &x)
	}
	return q.redirect(q.to("/deep-searches/{id}", j.ID))
}

func cancelDeep(q *request) error {
	if _, err := q.CancelDeepSearch(q.vars["id"]); err != nil {
		return err
	}
	return q.redirect(q.to("/deep-searches/{id}", q.vars["id"]))
}

// deepAddress is the form with values.
func (q *request) deepAddress(v url.Values) html.Address {
	a := q.to("/deep-searches")
	for _, name := range deepFields {
		if x := v.Get(name); x != "" {
			a = a.With(name, x)
		}
	}
	return a
}

// inside offers a deep search for what the search of calls cannot find. It
// only fills in the form (FR-012).
func (q *request) inside(text string, rng query.RangeText) html.Part {
	conditions, look, ok := query.Inside(text)
	if !ok {
		return nil
	}
	if !q.Who.Can(access.DeepSearch) {
		return html.P(html.ID("deep-offer"), html.T("ui.deep.offer.permission"))
	}
	v := url.Values{"q": {conditions}, "text": {look}, "from": {rng.From}, "to": {rng.To}, "last": {rng.Last}}
	return html.P(html.ID("deep-offer"), html.T("ui.deep.offer"), html.Data(" "),
		html.A(html.Class("button"), html.Href(q.deepAddress(v)), html.Icon("deep"), html.T("ui.deep.offer.open")))
}

// deepView is the form and the list. With x it says why the search did not
// begin, and the form has what was sent.
func (q *request) deepView(status int, v url.Values, x *api.Refusal) error {
	limits, err := q.DeepSearchLimits()
	if err != nil {
		return err
	}
	list, err := q.DeepSearches()
	if err != nil {
		return err
	}
	var body []html.Part
	inQuery, inText := false, false
	if x != nil {
		body = append(body, html.Div(html.ID("why"), html.Role("alert"), q.why(x)))
		if x.Details != nil {
			inText = x.Error.Code == errcode.DeepSearchExpression
			inQuery = !inText
		}
	}
	switch {
	case inText:
		body = append(body, html.Div(html.Class("card body"), marked(v.Get("text"), x)))
	case inQuery:
		body = append(body, html.Div(html.Class("card body"), q.mistake(query.Plain(v.Get("q")), x, query.DeepSearch, func(s string) html.Address {
			other := maps.Clone(v)
			other.Set("q", s)
			return q.deepAddress(other)
		})))
	}
	if limits.Enabled {
		body = append(body, q.deepForm(v, limits, inText, inQuery))
	} else if x == nil {
		body = append(body, notice("", "about", html.P(html.T(errcode.DeepSearchDisabled.ExplanationKey()))))
	}
	return q.show(status, view{title: html.T("ui.deep.title"), body: append(body, q.deepList(list.DeepSearches))})
}

func (q *request) deepForm(v url.Values, limits deep.Limits, inText, inQuery bool) html.Node {
	field := func(name string, label html.Text, more ...html.Part) html.Node {
		return html.Div(html.Class("field"), html.Label(html.For(name), label), html.Input(append([]html.Part{
			html.ID(name), html.Name(name), html.Type("text"), html.Value(v.Get(name)), html.AutoComplete("off"),
		}, more...)...))
	}
	wrong := func(yes bool) html.Part {
		return html.If(yes, html.Aria("invalid", "true"))
	}
	why := func(yes bool) html.Part { return html.If(yes, html.Aria("describedby", "why")) }
	check := func(name string, label html.Text) html.Node {
		return html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name(name), html.Value("1"), html.If(v.Get(name) != "", html.Checked)), label)
	}
	rng := query.RangeText{From: v.Get("from"), To: v.Get("to"), Last: v.Get("last")}
	if rng.Last != "" {
		rng.From, rng.To = "", ""
	}
	return html.Form(
		html.Class("card query"), html.ID("deep-form"), html.Method("post"), html.Action(q.to("/deep-searches")),
		html.P(html.Class("secondary"), html.T("ui.deep.about")),
		html.Div(
			html.Class("line"),
			html.Div(html.Class("field grow"), html.Label(html.For("text"), html.T("ui.deep.text")), html.Input(
				html.ID("text"), html.Name("text"), html.Type("text"), html.Value(v.Get("text")), html.AutoComplete("off"), html.DataAttr("key", "/"), wrong(inText), why(inText),
			)),
			check("case_sensitive", html.T("ui.deep.case")), check("regex", html.T("ui.deep.regex")),
		),
		html.Div(
			html.Class("line"),
			field("header", html.T("ui.deep.header"), html.Placeholder(html.T("ui.deep.example", "X-Campaign"))),
			field("method", html.T("ui.deep.method"), html.Placeholder(html.T("ui.deep.example", "INVITE"))),
			field("code", html.T("ui.deep.code"), html.Placeholder(html.T("ui.deep.example", "486")), html.InputMode("numeric")),
		),
		html.P(html.Class("caption"), html.T("ui.deep.same_message")),
		html.Div(html.Class("line"), html.Div(
			html.Class("field grow"), html.Label(html.For("q"), html.T("ui.deep.query")), html.Input(
				html.ID("q"), html.Name("q"), html.Type("text"), html.Value(v.Get("q")), html.AutoComplete("off"), html.Placeholder(html.T("ui.deep.query.placeholder")), wrong(inQuery), why(inQuery),
			),
		)),
		html.Div(
			html.Class("line"),
			html.Div(html.Class("field"), html.Label(html.For("last"), html.T("ui.search.range")), q.lastChoice(rng, limits.Without, limits.Max)),
			q.momentField("from", html.T("ui.search.from"), rng.From),
			q.momentField("to", html.T("ui.search.to"), rng.To),
			html.P(html.Class("caption"), html.T("ui.deep.longest", query.LastText(limits.Max))),
			html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.deep.submit")),
		),
	)
}

// deepStates and deepReasons say what each one means. A test compares them
// with those of the package deep.
var deepStates = map[string]string{
	string(deep.Queued):      i18n.Key("ui.deep.state.queued"),
	string(deep.Running):     i18n.Key("ui.deep.state.running"),
	string(deep.Paused):      i18n.Key("ui.deep.state.paused"),
	string(deep.Finished):    i18n.Key("ui.deep.state.finished"),
	string(deep.Stopped):     i18n.Key("ui.deep.state.stopped"),
	string(deep.Failed):      i18n.Key("ui.deep.state.failed"),
	string(deep.Cancelled):   i18n.Key("ui.deep.state.cancelled"),
	string(deep.Interrupted): i18n.Key("ui.deep.state.interrupted"),
}

var deepReasons = map[string]string{
	deep.ReasonWriteQueue:   i18n.Key("ui.deep.reason.write_queue"),
	deep.ReasonDrops:        i18n.Key("ui.deep.reason.drops"),
	deep.ReasonDuration:     i18n.Key("ui.deep.reason.max_duration"),
	deep.ReasonResults:      i18n.Key("ui.deep.reason.max_results"),
	deep.ReasonPause:        i18n.Key("ui.deep.reason.max_pause"),
	deep.ReasonSpace:        i18n.Key("ui.deep.reason.max_space"),
	deep.ReasonDisabled:     i18n.Key("ui.deep.reason.disabled"),
	deep.ReasonStorage:      i18n.Key("ui.deep.reason.storage"),
	deep.ReasonDisk:         i18n.Key("ui.deep.reason.disk"),
	deep.ReasonRequest:      i18n.Key("ui.deep.reason.request"),
	deep.ReasonTokenRevoked: i18n.Key("ui.deep.reason.token_revoked"),
	deep.ReasonTokenExpired: i18n.Key("ui.deep.reason.token_expired"),
	deep.ReasonTokenChanged: i18n.Key("ui.deep.reason.token_permissions_changed"),
	deep.ReasonOwnerStopped: i18n.Key("ui.deep.reason.token_owner_stopped"),
	deep.ReasonUserDisabled: i18n.Key("ui.deep.reason.token_disabled"),
	deep.ReasonUserDeleted:  i18n.Key("ui.deep.reason.token_deleted"),
	deep.ReasonUserLimits:   i18n.Key("ui.deep.reason.token_limits_changed"),
	deep.ReasonWithdrawn:    i18n.Key("ui.deep.reason.token_withdrawn"),
}

var deepSkipped = map[string]string{
	deep.SkipExpired:    i18n.Key("ui.deep.skipped.detail_expired"),
	deep.SkipTooLarge:   i18n.Key("ui.deep.skipped.detail_too_large"),
	deep.SkipUnreadable: i18n.Key("ui.deep.skipped.detail_unreadable"),
	deep.SkipDropped:    i18n.Key("ui.deep.skipped.day_dropped"),
}

// named is the text of a value of the API: the value itself when a later
// version has one more.
func named(keys map[string]string, value string) html.Text {
	if k, ok := keys[value]; ok {
		return html.T(k)
	}
	return html.Data(value)
}

// deepWhy explains the state.
func deepWhy(j *api.DeepSearch) html.Text {
	switch {
	case j.Reason != nil:
		return named(deepReasons, *j.Reason)
	case j.Position != nil:
		return html.T("ui.deep.why.queued", strconv.Itoa(*j.Position))
	case j.State == string(deep.Finished):
		return html.T("ui.deep.why.finished")
	case j.State == string(deep.Interrupted):
		return html.T("ui.deep.why.interrupted")
	}
	return html.T("ui.deep.why.running")
}

func deepEnded(j *api.DeepSearch) bool { return deep.State(j.State).Final() }

// deepWhat is what a deep search looks for, in a few words each.
func deepWhat(j *api.DeepSearch) (out []html.Text) {
	if j.Text != nil {
		key := html.T("ui.deep.what.text", *j.Text)
		if j.Regex {
			key = html.T("ui.deep.what.regex", *j.Text)
		}
		out = append(out, key)
	}
	if j.CaseSensitive {
		out = append(out, html.T("ui.deep.what.case"))
	}
	if j.Header != nil {
		out = append(out, html.T("ui.deep.what.header", *j.Header))
	}
	if j.Method != nil {
		out = append(out, html.T("ui.deep.what.method", *j.Method))
	}
	if j.Code != nil {
		out = append(out, html.T("ui.deep.what.code", strconv.Itoa(*j.Code)))
	}
	if j.Query != "" {
		out = append(out, html.T("ui.deep.what.query", j.Query))
	}
	return out
}

func whatChips(j *api.DeepSearch) html.Node {
	return html.Span(html.Class("what"), html.Each(deepWhat(j), func(t html.Text) html.Node { return html.Span(html.Class("chip"), t) }))
}

func (q *request) covered(j *api.DeepSearch) string {
	return q.format.Percent(100 * j.Progress.Covered)
}

func (q *request) deepList(list []api.DeepSearch) html.Node {
	if len(list) == 0 {
		return html.Div(html.Class("card"), html.Header(html.H2(html.T("ui.deep.list"))), html.Div(html.Class("empty"), html.P(html.T("ui.deep.list.none"))))
	}
	head := func(t html.Text, number bool) html.Node {
		return html.Th(html.Scope("col"), html.If(number, html.Class("number")), t)
	}
	times := q.format.Over(list[len(list)-1].CreatedAt, list[0].CreatedAt)
	return html.Div(
		html.Class("card"), html.Header(
			html.H2(html.ID("deep-list"), html.T("ui.deep.list")),
			html.A(html.Class("button"), html.Href(q.to("/deep-searches")), html.Icon("refresh"), html.T("ui.deep.list.again")),
		),
		html.Div(html.Class("scroll"), html.Table(
			html.Aria("labelledby", "deep-list"),
			html.THead(html.Tr(
				head(html.T("ui.deep.created_at", times.Heading()), false), head(html.T("ui.deep.what"), false), head(html.T("ui.deep.state"), false), head(html.T("ui.deep.covered"), true),
				head(html.T("ui.deep.matches"), true), head(html.T("ui.search.range"), false), head(html.T("ui.saved.owner"), false),
			)),
			html.TBody(html.DataAttr("list", ""), html.Each(list, func(j api.DeepSearch) html.Node {
				return html.Tr(
					html.DataAttr("row", j.ID),
					html.Td(html.Class("time"), html.A(html.Href(q.to("/deep-searches/{id}", j.ID)), html.Data(times.Cell(j.CreatedAt)))),
					html.Td(html.Class("wide"), whatChips(&j)),
					html.Td(named(deepStates, j.State), html.If(j.Reason != nil, html.Span(html.Class("caption block"), deepWhy(&j)))),
					html.Td(html.Class("number"), html.Data(q.covered(&j))),
					html.Td(html.Class("number"), html.Data(q.format.Number(int64(j.Matches)))),
					html.Td(html.Class("wide"), html.T("ui.saved.fixed", q.format.Time(j.Range.From), q.format.Time(j.Range.To))),
					html.Td(html.Data(j.Owner.Name)),
				)
			})),
		)),
	)
}

// deepFacts are the values of the page of a deep search. The script puts the
// new ones in their place.
func (q *request) deepFacts(j *api.DeepSearch) []fact {
	f := q.format
	when := func(t *time.Time) *string {
		if t == nil {
			return nil
		}
		return new(f.Time(*t))
	}
	var skipped []string
	for _, why := range slices.Sorted(maps.Keys(j.Skipped)) {
		skipped = append(skipped, f.Number(j.Skipped[why])+" "+named(deepSkipped, why).In(q.loc))
	}
	if len(skipped) == 0 {
		skipped = []string{"0"}
	}
	nodes := html.T("ui.deep.nodes.all").In(q.loc)
	if len(j.NodeIDs) > 0 {
		nodes = strings.Join(j.NodeIDs, ", ")
	}
	return []fact{
		{"matches", html.T("ui.deep.matches"), new(f.Number(int64(j.Matches)))},
		{"calls", html.T("ui.deep.calls"), new(f.Number(j.Progress.Calls))},
		{"skipped", html.T("ui.deep.skipped"), new(strings.Join(skipped, "; "))},
		{"complete_from", html.T("ui.deep.complete_from"), new(f.Time(j.Progress.CompleteFrom))},
		{"range", html.T("ui.search.range"), new(html.T("ui.saved.fixed", f.Time(j.Range.From), f.Time(j.Range.To)).In(q.loc))},
		{"nodes", html.T("ui.call.nodes"), &nodes},
		{"owner", html.T("ui.saved.owner"), &j.Owner.Name},
		{"started", html.T("ui.deep.started"), when(j.StartedAt)},
		{"ended", html.T("ui.deep.ended"), when(j.EndedAt)},
		{"expires", html.T("ui.deep.expires"), when(j.ExpiresAt)},
		{"read", html.T("ui.deep.read"), new(f.Bytes(j.Progress.ReadBytes))},
	}
}

// deepRemarks say what the matches do not cover.
func (q *request) deepRemarks(j *api.DeepSearch) (out []remark) {
	add := func(t html.Text) { out = append(out, remark{"about", t.In(q.loc)}) }
	if j.Slow && !deepEnded(j) {
		add(html.T("ui.deep.slow"))
	}
	if len(j.NotMeasured) > 0 {
		add(html.T("ui.search.not_measured", strings.Join(j.NotMeasured, ", ")))
	}
	if len(j.Skipped) > 0 {
		add(html.T("ui.deep.not_looked"))
	}
	if len(j.DroppedDays) > 0 {
		add(html.T("ui.deep.dropped_days", strings.Join(j.DroppedDays, ", ")))
	}
	if j.State == string(deep.Stopped) || j.State == string(deep.Failed) || j.State == string(deep.Cancelled) || j.State == string(deep.Interrupted) {
		add(html.T("ui.deep.not_covered", q.format.Time(j.Progress.CompleteFrom)))
	}
	return out
}

// deepMatch is a row of the matches: the same for the page and the script.
type deepMatch struct {
	Row     string `json:"row"`
	Address string `json:"address"`
	At      string `json:"at"`
	Message string `json:"message"`
	Error   bool   `json:"error"` // the message is an error code of SIP
	Late    bool   `json:"late"`
	Node    string `json:"node"`
	Start   string `json:"start"`
	Context string `json:"context"`
	Keys    bool   `json:"keys"` // the message has media keys, which are not searched
}

// lineEnds writes a text of several lines in one, so that a match does not
// take the height of a message.
var lineEnds = strings.NewReplacer("\r\n", " ↵ ", "\n", " ↵ ")

func (q *request) deepMatches(j *api.DeepSearch, list []api.DeepSearchMatch) []deepMatch {
	// Times are of the whole period, so that they are written alike on
	// every page.
	times := q.format.Over(j.Range.From, j.Range.To)
	out := make([]deepMatch, len(list))
	for i := range list {
		m := &list[i]
		out[i] = deepMatch{
			Row: fmt.Sprintf("%s-%d", m.CallUUID, m.Seq), Address: q.to("/calls/{uuid}", m.CallUUID).With("m", strconv.Itoa(m.Seq)).String(),
			At: times.Cell(m.CapturedAt), Message: m.Message, Error: isErrorCode(m.Message), Late: m.Late, Node: m.Node, Start: times.Cell(m.FirstAt), Context: lineEnds.Replace(m.Context), Keys: m.KeysHidden,
		}
		if m.ContextEncoding == "base64" {
			out[i].Context = "base64: " + m.Context
		}
	}
	return out
}

func deepResult(q *request) error {
	id := q.vars["id"]
	found, err := q.DeepSearchMatches(id, q.params.Get("cursor"), matchesPerPage)
	if err != nil {
		return err
	}
	j, err := q.s.job(q.Caller, id)
	if err != nil {
		return err
	}
	ended, first := deepEnded(j), q.params.Get("cursor") == ""
	next, follow := html.Address{}, html.Address{}
	if found.Next != nil {
		next = q.to("/deep-searches/{id}", id).With("cursor", *found.Next)
		follow = q.to("/deep-searches/{id}/state", id).With("cursor", *found.Next)
	}
	full := len(found.Matches) >= matchesPerPage
	times := q.format.Over(j.Range.From, j.Range.To)
	list := q.deepMatches(j, found.Matches)
	again := url.Values{
		"q": {j.Query}, "text": {deref(j.Text)}, "header": {deref(j.Header)}, "method": {deref(j.Method)},
		"from": {j.Range.From.UTC().Format(time.RFC3339Nano)}, "to": {j.Range.To.UTC().Format(time.RFC3339Nano)},
	}
	if j.Regex {
		again.Set("regex", "1")
	}
	if j.CaseSensitive {
		again.Set("case_sensitive", "1")
	}
	if j.Code != nil {
		again.Set("code", strconv.Itoa(*j.Code))
	}
	body := []html.Part{
		html.Div(
			html.Class("card"), html.ID("deep"), html.DataAttr("state", q.to("/deep-searches/{id}/state", id).String()),
			html.DataAttr("follow", follow.String()), html.DataAttr("page", q.to("/deep-searches/{id}", id).String()), html.DataAttr("room", strconv.Itoa(matchesPerPage-len(list))),
			html.If(ended, html.DataAttr("ended", "")),
			html.Header(
				html.H2(html.ID("deep-state"), named(deepStates, j.State)),
				html.Span(html.ID("covered"), html.Class("number"), html.Data(q.covered(j))),
				html.A(html.Class("button"), html.ID("back"), html.Href(q.to("/deep-searches")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.deep.back")),
				html.A(html.Class("button"), html.ID("again"), html.Href(q.deepAddress(again)), html.Icon("copy"), html.T("ui.deep.again")),
				html.If(!ended, html.Form(html.ID("cancel"), html.Method("post"), html.Action(q.to("/deep-searches/{id}/cancel", id)),
					html.Button(html.Type("submit"), html.Icon("close"), html.T("ui.deep.cancel")))),
			),
			html.Div(
				html.Class("body form"),
				html.Progress(html.ID("progress"), html.AriaLabel(html.T("ui.deep.covered")), html.Max(1), html.Value(strconv.FormatFloat(j.Progress.Covered, 'f', 4, 64))),
				html.P(html.ID("deep-why"), deepWhy(j)),
				html.P(whatChips(j)),
				html.Dl(html.Class("pairs facts"), html.Each(q.deepFacts(j), func(p fact) html.Node {
					return html.Div(html.Dt(p.term), html.Dd(html.DataAttr("value", p.name), or(p.value)))
				})),
			),
		),
		html.Div(html.ID("not-current"), html.Hidden, html.Class("notice"), html.Icon("clock"), html.P()),
		html.Div(html.ID("notices"), html.Each(q.deepRemarks(j), func(r remark) html.Node { return notice(r.Class, r.Class, html.P(html.Data(r.Text))) })),
		html.Div(
			html.Class("card"), html.Header(
				html.H2(html.ID("matches-title"), html.T("ui.deep.matches")),
				html.If(!first, html.Span(html.Class("caption"), html.T("ui.deep.page"))),
			),
			html.Div(html.Class("scroll"), html.ID("found"), html.If(len(list) == 0, html.Hidden), html.Table(
				html.Aria("labelledby", "matches-title"),
				html.THead(html.Tr(
					html.Th(html.Scope("col"), html.T("ui.deep.captured", times.Heading())), html.Th(html.Scope("col"), html.T("ui.deep.message")), html.Th(html.Scope("col"), html.T("ui.deep.node")),
					html.Th(html.Scope("col"), html.T("ui.deep.context")), html.Th(html.Scope("col"), html.T("ui.call.start", times.Heading())),
				)),
				html.TBody(html.ID("matches"), html.DataAttr("list", ""), html.Each(list, matchRow(q))),
			)),
			html.Div(html.ID("none"), html.Class("empty"), html.If(len(list) > 0, html.Hidden), html.P(
				html.If(ended, html.T("ui.deep.none")), html.If(!ended, html.T("ui.deep.none.yet")),
			)),
			html.Div(
				html.Class("body actions"), html.If(first && found.Next == nil, html.Hidden), html.ID("more"),
				html.If(!first, html.A(html.Class("button"), html.Href(q.to("/deep-searches/{id}", id)), html.T("ui.search.first"))),
				html.If(found.Next != nil, html.A(html.Class("button"), html.ID("next"), html.Href(next), html.If(full, html.T("ui.search.next")), html.If(!full, html.T("ui.deep.newer")), html.Icon("right"))),
			),
		),
	}
	return q.show(http.StatusOK, view{title: html.T("ui.deep.one"), body: body, script: "deep.js"})
}

func matchRow(q *request) func(deepMatch) html.Node {
	return func(m deepMatch) html.Node {
		link, _ := q.s.pages.paths.Parse(m.Address)
		return html.Tr(
			html.DataAttr("row", m.Row),
			html.Td(html.Class("time"), html.A(html.Href(link), html.Data(m.At))),
			html.Td(html.Span(html.If(m.Error, html.Class("error-code")), html.Data(m.Message)), html.If(m.Late, html.Group(html.Data(" "), html.Span(html.Class("badge"), html.T("ui.deep.late"))))),
			html.Td(html.Data(m.Node)),
			html.Td(html.Class("context"), html.Code(html.Data(m.Context)), html.If(m.Keys, html.Span(html.Class("caption block"), html.T("ui.deep.keys")))),
			html.Td(html.Class("time"), html.Data(m.Start)),
		)
	}
}

// deepState answers the script of the page with what changed, in the same
// texts. The matches need the cursor that the page got when it left its
// record.
func deepState(q *request) error {
	id := q.vars["id"]
	var found *api.DeepSearchMatches
	if cursor := q.params.Get("cursor"); cursor != "" {
		var err error
		if found, err = q.DeepSearchMatches(id, cursor, matchesAtOnce); err != nil {
			return err
		}
	}
	// After the matches: when it has ended, nothing comes after a page
	// without a next one.
	j, err := q.s.job(q.Caller, id)
	if err != nil {
		return err
	}
	out := struct {
		State   string             `json:"state"`
		Why     string             `json:"why"`
		Ended   bool               `json:"ended"`
		Part    float64            `json:"part"`
		Covered string             `json:"covered"`
		Values  map[string]*string `json:"values"`
		Remarks []remark           `json:"remarks"`
		Matches []deepMatch        `json:"matches"`
		Next    *string            `json:"next"`
	}{
		named(deepStates, j.State).In(q.loc), deepWhy(j).In(q.loc), deepEnded(j), j.Progress.Covered, q.covered(j), map[string]*string{}, q.deepRemarks(j), []deepMatch{}, nil,
	}
	if out.Remarks == nil {
		out.Remarks = []remark{}
	}
	if found != nil {
		out.Matches, out.Next = q.deepMatches(j, found.Matches), found.Next
	}
	for _, f := range q.deepFacts(j) {
		out.Values[f.name] = f.value
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return q.Send(http.StatusOK, "application/json; charset=utf-8", b)
}
