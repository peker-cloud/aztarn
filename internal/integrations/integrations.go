// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package integrations

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// File is one of those that somebody imports into another tool.
type File struct {
	Name string
	Text string // key of what it is for
	Type string // of its content
	make func(l i18n.Localizer, public string) ([]byte, error)
}

// Files are all of them, in the order in which they are listed
// (contracts/metrics.md of 009, Dashboards).
func Files() []File {
	var out []File
	for _, d := range dashboards {
		out = append(out, File{Name: "grafana-" + d.name + ".json", Text: d.text, Type: "application/json", make: d.render})
	}
	return append(out, File{Name: "zabbix-template.yaml", Text: i18n.Key("integration.zabbix.text"), Type: "application/yaml", make: template})
}

// Find returns the one with a name.
func Find(name string) (File, bool) {
	list := Files()
	i := slices.IndexFunc(list, func(f File) bool { return f.Name == name })
	if i < 0 {
		return File{}, false
	}
	return list[i], true
}

// Render writes a file in a language. public is the address of Aztarn for the
// links; when it is empty, the person who imports the file writes it.
func (f File) Render(l i18n.Localizer, public string) ([]byte, error) { return f.make(l, public) }
