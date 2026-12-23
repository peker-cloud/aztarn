// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package openapi

import (
	"strings"
	"testing"
)

const fixture = `{"paths": {
  "/things/{id}": {"get": {"parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}],
    "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Thing"}}}}}}},
  "/things/new": {"post": {"requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/New"}}}},
    "responses": {"201": {"content": {"application/json": {"schema": {"type": "object"}}}}, "default": {"$ref": "#/components/responses/Failure"}}}}},
 "components": {
  "responses": {"Failure": {"content": {"application/json": {"schema": {"type": "object", "properties": {"error": {"type": "string"}}}}}}},
  "schemas": {
   "New": {"type": "object", "properties": {"name": {"type": "string"}, "size": {"type": "integer"}}},
   "Thing": {"type": "object", "description": "A thing.", "required": ["name", "at", "in"], "properties": {
     "name": {"type": "string"}, "at": {"type": "string", "format": "date-time"}, "count": {"type": "integer", "minimum": 0},
     "in": {"allOf": [{"$ref": "#/components/schemas/New"}], "nullable": true}, "by": {"type": "object", "additionalProperties": {"type": "number"}},
     "list": {"type": "array", "items": {"type": "boolean"}}, "data": {"type": "string", "format": "byte"}}}}}}`

func parse(t *testing.T, s string) *Document {
	t.Helper()
	d, err := Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Requirements: 004/FR-011
func TestCheck(t *testing.T) {
	d := parse(t, fixture)
	for _, tc := range []struct{ body, why string }{
		{`{"name":"a","at":"2026-12-23T10:00:00.5Z","in":null}`, ""},
		{`{"name":"a","at":"2026-12-23T10:00:00Z","in":{"name":"b"},"count":18,"by":{"x":1.5},"list":[true],"data":"AA=="}`, ""},
		{`{"name":"a","at":"2026-12-23T10:00:00Z"}`, "in is absent"},
		{`{"name":null,"at":"2026-12-23T10:00:00Z","in":null}`, "name is null"},
		{`{"name":"a","at":"2026-12-23T10:00:00-03:00","in":null}`, "answer.at"},
		{`{"name":"a","at":"2026-12-23T10:00:00Z","in":null,"count":-1}`, "answer.count"},
		{`{"name":"a","at":"2026-12-23T10:00:00Z","in":null,"count":1.5}`, "answer.count"},
		{`{"name":"a","at":"2026-12-23T10:00:00Z","in":null,"other":1}`, "answer.other is not in the document"},
		{`{"name":"a","at":"2026-12-23T10:00:00Z","in":{"size":"1"}}`, "answer.in.size"},
		{`{"name":"a","at":"2026-12-23T10:00:00Z","in":null,"by":{"x":"1"}}`, "answer.by.x"},
		{`{"name":"a","at":"2026-12-23T10:00:00Z","in":null,"list":[true,null]}`, "answer.list[1] is null"},
		{`{"name":"a","at":"2026-12-23T10:00:00Z","in":null,"data":"?"}`, "answer.data"},
		{`[]`, "answer is not"},
		{`{`, "unexpected"},
	} {
		err := d.Check("GET", "/things/7?raw=false", 200, []byte(tc.body))
		if (err == nil) != (tc.why == "") || err != nil && !strings.Contains(err.Error(), tc.why) {
			t.Errorf("%s: %v, want %q", tc.body, err, tc.why)
		}
	}
	for _, tc := range []struct {
		method, path string
		status       int
		ok           bool
	}{{"POST", "/things/new", 201, true}, {"POST", "/things/new", 400, true}, {"POST", "/things/new", 200, false}, {"GET", "/other", 200, false}, {"GET", "/other", 404, true}, {"GET", "/things/7", 404, false}} {
		if err := d.Check(tc.method, tc.path, tc.status, []byte(`{}`)); (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	if _, err := Parse([]byte(`{"paths": {"/x": {"$ref": "#/components/schemas/None"}}}`)); err == nil {
		t.Error("a reference that leads nowhere")
	}
}

// Requirements: 004/FR-029
func TestBreaks(t *testing.T) {
	was := parse(t, fixture)
	for _, tc := range []struct{ old, new, why string }{
		{"A thing.", "Another text.", ""},
		{`"count":`, `"more": {"type": "string"}, "count":`, ""},
		{`"/things/new":`, `"/more": {"get": {"responses": {}}}, "/things/new":`, ""},
		{`"count": {"type": "integer", "minimum": 0},`, ``, "properties/count: is gone"},
		{`"count": {"type": "integer"`, `"count": {"type": "number"`, "changed from integer to number"},
		{`"name": {"type": "string"}, "at"`, `"name": {"type": "string", "nullable": true}, "at"`, "can be null now"},
		{`["name", "at", "in"]`, `["name", "in"]`, "at can be absent now"},
		{`"/things/new"`, `"/things/newer"`, "/things/new: is gone"},
		{`"New": {"type": "object",`, `"New": {"type": "object", "required": ["size"],`, "the body needs size now"},
		{`"parameters": [`, `"parameters": [{"name": "x", "in": "query", "required": true, "schema": {"type": "string"}},`, "x: is required now"},
		{`"name": "id"`, `"name": "uuid"`, "parameters/id: is gone"},
	} {
		if !strings.Contains(fixture, tc.old) {
			t.Fatalf("%s is not in the fixture", tc.old)
		}
		got := strings.Join(parse(t, strings.Replace(fixture, tc.old, tc.new, 1)).Breaks(was), "\n")
		if (got == "") != (tc.why == "") || !strings.Contains(got, tc.why) {
			t.Errorf("%s: %q, want %q", tc.new, got, tc.why)
		}
	}
}
