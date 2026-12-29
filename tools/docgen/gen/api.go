// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package gen

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/tools/docslib"
)

// The API reference: the OpenAPI document that the collector serves, and
// the page made from the same description (004 research R-17). Texts are the
// comments of the Go types; both are English, as the API is.

const (
	module       = "github.com/peker-cloud/aztarn/"
	documentFile = "internal/api/openapi.json"
)

// object is a JSON object that keeps the order of its members.
type object []member

type member struct {
	name  string
	value any
}

func (o object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		name, err := json.Marshal(m.name)
		if err != nil {
			return nil, err
		}
		var v bytes.Buffer
		e := json.NewEncoder(&v)
		e.SetEscapeHTML(false)
		if err := e.Encode(m.value); err != nil {
			return nil, err
		}
		b.Write(name)
		b.WriteByte(':')
		b.Write(bytes.TrimSpace(v.Bytes()))
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// kind is the type of a value in JSON.
type kind struct {
	name   string // string, time, bytes, integer, count, number, boolean, value (of any type), any (object), list, map or the name of an object
	elem   *kind  // of a list or map
	object bool
	null   bool     // an element of a list that can be null
	values []string // known ones of a named text
}

type apiField struct {
	name     string
	kind     kind
	null     bool
	optional bool
	doc      string
}

type apiObject struct {
	name, doc string
	fields    []apiField
	from      reflect.Type
}

// comments are those of the types of a package.
type comments struct {
	types  map[string]string            // by type
	fields map[string]map[string]string // by type and Go name
	values map[string][]string          // constants of a text type
}

type apiTypes struct {
	root     string
	packages map[string]*comments
	objects  []*apiObject
	byName   map[string]*apiObject
}

// internalNotes are references to documents that a reader of the API does not
// have.
var internalNotes = regexp.MustCompile(` ?\([^)]*(contracts/|\.md|FR-|R-\d)[^)]*\)`)

// sentence is a comment as a sentence for readers of the API: without the
// name with which Go comments begin.
func sentence(name string, groups ...*ast.CommentGroup) string {
	for _, g := range groups {
		s := internalNotes.ReplaceAllString(strings.Join(strings.Fields(g.Text()), " "), "")
		for _, verb := range []string{" is ", " are ", ": ", " "} {
			if rest, ok := strings.CutPrefix(s, name+verb); ok {
				s = rest
				break
			}
		}
		if s != "" {
			s = strings.ToUpper(s[:1]) + s[1:]
			if !strings.HasSuffix(s, ".") {
				s += "."
			}
			return s
		}
	}
	return ""
}

// read returns the comments of a package of this repository.
func (a *apiTypes) read(path string) (*comments, error) {
	if c := a.packages[path]; c != nil {
		return c, nil
	}
	rel, ok := strings.CutPrefix(path, module)
	if !ok {
		return nil, fmt.Errorf("docgen: the API uses a type of %s", path)
	}
	files, err := filepath.Glob(filepath.Join(a.root, filepath.FromSlash(rel), "*.go"))
	if err != nil || len(files) == 0 {
		return nil, errors.Join(err, fmt.Errorf("docgen: no source files of %s", path))
	}
	c := &comments{types: map[string]string{}, fields: map[string]map[string]string{}, values: map[string][]string{}}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		b, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, b, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, s := range g.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					c.addType(g, s)
				case *ast.ValueSpec:
					c.addValues(g, s)
				}
			}
		}
	}
	a.packages[path] = c
	return c, nil
}

func (c *comments) addType(g *ast.GenDecl, s *ast.TypeSpec) {
	c.types[s.Name.Name] = sentence(s.Name.Name, s.Doc, g.Doc)
	st, ok := s.Type.(*ast.StructType)
	if !ok {
		return
	}
	of := map[string]string{}
	for _, f := range st.Fields.List {
		for _, n := range f.Names {
			of[n.Name] = sentence(n.Name, f.Doc, f.Comment)
		}
	}
	c.fields[s.Name.Name] = of
}

func (c *comments) addValues(g *ast.GenDecl, s *ast.ValueSpec) {
	id, ok := s.Type.(*ast.Ident)
	if g.Tok != token.CONST || !ok {
		return
	}
	for _, v := range s.Values {
		if l, ok := v.(*ast.BasicLit); ok && l.Kind == token.STRING {
			if text, err := strconv.Unquote(l.Value); err == nil {
				c.values[id.Name] = append(c.values[id.Name], text)
			}
		}
	}
}

var (
	timeType      = reflect.TypeFor[time.Time]()
	rawType       = reflect.TypeFor[json.RawMessage]()
	marshalerType = reflect.TypeFor[json.Marshaler]()
)

func (a *apiTypes) kindOf(t reflect.Type) (kind, error) {
	switch {
	case t == timeType:
		return kind{name: "time"}, nil
	case t == rawType:
		return kind{name: "any"}, nil
	case t.Implements(marshalerType) || reflect.PointerTo(t).Implements(marshalerType):
		return kind{}, fmt.Errorf("docgen: %s writes its own JSON, which the document cannot describe", t)
	}
	switch t.Kind() {
	case reflect.String:
		k := kind{name: "string"}
		if t.PkgPath() != "" {
			c, err := a.read(t.PkgPath())
			if err != nil {
				return k, err
			}
			k.values = c.values[t.Name()]
		}
		return k, nil
	case reflect.Bool:
		return kind{name: "boolean"}, nil
	case reflect.Float32, reflect.Float64:
		return kind{name: "number"}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return kind{name: "integer"}, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return kind{name: "count"}, nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return kind{name: "bytes"}, nil
		}
		of, null := t.Elem(), false
		if of.Kind() == reflect.Pointer {
			of, null = of.Elem(), true
		}
		e, err := a.kindOf(of)
		e.null = null
		return kind{name: "list", elem: &e}, err
	case reflect.Interface:
		return kind{name: "value"}, nil
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			break
		}
		e, err := a.kindOf(t.Elem())
		return kind{name: "map", elem: &e}, err
	case reflect.Struct:
		if t.Name() == "" {
			break
		}
		return kind{name: t.Name(), object: true}, a.add(t)
	}
	return kind{}, fmt.Errorf("docgen: the document cannot describe %s", t)
}

// add describes a struct and those that it uses.
func (a *apiTypes) add(t reflect.Type) error {
	if o := a.byName[t.Name()]; o != nil {
		if o.from != t {
			return fmt.Errorf("docgen: %s and %s would have the same name in the document", o.from, t)
		}
		return nil
	}
	c, err := a.read(t.PkgPath())
	if err != nil {
		return err
	}
	o := &apiObject{name: t.Name(), doc: c.types[t.Name()], from: t}
	a.byName[t.Name()] = o
	a.objects = append(a.objects, o)
	o.fields, err = a.fields(t)
	return err
}

// fields lists the members of a struct as encoding/json writes them: those
// of an embedded struct are its own, unless it declares the name itself.
func (a *apiTypes) fields(t reflect.Type) ([]apiField, error) {
	c, err := a.read(t.PkgPath())
	if err != nil {
		return nil, err
	}
	var out []apiField
	own := map[string]bool{}
	for i := range t.NumField() {
		f := t.Field(i)
		tag, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous && tag == "" {
			in, err := a.fields(f.Type)
			if err != nil {
				return nil, err
			}
			out = append(out, in...)
			continue
		}
		if tag == "-" || !f.IsExported() {
			continue
		}
		if tag == "" {
			return nil, fmt.Errorf("docgen: %s.%s has no JSON name", t, f.Name)
		}
		x := apiField{name: tag, optional: strings.Contains(options, "omit"), doc: c.fields[t.Name()][f.Name]}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			// One that is left out when empty is never null.
			ft, x.null = ft.Elem(), !x.optional
		}
		if x.kind, err = a.kindOf(ft); err != nil {
			return nil, fmt.Errorf("%w (%s.%s)", err, t, f.Name)
		}
		out = slices.DeleteFunc(out, func(y apiField) bool { return y.name == tag && !own[tag] })
		own[tag] = true
		out = append(out, x)
	}
	return out, nil
}

func (k *kind) schema() object {
	if k.object {
		return object{{"$ref", "#/components/schemas/" + k.name}}
	}
	switch k.name {
	case "time":
		return object{{"type", "string"}, {"format", "date-time"}}
	case "bytes":
		return object{{"type", "string"}, {"format", "byte"}}
	case "integer":
		return object{{"type", "integer"}, {"format", "int64"}}
	case "count":
		return object{{"type", "integer"}, {"format", "int64"}, {"minimum", 0}}
	case "any":
		return object{{"type", "object"}}
	case "value":
		return object{}
	case "list":
		items := k.elem.schema()
		if k.elem.null {
			items = append(items, member{"nullable", true})
		}
		return object{{"type", "array"}, {"items", items}}
	case "map":
		return object{{"type", "object"}, {"additionalProperties", k.elem.schema()}}
	}
	return object{{"type", k.name}}
}

func (f *apiField) schema() object {
	s, doc := f.kind.schema(), f.about(text["en"])
	if f.kind.object && (f.null || doc != "") { // nothing can stand beside a $ref in OpenAPI 3.0
		s = object{{"allOf", []object{s}}}
	}
	if f.null {
		s = append(s, member{"nullable", true})
	}
	if doc != "" {
		s = append(s, member{"description", doc})
	}
	return s
}

// about is the comment of a field with the values that are known. Those are
// not an enum: a later version can add some.
func (f *apiField) about(t map[string]string) string {
	doc := f.doc
	k := &f.kind
	for k.elem != nil {
		k = k.elem
	}
	if len(k.values) > 0 {
		doc += " " + fmt.Sprintf(t["api.values"], "`"+strings.Join(k.values, "`, `")+"`")
	}
	return strings.TrimSpace(doc)
}

func (o *apiObject) schema() object {
	var props object
	required := []string{}
	for i := range o.fields {
		f := &o.fields[i]
		props = append(props, member{f.name, f.schema()})
		if !f.optional {
			required = append(required, f.name)
		}
	}
	s := object{{"type", "object"}}
	if o.doc != "" {
		s = append(s, member{"description", o.doc})
	}
	if len(required) > 0 {
		s = append(s, member{"required", required})
	}
	return append(s, member{"properties", props})
}

// operationID names an endpoint: getCallsByUuid.
func operationID(d *api.Described) string {
	out := strings.ToLower(d.Method)
	upper := func(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
	for _, p := range strings.FieldsFunc(d.Path, func(r rune) bool { return strings.ContainsRune("/-.", r) }) {
		if v := strings.Trim(p, "{}"); v != p {
			out += "By" + upper(v)
		} else {
			out += upper(p)
		}
	}
	return out
}

var refusals = []struct {
	status, name, doc string
	applies           func(d *api.Described) bool
}{
	{"400", "BadRequest", "The request, query, range or cursor is not valid.", func(d *api.Described) bool { return len(d.Params) > 0 || d.Body != nil }},
	{"401", "Unauthorized", "There is no token, or it is not valid.", func(d *api.Described) bool { return !d.Rule.Public }},
	{"403", "Forbidden", "Whoever asks lacks the permission, or has limits and this is of the whole installation.", func(d *api.Described) bool { return !d.Rule.Public }},
	{"404", "NotFound", "It is unknown, or outside what the token may see.", func(d *api.Described) bool { return len(d.Vars) > 0 }},
	{"429", "TooManyRequests", "Too many requests; Retry-After says when to try again.", func(*api.Described) bool { return true }},
	{"503", "Unavailable", "The storage or a record is not available, or there are too many searches; Retry-After says when to try again.", func(d *api.Described) bool { return !d.Rule.Public }},
	{"default", "Failure", "Any other error.", func(*api.Described) bool { return true }},
}

func jsonContent(s object) member {
	return member{"content", object{{"application/json", object{{"schema", s}}}}}
}

func apiDocument(a *apiTypes, list []api.Described) ([]byte, error) {
	var paths object
	seen := map[string]bool{}
	for i := range list {
		d := &list[i]
		content, events := member{}, object{}
		if d.Answer != nil {
			answer, err := a.kindOf(d.Answer)
			if err != nil {
				return nil, err
			}
			content = jsonContent(answer.schema())
			if d.Text != "" {
				content.value = append(content.value.(object), member{d.Text, object{{"schema", object{{"type", "string"}}}}})
			}
		} else {
			content = member{"content", object{{"text/event-stream", object{{"schema", object{{"type", "string"}}}}}}}
			for _, e := range d.Events {
				k, err := a.kindOf(e.Data)
				if err != nil {
					return nil, err
				}
				events = append(events, member{e.Name, object{{"description", e.Doc}, {"schema", k.schema()}}})
			}
		}
		id := operationID(d)
		if seen[id] {
			return nil, fmt.Errorf("docgen: two endpoints would be named %s", id)
		}
		seen[id] = true
		op := object{{"operationId", id}, {"summary", d.Doc}}
		if d.Rule.Public {
			op = append(op, member{"security", []object{}})
		} else {
			op = append(op, member{"x-aztarn-permission", d.Rule.Permission})
			if len(d.Rule.Or) > 0 {
				op = append(op, member{"x-aztarn-permission-or", d.Rule.Or})
			}
			op = append(op, member{"x-aztarn-node-tokens", !d.Rule.Whole})
		}
		if len(d.Records) > 0 {
			op = append(op, member{"x-aztarn-access-record", d.Records})
		}
		var params []object
		for _, p := range d.Vars {
			if p.Doc == "" {
				return nil, fmt.Errorf("docgen: {%s} of %s has no description", p.Name, d.Path)
			}
			params = append(params, object{{"name", p.Name}, {"in", "path"}, {"required", true}, {"description", p.Doc}, {"schema", object{{"type", p.Kind}}}})
		}
		for _, p := range d.Params {
			s := object{{"type", p.Kind}}
			if p.Many {
				s = object{{"type", "array"}, {"items", s}}
			}
			params = append(params, object{{"name", p.Name}, {"in", "query"}, {"description", p.Doc}, {"schema", s}})
		}
		if len(params) > 0 {
			op = append(op, member{"parameters", params})
		}
		if d.Body != nil {
			k, err := a.kindOf(d.Body)
			if err != nil {
				return nil, err
			}
			op = append(op, member{"requestBody", object{{"required", true}, jsonContent(k.schema())}})
		}
		if len(events) > 0 {
			op = append(op, member{"x-aztarn-events", events})
		}
		responses := object{{strconv.Itoa(d.Status), object{{"description", "The answer."}, content}}}
		for _, r := range refusals {
			if r.applies(d) {
				responses = append(responses, member{r.status, object{{"$ref", "#/components/responses/" + r.name}}})
			}
		}
		op = append(op, member{"responses", responses})
		m := member{strings.ToLower(d.Method), op}
		if j := slices.IndexFunc(paths, func(p member) bool { return p.name == d.Path }); j >= 0 {
			paths[j].value = append(paths[j].value.(object), m)
		} else {
			paths = append(paths, member{d.Path, object{m}})
		}
	}
	failure, err := a.kindOf(reflect.TypeFor[api.Error]())
	if err != nil {
		return nil, err
	}
	// Every field of a request may be left out: the text says what then
	// applies.
	for i := range list {
		if list[i].Body != nil {
			for j := range a.byName[list[i].Body.Name()].fields {
				a.byName[list[i].Body.Name()].fields[j].optional = true
			}
		}
	}
	var schemas, responses object
	for _, name := range slices.Sorted(maps.Keys(a.byName)) {
		schemas = append(schemas, member{name, a.byName[name].schema()})
	}
	for _, r := range refusals {
		responses = append(responses, member{r.name, object{{"description", r.doc}, jsonContent(failure.schema())}})
	}
	b, err := json.MarshalIndent(object{
		{"openapi", "3.0.3"},
		{"info", object{
			{"title", "Aztarn API"},
			{"version", "1"},
			{"description", "Search and read the calls that Aztarn stores. What is not known is null. Later versions can add fields, endpoints and values: ignore those that you do not know."},
			{"license", object{{"name", "AGPL-3.0-or-later"}, {"url", "https://www.gnu.org/licenses/agpl-3.0.html"}}},
		}},
		{"servers", []object{{{"url", api.Base}}}},
		{"security", []object{{{"token", []string{}}}, {{"session", []string{}}}}},
		{"paths", paths},
		{"components", object{
			{"securitySchemes", object{
				{"token", object{{"type", "http"}, {"scheme", "bearer"}, {"description", "A token of aztarn collector api-token create."}}},
				{"session", object{{"type", "apiKey"}, {"in", "cookie"}, {"name", api.CookieSecure}, {"description", "The session of a person in the web interface; " + api.CookieLocal + " on this host without encryption. A request with a token does not use it."}}},
			}},
			{"responses", responses},
			{"schemas", schemas},
		}},
	}, "", "  ")
	return append(b, '\n'), err
}

func apiPage(src Sources) (Page, error) {
	p := Page{Path: "reference/api.md", Generator: "docgen:api", Section: 5, Title: map[string]string{}, Body: map[string]string{}, Stub: len(src.API) == 0}
	for _, lang := range docslib.Languages {
		p.Title[lang] = text[lang]["api.title"]
		p.Body[lang] = fmt.Sprintf("\n# %s\n\n%s\n", text[lang]["api.title"], text[lang]["api.empty"])
	}
	if p.Stub {
		return p, nil
	}
	a := &apiTypes{root: src.Root, packages: map[string]*comments{}, byName: map[string]*apiObject{}}
	doc, err := apiDocument(a, src.API)
	if err != nil {
		return p, err
	}
	p.Files = map[string][]byte{documentFile: doc}
	for _, lang := range docslib.Languages {
		if p.Body[lang], err = apiBody(src, a, lang); err != nil {
			return p, err
		}
	}
	return p, nil
}

func apiBody(src Sources, a *apiTypes, lang string) (string, error) {
	t := text[lang]
	var b strings.Builder
	fmt.Fprintf(&b, "\n# %s\n\n%s\n\n%s\n\n## %s\n", t["api.title"], t["api.intro"], t["api.rules"], t["api.endpoints"])
	for i := range src.API {
		d := &src.API[i]
		fmt.Fprintf(&b, "\n### %s %s\n\n%s", d.Method, strings.NewReplacer("{", "", "}", "").Replace(d.Path), d.Doc)
		switch {
		case d.Rule.Public:
			b.WriteString(" " + t["api.public"])
		case d.Rule.Anyone:
			b.WriteString(" " + t["api.anyone"])
		case d.Rule.Reads:
			b.WriteString(" " + t["api.person_reads"])
		case d.Rule.Person:
			b.WriteString(" " + t["api.person"])
		default:
			fmt.Fprintf(&b, " "+t["api.permission"], d.Rule.Permission)
			for _, p := range d.Rule.Or {
				fmt.Fprintf(&b, " "+t["api.or"], p)
			}
		}
		if d.Rule.Whole {
			b.WriteString(" " + t["api.whole"])
		}
		for _, r := range d.Records {
			fmt.Fprintf(&b, " "+t["api.record"], r)
		}
		fmt.Fprintf(&b, "\n\n```text\n%s %s%s\n```\n", d.Method, api.Base, d.Path)
		if len(d.Vars)+len(d.Params) > 0 {
			fmt.Fprintf(&b, "\n%s\n%s\n", t["api.params"], separator(t["api.params"]))
			for _, p := range slices.Concat(d.Vars, d.Params) {
				doc := p.Doc
				if p.Many {
					doc += " " + t["api.repeated"]
				}
				fmt.Fprintf(&b, "| `%s` | %s | %s |\n", p.Name, p.Kind, cell(doc))
			}
		}
		if d.Body != nil {
			k, err := a.kindOf(d.Body)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&b, "\n"+t["api.body"]+"\n", k.shown(t))
		}
		if d.Answer == nil {
			fmt.Fprintf(&b, "\n"+t["api.stream"]+"\n\n%s\n%s\n", d.Status, t["api.events"], separator(t["api.events"]))
			for _, e := range d.Events {
				k, err := a.kindOf(e.Data)
				if err != nil {
					return "", err
				}
				fmt.Fprintf(&b, "| `%s` | %s | %s |\n", e.Name, k.shown(t), cell(e.Doc))
			}
			continue
		}
		k, err := a.kindOf(d.Answer)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "\n"+t["api.answer"]+"\n", d.Status, k.shown(t))
	}
	fmt.Fprintf(&b, "\n## %s\n", t["api.objects"])
	for _, name := range slices.Sorted(maps.Keys(a.byName)) {
		o := a.byName[name]
		fmt.Fprintf(&b, "\n### %s\n\n", o.name)
		if o.doc != "" {
			b.WriteString(o.doc + "\n\n")
		}
		fmt.Fprintf(&b, "%s\n%s\n", t["api.object"], separator(t["api.object"]))
		for i := range o.fields {
			f := &o.fields[i]
			shown := f.kind.shown(t)
			if f.null {
				shown = fmt.Sprintf(t["api.null"], shown)
			}
			doc := f.about(t)
			if f.optional {
				doc = strings.TrimSpace(doc + " " + t["api.optional"])
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s |\n", f.name, shown, cell(doc))
		}
	}
	fmt.Fprintf(&b, "\n## %s\n\n%s\n\n%s\n%s\n", t["api.fields"], t["api.fields_intro"], t["api.fields_table"], separator(t["api.fields_table"]))
	for _, f := range query.Fields() {
		desc, err := lookup(src, lang, f.Description)
		if err != nil {
			return "", err
		}
		if len(f.Values) > 0 {
			desc += " " + fmt.Sprintf(t["api.values"], "`"+strings.Join(f.Values, "`, `")+"`")
		}
		names := "`" + strings.Join(append([]string{f.Name}, f.Aliases...), "`, `") + "`"
		unit := f.Unit
		if unit == "" {
			unit = "-"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", names, f.Type, joined(f.Operators), joined(f.Where), unit, cell(desc))
	}
	return b.String(), nil
}

func joined[T ~string](l []T) string {
	out := make([]string, len(l))
	for i, x := range l {
		out[i] = "`" + string(x) + "`"
	}
	return strings.Join(out, ", ")
}

func (k *kind) shown(t map[string]string) string {
	if k.object {
		return fmt.Sprintf("[%s](#%s)", k.name, strings.ToLower(k.name))
	}
	switch k.name {
	case "count":
		return "integer"
	case "any":
		return "object"
	case "value":
		return "any"
	case "bytes":
		return "string (base64)"
	case "time":
		return "string (RFC 3339)"
	case "list":
		shown := k.elem.shown(t)
		if k.elem.null {
			shown = fmt.Sprintf(t["api.null"], shown)
		}
		return fmt.Sprintf(t["api.list"], shown)
	case "map":
		return fmt.Sprintf(t["api.map"], k.elem.shown(t))
	}
	return k.name
}
