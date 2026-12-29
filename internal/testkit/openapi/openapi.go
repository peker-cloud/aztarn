// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package openapi compares answers of the API with its OpenAPI document, and
// a document with an earlier one. It knows what the document of Aztarn uses.
package openapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

type object = map[string]any

// Document is an OpenAPI document.
type Document struct{ root object }

// Parse reads a document and resolves every reference in it.
func Parse(b []byte) (*Document, error) {
	d := &Document{}
	if err := json.Unmarshal(b, &d.root); err != nil {
		return nil, err
	}
	var err error
	d.walk(d.root, func(ref string) {
		if _, e := d.find(ref); e != nil {
			err = errors.Join(err, e)
		}
	})
	return d, err
}

func (d *Document) walk(v any, ref func(string)) {
	switch v := v.(type) {
	case object:
		if r, ok := v["$ref"].(string); ok {
			ref(r)
		}
		for _, x := range v {
			d.walk(x, ref)
		}
	case []any:
		for _, x := range v {
			d.walk(x, ref)
		}
	}
}

func (d *Document) find(ref string) (object, error) {
	path, ok := strings.CutPrefix(ref, "#/")
	at := d.root
	for _, p := range strings.Split(path, "/") {
		next, is := at[p].(object)
		ok = ok && is
		at = next
	}
	if !ok {
		return nil, fmt.Errorf("the reference %s leads nowhere", ref)
	}
	return at, nil
}

// resolve follows a reference, also one alone in allOf.
func (d *Document) resolve(s object) object {
	if all, ok := s["allOf"].([]any); ok && len(all) == 1 {
		s, _ = all[0].(object)
	}
	if r, ok := s["$ref"].(string); ok {
		s, _ = d.find(r) // Parse looked at it
	}
	return s
}

func sub(o object, keys ...string) object {
	for _, k := range keys {
		o, _ = o[k].(object)
	}
	return o
}

// Endpoints lists "GET /path" of every endpoint, sorted.
func (d *Document) Endpoints() []string {
	var out []string
	for path, v := range sub(d.root, "paths") {
		for method := range v.(object) {
			out = append(out, strings.ToUpper(method)+" "+path)
		}
	}
	slices.Sort(out)
	return out
}

// Check compares an answer with the schema of its endpoint. path is below
// the server address, with or without a query. What the document does not
// name is an error.
func (d *Document) Check(method, path string, status int, body []byte) error {
	path, _, _ = strings.Cut(path, "?")
	op, name := d.operation(method, path)
	if op == nil {
		if status < http.StatusBadRequest {
			return fmt.Errorf("%s %s is not in the document", method, path)
		}
		name, op = "an unknown path", object{"responses": object{"default": object{"$ref": "#/components/responses/Failure"}}}
	}
	answers := sub(op, "responses")
	answer, ok := answers[strconv.Itoa(status)].(object)
	if !ok && status >= http.StatusBadRequest {
		answer, ok = answers["default"].(object)
	}
	if !ok {
		return fmt.Errorf("%s %s: the document has no answer %d", method, name, status)
	}
	schema := sub(d.resolve(answer), "content", "application/json", "schema")
	if schema == nil {
		return fmt.Errorf("%s %s: the answer %d has no schema", method, name, status)
	}
	if err := d.body(schema, body); err != nil {
		return fmt.Errorf("%s %s %d: %w", method, name, status, err)
	}
	return nil
}

// CheckEvent compares the data of an event of a stream with its schema.
func (d *Document) CheckEvent(path, name string, data []byte) error {
	op, _ := d.operation(http.MethodGet, path)
	schema := sub(op, "x-aztarn-events", name, "schema")
	if schema == nil {
		return fmt.Errorf("the event %s of %s is not in the document", name, path)
	}
	if err := d.body(schema, data); err != nil {
		return fmt.Errorf("the event %s of %s: %w", name, path, err)
	}
	return nil
}

func (d *Document) body(schema object, b []byte) error {
	e := json.NewDecoder(bytes.NewReader(b))
	e.UseNumber()
	var v any
	if err := e.Decode(&v); err != nil {
		return err
	}
	return d.value(schema, v, "answer")
}

func (d *Document) operation(method, path string) (object, string) {
	parts := strings.Split(path, "/")
	var found object
	name, fixed := "", -1
	for p, v := range sub(d.root, "paths") {
		want := strings.Split(p, "/")
		op, ok := v.(object)[strings.ToLower(method)].(object)
		if !ok || len(want) != len(parts) {
			continue
		}
		same := 0
		for i := range want {
			switch {
			case want[i] == parts[i]:
				same++
			case !strings.HasPrefix(want[i], "{"):
				ok = false
			}
		}
		if ok && same > fixed {
			found, name, fixed = op, p, same
		}
	}
	return found, name
}

func (d *Document) value(s object, v any, at string) error {
	if v == nil {
		if s["nullable"] == true {
			return nil
		}
		return fmt.Errorf("%s is null", at)
	}
	s = d.resolve(s)
	is := func(ok bool) error {
		if !ok {
			return fmt.Errorf("%s is not of type %v %v: %.80v", at, s["type"], s["format"], v)
		}
		return nil
	}
	switch s["type"] {
	case nil: // a value of any type
		return nil
	case "string":
		text, ok := v.(string)
		switch s["format"] {
		case "date-time":
			t, err := time.Parse(time.RFC3339Nano, text)
			ok = ok && err == nil && t.Location() == time.UTC
		case "byte":
			_, err := base64.StdEncoding.DecodeString(text)
			ok = ok && err == nil
		}
		return is(ok)
	case "boolean":
		_, ok := v.(bool)
		return is(ok)
	case "number":
		_, ok := v.(json.Number)
		return is(ok)
	case "integer":
		n, _ := v.(json.Number)
		_, err := strconv.ParseInt(n.String(), 10, 64)
		return is(err == nil && (s["minimum"] == nil || !strings.HasPrefix(n.String(), "-")))
	case "array":
		l, ok := v.([]any)
		for i, x := range l {
			if err := d.value(sub(s, "items"), x, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
		return is(ok)
	case "object":
		o, ok := v.(object)
		if !ok {
			return is(false)
		}
		return d.members(s, o, at)
	}
	return fmt.Errorf("%s: unknown type %v in the document", at, s["type"])
}

func (d *Document) members(s, o object, at string) error {
	props, every := sub(s, "properties"), sub(s, "additionalProperties")
	if props == nil && every == nil { // any object
		return nil
	}
	required, _ := s["required"].([]any)
	for _, name := range required {
		if _, ok := o[name.(string)]; !ok {
			return fmt.Errorf("%s.%v is absent", at, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(o)) {
		p, ok := props[name].(object)
		if !ok {
			p = every
		}
		if p == nil {
			return fmt.Errorf("%s.%s is not in the document", at, name)
		}
		if err := d.value(p, o[name], at+"."+name); err != nil {
			return err
		}
	}
	return nil
}

// texts can change in any version.
var texts = []string{"description", "summary"}

// Breaks lists what of an earlier document is gone or changed in d, and what
// d newly demands of a request (004 FR-029). What d adds is not listed.
func (d *Document) Breaks(earlier *Document) []string {
	var out []string
	add := func(at, what string) { out = append(out, strings.TrimPrefix(at, "/")+": "+what) }
	var compare func(at string, was, is any)
	compare = func(at string, was, is any) {
		switch was := was.(type) {
		case object:
			now, ok := is.(object)
			if !ok {
				add(at, "is gone or changed")
				return
			}
			for _, k := range slices.Sorted(maps.Keys(was)) {
				if slices.Contains(texts, k) && !strings.HasSuffix(at, "/properties") {
					continue
				}
				if v, ok := now[k]; ok {
					compare(at+"/"+k, was[k], v)
				} else {
					add(at+"/"+k, "is gone")
				}
			}
			if now["nullable"] == true && was["nullable"] != true {
				add(at, "can be null now")
			}
		case []any:
			now, _ := is.([]any)
			named := func(l []any, name any, in any) any {
				for _, x := range l {
					if o, ok := x.(object); ok && o["name"] == name && o["in"] == in {
						return x
					}
				}
				return nil
			}
			if strings.HasSuffix(at, "/parameters") {
				for _, p := range was {
					o := p.(object)
					compare(fmt.Sprintf("%s/%v", at, o["name"]), p, named(now, o["name"], o["in"]))
				}
				for _, p := range now {
					if o := p.(object); o["required"] == true && named(was, o["name"], o["in"]) == nil {
						add(fmt.Sprintf("%s/%v", at, o["name"]), "is required now")
					}
				}
				return
			}
			if strings.HasSuffix(at, "/x-aztarn-access-record") {
				for _, x := range was {
					if !slices.Contains(now, x) {
						add(at, fmt.Sprintf("%v is gone", x))
					}
				}
				return
			}
			if strings.HasSuffix(at, "/required") { // of an object
				for _, x := range was {
					if !slices.Contains(now, x) {
						add(at, fmt.Sprintf("%v can be absent now", x))
					}
				}
				return
			}
			if !reflect.DeepEqual(was, is) {
				add(at, "changed")
			}
		default:
			if !reflect.DeepEqual(was, is) {
				add(at, fmt.Sprintf("changed from %v to %v", was, is))
			}
		}
	}
	compare("/paths", earlier.root["paths"], d.root["paths"])
	compare("/components", earlier.root["components"], d.root["components"])
	for _, e := range d.Endpoints() {
		method, path, _ := strings.Cut(e, " ")
		body := func(x *Document) (object, bool) {
			op := sub(x.root, "paths", path, strings.ToLower(method))
			b := sub(op, "requestBody")
			return x.resolve(sub(b, "content", "application/json", "schema")), op != nil
		}
		is, _ := body(d)
		was, existed := body(earlier)
		required, _ := is["required"].([]any)
		before, _ := was["required"].([]any)
		for _, name := range required {
			if existed && !slices.Contains(before, name) {
				add("/paths"+path, fmt.Sprintf("the body needs %v now", name))
			}
		}
		if existed && was == nil && is != nil {
			add("/paths"+path, "needs a body now")
		}
	}
	return out
}
