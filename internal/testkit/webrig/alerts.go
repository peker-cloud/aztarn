// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webrig

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// AlertRules saves alert rules besides those that there are, and returns
// their IDs.
func (r *Rig) AlertRules(list ...definitions.AlertRule) (ids []string) {
	r.t.Helper()
	d := r.Definitions.Current().Document().Clone()
	n := len(d.Alerts.Rules)
	d.Alerts.Rules = append(d.Alerts.Rules, list...)
	set, err := r.Definitions.Change(d.Version, "root", d, func(_, _ *definitions.Document) error { return nil })
	if err != nil {
		r.t.Fatal(err)
	}
	for _, x := range set.Document().Alerts.Rules[n:] {
		ids = append(ids, x.ID)
	}
	return ids
}

// Offset is an agent whose clock is ahead.
func (r *Rig) Offset(node string, ahead time.Duration) {
	r.Runtime.Nodes.Update(node, nodes.KindAgent, nodes.AuthCertificate, func(s *nodes.Status) {
		s.Clock = &nodes.Clock{OffsetNS: int64(ahead), Confidence: 1}
	})
}

// Evaluate lets time pass, and evaluates the alert rules as often as a
// collector does.
func (r *Rig) Evaluate(d time.Duration) {
	const every = 15 * time.Second
	for range d / every {
		r.Clock.Forward(every)
		r.Alerts.Evaluate()
	}
}
