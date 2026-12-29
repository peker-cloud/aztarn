// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// newVisit is the identifier that a page gives to its scripts.
func newVisit() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails
	return hex.EncodeToString(b[:])
}

var visitID = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[0-9a-f]{32}$`) })

// callRaw answers with a call and its captured text, as the API does.
func callRaw(q *request) error {
	id := q.params.Get("visit")
	if !visitID().MatchString(id) {
		return invalid("visit is not the identifier of a visit")
	}
	x := strings.Join([]string{q.Session.ID, strings.ToLower(q.vars["uuid"]), id}, "/")
	c, err := q.OpenCallOnce(q.vars["uuid"], func(record func() error) error { return q.s.visits.Do(x, q.s.o.Clock.Now(), record) })
	if err != nil {
		return err
	}
	return q.Stream("application/json; charset=utf-8", func(w io.Writer) error { return c.WriteJSON(q.r.Context(), w) })
}

// messagePage shows one message with its captured text. It is for browsers
// without scripts, and each time it is a reading of its own.
func messagePage(q *request) error {
	seq, err := strconv.Atoi(q.vars["seq"])
	if err != nil {
		return errcode.New(errcode.APINotFound)
	}
	c, m, err := q.OpenMessage(q.vars["uuid"], seq)
	if err != nil {
		return err
	}
	uuid := c.Call.CallUUID
	at := func(n int) html.Address {
		return q.to("/calls/{uuid}/messages/{seq}", uuid, strconv.Itoa(n))
	}
	body := []html.Part{html.P(
		html.Class("actions"),
		html.A(html.Class("button"), html.Href(q.to("/calls/{uuid}", uuid).With("m", strconv.Itoa(seq))), html.DataAttr("key", "Escape"), html.T("ui.detail.back_to_call")),
		html.If(seq > 1, html.A(html.Class("button"), html.Href(at(seq-1)), html.DataAttr("key", "k"), html.Icon("left"), html.T("ui.detail.previous"))),
		html.If(seq < c.Count, html.A(html.Class("button"), html.Href(at(seq+1)), html.DataAttr("key", "j"), html.T("ui.detail.next"), html.Icon("right"))),
	)}
	if m.KeysHidden {
		body = append(body, keysHidden())
	}
	for i := range m.Observations {
		o := &m.Observations[i]
		body = append(body, html.Div(
			html.Class("card"),
			html.Header(html.H2(html.Data(o.Node)), html.Span(html.Class("caption"), html.Data(q.format.Time(o.CorrectedAt))), q.correction(c, o)),
			html.Div(html.Class("body form"),
				html.P(way(o)), html.Pre(html.Class("raw"), html.Data(capturedText(o)))),
		))
	}
	return q.show(http.StatusOK, view{title: html.T("ui.detail.message.title", strconv.Itoa(seq), html.Data(what(m))), body: body})
}

// keysHidden says that what the page shows has media keys (008 FR-010).
func keysHidden() html.Node {
	return html.P(html.Class("secondary"), html.ID("keys-hidden"), html.T("ui.detail.keys_hidden"))
}

// way is where a message went, with its transport.
func way(o *api.Observation) html.Node {
	return html.Group(or(o.Src), html.Data(" → "), or(o.Dst), html.Span(html.Class("caption"), html.Data(" "+strings.ToUpper(deref(o.Transport)))))
}

// capturedText is a message as it is read: the end of its lines is not
// shown, any other byte that is not text is.
func capturedText(o *api.Observation) string {
	return strings.ReplaceAll(o.Text(), "\r\n", "\n")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
