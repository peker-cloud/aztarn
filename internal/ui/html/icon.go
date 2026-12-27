// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package html

import (
	"embed"
	"strings"
	"sync"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

//go:embed icons/*.svg
var iconFiles embed.FS

// icon is markup of a file of this package.
type icon string

func (icon) part() {}

func (i icon) append(b []byte, _ i18n.Localizer) []byte { return append(b, i...) }

var icons = sync.OnceValue(func() map[string]icon {
	files, err := iconFiles.ReadDir("icons")
	if err != nil {
		panic(err) // embedded
	}
	all := map[string]icon{}
	for _, f := range files {
		raw, err := iconFiles.ReadFile("icons/" + f.Name())
		if err != nil {
			panic(err)
		}
		s := string(raw)
		s = strings.TrimSpace(s[strings.Index(s, "<svg"):]) // after the license
		s = strings.Replace(s, `<svg xmlns="http://www.w3.org/2000/svg"`, `<svg class="icon" aria-hidden="true"`, 1)
		all[strings.TrimSuffix(f.Name(), ".svg")] = icon(s)
	}
	return all
})

// Icon is a drawing next to a text. It says nothing by itself: what has only
// an icon needs AriaLabel.
func Icon(name string) Node {
	i, ok := icons()[name]
	if !ok {
		panic("html: no icon " + name)
	}
	return i
}
