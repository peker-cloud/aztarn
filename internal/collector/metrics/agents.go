// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metrics

import (
	"bufio"
	"fmt"
	"slices"
	"strings"
)

// Agent has the last values that an agent reported. Their keys are
// `name{label="value"}`, with the values escaped.
type Agent struct {
	Node             string
	Counters, Gauges map[string]float64
}

// AgentFamily is a metric that agents report. Accounts count in this package,
// and they do not reach the agent: whoever collects gives the families.
type AgentFamily struct {
	Name    string // as an agent reports it
	Exposed string
	Counter bool
}

// writeAgents writes them with the node as a label. What this version does
// not know is left out.
func writeAgents(w *bufio.Writer, families []AgentFamily, list []Agent) {
	list = slices.Clone(list)
	slices.SortFunc(list, func(a, b Agent) int { return strings.Compare(a.Node, b.Node) })
	type value struct {
		key string
		v   float64
	}
	found := map[string][]value{}
	for _, a := range list {
		node := `node="` + escape(a.Node) + `"`
		for counter, values := range map[bool]map[string]float64{true: a.Counters, false: a.Gauges} {
			for key, v := range values {
				name, labels, has := strings.Cut(key, "{")
				if !slices.ContainsFunc(families, func(f AgentFamily) bool { return f.Name == name && f.Counter == counter }) {
					continue
				}
				if key = "{" + node + "}"; has {
					key = "{" + node + "," + labels
				}
				found[name] = append(found[name], value{key, v})
			}
		}
	}
	for _, f := range families {
		l := found[f.Name]
		if len(l) == 0 {
			continue
		}
		slices.SortFunc(l, func(a, b value) int { return strings.Compare(a.key, b.key) })
		kind := KindGauge
		if f.Counter {
			kind = KindCounter
		}
		fmt.Fprintf(w, "# TYPE %s %s\n", f.Exposed, kind)
		for _, x := range l {
			fmt.Fprintf(w, "%s%s %s\n", f.Exposed, x.key, num(x.v))
		}
	}
}
