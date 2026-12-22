// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package gen

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/tools/docslib"
)

type configKey struct {
	key, env, typ, def, reload, docKey string
}

func configKeys(prefix, envPrefix string, t reflect.Type) ([]configKey, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var out []configKey
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "-" || !f.IsExported() {
			continue
		}
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		key := name
		if prefix != "" {
			key = prefix + "." + name
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct && ft != reflect.TypeFor[time.Time]() {
			sub, err := configKeys(key, envPrefix, ft)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
			continue
		}
		doc := f.Tag.Get("doc")
		if doc == "" {
			return nil, fmt.Errorf("docgen: configuration key %s has no doc tag", key)
		}
		reload := f.Tag.Get("reload")
		switch reload {
		case "sighup":
			reload = "`SIGHUP`"
		case "restart", "":
			reload = "restart"
		default:
			return nil, fmt.Errorf("docgen: configuration key %s: reload %q is not sighup or restart", key, reload)
		}
		out = append(out, configKey{
			key: key, env: envPrefix + strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(key)),
			typ: typeName(ft), def: f.Tag.Get("default"), reload: reload, docKey: doc,
		})
	}
	return out, nil
}

func typeName(t reflect.Type) string {
	switch {
	case t == reflect.TypeFor[time.Duration]() || (t.Kind() == reflect.Int64 && t.Name() == "Duration"):
		return "duration"
	case t.Kind() == reflect.Int64 && t.Name() == "Bytes":
		return "size"
	case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Struct:
		return "list of objects"
	case t.Kind() == reflect.Slice:
		return "list of " + typeName(t.Elem())
	case t.Kind() == reflect.Map:
		return "map"
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Uint64:
		return "integer"
	case t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64:
		return "number"
	}
	return t.Kind().String()
}

func configPage(src Sources) (Page, error) {
	p := Page{Path: "reference/configuration.md", Generator: "docgen:config", Section: 5, Title: map[string]string{}, Body: map[string]string{}}
	roots := append([]ConfigRoot(nil), src.Config...)
	sort.Slice(roots, func(i, j int) bool { return roots[i].Name < roots[j].Name })
	p.Stub = len(roots) == 0
	for _, lang := range docslib.Languages {
		t := text[lang]
		p.Title[lang] = t["config.title"]
		var b strings.Builder
		fmt.Fprintf(&b, "\n# %s\n\n%s\n", t["config.title"], t["config.intro"])
		if len(roots) == 0 {
			fmt.Fprintf(&b, "\n%s\n", t["config.empty"])
		}
		for _, r := range roots {
			envPrefix := r.EnvPrefix
			if envPrefix == "" {
				envPrefix = "AZTARN_"
			}
			keys, err := configKeys("", envPrefix, r.Type)
			if err != nil {
				return p, err
			}
			fmt.Fprintf(&b, "\n## %s: %s\n\n%s\n%s\n", t["mode"], r.Name, t["config.header"], separator(t["config.header"]))
			for _, k := range keys {
				desc, err := lookup(src, lang, k.docKey)
				if err != nil {
					return p, err
				}
				def := "-"
				if k.def != "" {
					def = "`" + k.def + "`"
				}
				fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s | %s | %s |\n", k.key, k.env, k.typ, def, k.reload, cell(desc))
			}
		}
		p.Body[lang] = b.String()
	}
	return p, nil
}
