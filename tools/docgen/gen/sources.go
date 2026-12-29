// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package gen

import (
	"reflect"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	agentmetrics "github.com/peker-cloud/aztarn/internal/agent/metrics"
	collectorconfig "github.com/peker-cloud/aztarn/internal/collector/config"
	collectormetrics "github.com/peker-cloud/aztarn/internal/collector/metrics"
)

// The configuration roots of the product. Each feature adds its own here.
func init() {
	RegisterConfig(ConfigRoot{Name: "agent", Type: reflect.TypeFor[config.Config](), EnvPrefix: config.EnvPrefix})
	RegisterConfig(ConfigRoot{Name: "collector", Type: reflect.TypeFor[collectorconfig.Config](), EnvPrefix: collectorconfig.EnvPrefix})
	for _, f := range agentmetrics.Families {
		RegisterMetrics(Metric{Name: agentmetrics.Prefix + f.Name, Type: string(f.Kind), Labels: f.Labels, HelpKey: f.HelpKey()})
	}
	for _, f := range collectormetrics.CallFamilies() {
		RegisterMetrics(Metric{Name: f.Name, Type: string(f.Kind), Labels: f.Labels, HelpKey: f.Help})
	}
	for _, f := range collectormetrics.Families {
		RegisterMetrics(Metric{Name: f.Name, Type: string(f.Kind), Labels: f.Labels, HelpKey: f.HelpKey()})
	}
}
