// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	_ "embed"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
)

// document is the OpenAPI document. tools/docgen makes it from Describe and
// the comments of the types (research R-17); `make check` fails when it
// differs from a new one.
//
//go:embed openapi.json
var document []byte

// Document returns the OpenAPI document that the API serves.
func Document() []byte { return slices.Clone(document) }

// Described is an endpoint as its document needs it.
type Described struct {
	Method, Path, Doc string
	Rule              access.Rule
	Vars, Params      []DescribedParam // of the path and of the query
	Body              reflect.Type     // nil without one
	Answer            reflect.Type     // json.RawMessage for any object; nil for a stream
	Text              string           // media type of the answer besides JSON
	Events            []DescribedEvent // of a stream
	Status            int
	Records           []accesslog.Action
}

// DescribedParam is a parameter of an endpoint.
type DescribedParam struct {
	Name, Doc, Kind string
	Many            bool
}

// DescribedEvent is an event of a stream.
type DescribedEvent struct {
	Name, Doc string
	Data      reflect.Type
}

// pathDocs describe the parts of paths that vary.
var pathDocs = map[string]string{
	"other": "`call_uuid` of the other call of a link.",
	"rule":  "ID of a rule.",
	"uuid":  "UUID, as a search returns it.",
	"id":    "ID, as a list returns it.",
	"name":  "Name of a provider in the configuration.",
}

// Describe returns every endpoint, in the order of the table.
func Describe() []Described {
	var out []Described
	for _, e := range table(&Options{}) {
		d := Described{
			Method: e.method, Path: e.path, Doc: e.doc, Rule: e.rule, Records: e.records,
			Answer: reflect.TypeOf(e.answer), Text: e.text, Status: e.success(),
		}
		for _, x := range e.events {
			d.Events = append(d.Events, DescribedEvent{x.name, x.doc, reflect.TypeOf(x.data)})
		}
		if e.body != nil {
			d.Body = reflect.TypeOf(e.body)
		}
		for _, p := range split(e.path) {
			if variable(p) {
				name := strings.Trim(p, "{}")
				d.Vars = append(d.Vars, DescribedParam{Name: name, Doc: pathDocs[name], Kind: "string"})
			}
		}
		for _, p := range e.params {
			kind := p.kind
			if kind == "" {
				kind = "string"
			}
			d.Params = append(d.Params, DescribedParam{p.name, p.doc, kind, p.many})
		}
		out = append(out, d)
	}
	return out
}

func (e *endpoint) success() int {
	if e.status == 0 {
		return http.StatusOK
	}
	return e.status
}
