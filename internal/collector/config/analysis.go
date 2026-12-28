// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import "time"

// Analysis is the analysis section (spec 006 contracts/configuration.md).
// Rules, thresholds, trunks and numbers are not configuration: they are
// definitions (decision D20).
type Analysis struct {
	SeriesStep     Duration `yaml:"series_step" default:"5s" reload:"sighup" doc:"cfg.collector.analysis.series_step"`
	SeriesMaxBytes Bytes    `yaml:"series_max_bytes" default:"96MiB" reload:"sighup" doc:"cfg.collector.analysis.series_max_bytes"`
}

func validateAnalysis(c *Config, rng func(string, bool, string, ...any), between func(string, Duration, time.Duration, time.Duration, string)) {
	a := &c.Analysis
	between("analysis.series_step", a.SeriesStep, time.Second, time.Minute, "1s–60s")
	rng("analysis.series_max_bytes", a.SeriesMaxBytes == 0 || a.SeriesMaxBytes >= 1<<20 && a.SeriesMaxBytes <= 64<<30, "must be 0 or 1MiB–64GiB")
}
