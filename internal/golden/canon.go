// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package golden runs the golden capture corpus (spec 012 FR-002): case
// loading and validation, the stage registry, canonical YAML for expected
// results, and readable diffs.
package golden

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Node is a value of a canonical YAML document. Build documents with NewMap,
// List and the scalar constructors; Marshal writes them in the one canonical
// form (contracts/golden-case.md): keys in insertion order, block style,
// two-space indentation, integers for microseconds, three decimals for
// fractions, and quotes only where a plain scalar would read back differently.
type Node interface {
	write(b *bytes.Buffer, indent int)
}

// Map is an ordered mapping.
type Map struct {
	keys []string
	vals []Node
}

// NewMap returns an empty ordered map.
func NewMap() *Map { return &Map{} }

// Set appends key with value v and returns m. It panics on a duplicate key.
func (m *Map) Set(key string, v Node) *Map {
	for _, k := range m.keys {
		if k == key {
			panic("golden: duplicate key " + strconv.Quote(key))
		}
	}
	m.keys = append(m.keys, key)
	m.vals = append(m.vals, v)
	return m
}

// Len returns the number of entries.
func (m *Map) Len() int { return len(m.keys) }

// List is a sequence.
type List []Node

type scalar string // already rendered

// Str is a string scalar.
func Str(s string) Node { return scalar(quote(s)) }

// Int is an integer scalar.
func Int(i int64) Node { return scalar(strconv.FormatInt(i, 10)) }

// Micros renders a duration or a time offset as integer microseconds.
func Micros(d time.Duration) Node { return Int(d.Microseconds()) }

// Decimal3 renders a fraction with exactly three decimals.
func Decimal3(f float64) Node {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		panic("golden: Decimal3 of " + strconv.FormatFloat(f, 'g', -1, 64))
	}
	s := strconv.FormatFloat(f, 'f', 3, 64)
	if s == "-0.000" {
		s = "0.000"
	}
	return scalar(s)
}

// Bool is a boolean scalar.
func Bool(b bool) Node { return scalar(strconv.FormatBool(b)) }

// Addr renders ip:port (IPv6 in brackets).
func Addr(a netip.AddrPort) Node { return Str(a.String()) }

// Null is the null scalar.
func Null() Node { return scalar("null") }

// Marshal returns the canonical bytes of n, ending with a newline.
func Marshal(n Node) []byte {
	var b bytes.Buffer
	switch v := n.(type) {
	case *Map:
		if v.Len() == 0 {
			b.WriteString("{}\n")
		} else {
			v.write(&b, 0)
		}
	case List:
		if len(v) == 0 {
			b.WriteString("[]\n")
		} else {
			v.write(&b, 0)
		}
	default:
		n.write(&b, 0)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

func (s scalar) write(b *bytes.Buffer, _ int) { b.WriteString(string(s)) }

func pad(b *bytes.Buffer, n int) {
	for range n {
		b.WriteByte(' ')
	}
}

// write emits the map's lines; the first line is not indented (the caller
// has positioned the cursor), the others are indented by indent.
func (m *Map) write(b *bytes.Buffer, indent int) {
	for i, k := range m.keys {
		if i > 0 {
			pad(b, indent)
		}
		b.WriteString(quote(k))
		b.WriteByte(':')
		writeValue(b, m.vals[i], indent)
	}
}

func (l List) write(b *bytes.Buffer, indent int) {
	for i, v := range l {
		if i > 0 {
			pad(b, indent)
		}
		b.WriteString("- ")
		switch x := v.(type) {
		case *Map:
			if x.Len() == 0 {
				b.WriteString("{}\n")
			} else {
				x.write(b, indent+2)
			}
		case List:
			if len(x) == 0 {
				b.WriteString("[]\n")
			} else {
				x.write(b, indent+2)
			}
		default:
			v.write(b, indent)
			b.WriteByte('\n')
		}
	}
}

// writeValue writes the value after "key:" for a key at indent.
func writeValue(b *bytes.Buffer, v Node, indent int) {
	switch x := v.(type) {
	case *Map:
		if x.Len() == 0 {
			b.WriteString(" {}\n")
			return
		}
		b.WriteByte('\n')
		pad(b, indent+2)
		x.write(b, indent+2)
	case List:
		if len(x) == 0 {
			b.WriteString(" []\n")
			return
		}
		b.WriteByte('\n')
		pad(b, indent+2)
		x.write(b, indent+2)
	default:
		b.WriteByte(' ')
		v.write(b, indent)
		b.WriteByte('\n')
	}
}

var plainRe = regexp.MustCompile(`^[\p{L}\p{N}_./+\-][\p{L}\p{N}_./+\-:()\[\] ]*$`)

// quote returns s as a plain scalar when that reads back as the same string,
// and as a double-quoted scalar otherwise.
func quote(s string) string {
	if plainRe.MatchString(s) && !strings.HasSuffix(s, " ") && !strings.HasSuffix(s, ":") &&
		!strings.Contains(s, ": ") && !strings.Contains(s, " #") && !strings.HasPrefix(s, "- ") &&
		!strings.ContainsAny(s[:1], "[]") && readsBackAsString(s) {
		return s
	}
	return strconv.Quote(s)
}

func readsBackAsString(s string) bool {
	var v any
	if err := yaml.Unmarshal([]byte("v: "+s), &v); err != nil {
		return false
	}
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	got, ok := m["v"].(string)
	return ok && got == s
}

// Canonicalize parses YAML and writes it back in canonical form, keeping key
// order. Anchors, aliases, tags other than the core ones and duplicate keys
// are rejected.
func Canonicalize(in []byte) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(in, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		return []byte("null\n"), nil
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, errors.New("golden: expected one YAML document")
	}
	n, err := fromYAML(doc.Content[0])
	if err != nil {
		return nil, err
	}
	return Marshal(n), nil
}

// IsCanonical reports whether in is already in canonical form.
func IsCanonical(in []byte) bool {
	out, err := Canonicalize(in)
	return err == nil && bytes.Equal(in, out)
}

func fromYAML(n *yaml.Node) (Node, error) {
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return nil, fmt.Errorf("golden: line %d: anchors and aliases are not allowed", n.Line)
	}
	switch n.Kind {
	case yaml.MappingNode:
		m := NewMap()
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("golden: line %d: keys must be scalars", k.Line)
			}
			if seen[k.Value] {
				return nil, fmt.Errorf("golden: line %d: duplicate key %q", k.Line, k.Value)
			}
			seen[k.Value] = true
			v, err := fromYAML(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			m.Set(k.Value, v)
		}
		return m, nil
	case yaml.SequenceNode:
		l := List{}
		for _, c := range n.Content {
			v, err := fromYAML(c)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		return l, nil
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str":
			return Str(n.Value), nil
		case "!!int":
			i, err := strconv.ParseInt(n.Value, 0, 64)
			if err != nil {
				return nil, fmt.Errorf("golden: line %d: %w", n.Line, err)
			}
			return Int(i), nil
		case "!!float":
			f, err := strconv.ParseFloat(n.Value, 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, fmt.Errorf("golden: line %d: invalid number %q", n.Line, n.Value)
			}
			return Decimal3(f), nil
		case "!!bool":
			var b bool
			if err := n.Decode(&b); err != nil {
				return nil, err
			}
			return Bool(b), nil
		case "!!null":
			return Null(), nil
		default:
			return nil, fmt.Errorf("golden: line %d: tag %s is not allowed", n.Line, n.ShortTag())
		}
	default:
		return nil, fmt.Errorf("golden: line %d: unsupported YAML node", n.Line)
	}
}

// Parse reads canonical (or any plain) YAML into a Node tree.
func Parse(in []byte) (Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(in, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		return Null(), nil
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, errors.New("golden: expected one YAML document")
	}
	return fromYAML(doc.Content[0])
}

// Get returns the value of key, or nil.
func (m *Map) Get(key string) Node {
	for i, k := range m.keys {
		if k == key {
			return m.vals[i]
		}
	}
	return nil
}

// Keys returns the keys in order.
func (m *Map) Keys() []string { return append([]string(nil), m.keys...) }

// Text returns the plain text of a scalar (unquoted), "" for nil, and the
// canonical YAML of a map or list.
func Text(n Node) string {
	switch v := n.(type) {
	case nil:
		return ""
	case scalar:
		s := string(v)
		if strings.HasPrefix(s, `"`) {
			if u, err := strconv.Unquote(s); err == nil {
				return u
			}
		}
		return s
	default:
		return strings.TrimSuffix(string(Marshal(n)), "\n")
	}
}
