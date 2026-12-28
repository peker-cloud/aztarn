// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
)

// Difference is a value that two documents do not have in common. Before or
// After is empty where there is none.
type Difference struct {
	Path          string
	Before, After string // as JSON
}

// Differences lists them by path. What tells one document from the next
// (version, date, who) is not one.
func Differences(a, b *Document) (out []Difference) {
	x, y := flat(a), flat(b)
	paths := slices.Collect(maps.Keys(x))
	for p := range y {
		if _, ok := x[p]; !ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	for _, p := range paths {
		if x[p] != y[p] {
			out = append(out, Difference{p, x[p], y[p]})
		}
	}
	return out
}

func flat(d *Document) map[string]string {
	d = d.Clone()
	d.Format, d.Version, d.ChangedAt, d.ChangedBy = 0, 0, nil, ""
	b, err := json.Marshal(d)
	var v map[string]any
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		err = dec.Decode(&v)
	}
	if err != nil {
		panic(err) // as in Clone
	}
	delete(v, "format")
	delete(v, "version")
	out := map[string]string{}
	flatten(out, "", v)
	return out
}

// flatten writes each value with its path. An element of a list that has a
// name is known by it: its position changes with those before it.
func flatten(out map[string]string, path string, v any) {
	switch v := v.(type) {
	case map[string]any:
		if path != "" {
			path += "."
		}
		for k, x := range v {
			flatten(out, path+k, x)
		}
	case []any:
		for i, x := range v {
			at := strconv.Itoa(i)
			if m, ok := x.(map[string]any); ok {
				if name, ok := m["name"].(string); ok {
					at = name
				}
			}
			flatten(out, path+"["+at+"]", x)
		}
	default:
		b, _ := json.Marshal(v)
		out[path] = string(b)
	}
}
