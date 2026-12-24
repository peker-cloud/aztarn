// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import "time"

// UI is the ui section (spec 005 contracts/configuration.md).
type UI struct {
	Enabled     bool     `yaml:"enabled" default:"true" reload:"restart" doc:"cfg.collector.ui.enabled"`
	SessionIdle Duration `yaml:"session_idle" default:"12h" reload:"sighup" doc:"cfg.collector.ui.session_idle"`
	SessionMax  Duration `yaml:"session_max" default:"7d" reload:"sighup" doc:"cfg.collector.ui.session_max"`
}

// ServesUI tells whether there is a web interface: it is part of the
// listener of the API.
func (c *Config) ServesUI() bool { return c.API.Enabled && c.UI.Enabled }

func validateUI(c *Config, rng func(string, bool, string, ...any), between func(string, Duration, time.Duration, time.Duration, string)) {
	u := &c.UI
	between("ui.session_max", u.SessionMax, time.Hour, 365*day, "1h–365d")
	rng("ui.session_idle", u.SessionIdle.D() >= 5*time.Minute && u.SessionIdle.D() <= 30*day && u.SessionIdle <= u.SessionMax, "must be 5m–30d and not above ui.session_max")
}
