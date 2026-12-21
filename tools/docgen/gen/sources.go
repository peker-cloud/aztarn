// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package gen

import (
	"reflect"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	agentmetrics "github.com/peker-cloud/aztarn/internal/agent/metrics"
)

// The configuration roots of the product. Each feature adds its own here.
func init() {
	RegisterConfig(ConfigRoot{Name: "agent", Type: reflect.TypeFor[config.Config](), EnvPrefix: config.EnvPrefix})
	for _, f := range agentmetrics.Families {
		RegisterMetrics(Metric{Name: agentmetrics.Prefix + f.Name, Type: string(f.Kind), Labels: f.Labels, HelpKey: f.HelpKey()})
	}
}
