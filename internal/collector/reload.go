// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"errors"
	"os"

	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// FlowCap bounds the media endpoints that route RTCP and fingerprints
// without a Call-ID: four per active call.
func FlowCap(cfg *config.Config) int { return 4 * cfg.Limits.ActiveCalls }

// ErrReload wraps the errors of a reload that was refused; the running
// configuration stays in effect.
var ErrReload = errors.New("configuration not reloaded")

// Reload re-reads the configuration file. Restart keys keep their
// running value (AZ-1142, one log line per key); the new configuration
// is returned when it applied.
func (rt *Runtime) Reload() (*config.Config, error) {
	next, err := config.LoadMode(rt.path, rt.Config().Standalone)
	if err == nil {
		if errs := config.Check(next, config.HostEnv(), 0); len(errs) > 0 {
			err = errs
		}
	}
	if err != nil {
		_ = rt.auditReload(errcode.CollectorConfigInvalid)
		return nil, errors.Join(ErrReload, err)
	}
	old := rt.Config()
	for _, key := range config.KeepRestartKeys(old, next) {
		rt.Log.Warn("key needs a restart; running value kept", "code", errcode.CollectorConfigRestart.ID(), "key", key)
	}
	// The record comes first: a shorter retention drops days at once, which
	// must not happen without it (003 FR-033).
	changes := config.RetentionChanges(old, next)
	if err := rt.auditReload(errcode.Code{}, changes...); err != nil && len(changes) > 0 {
		return nil, errors.Join(ErrReload, errcode.New(errcode.CollectorAuditUnwritable, err.Error()))
	}
	rt.level.Set(LogLevel(next.Log.Level))
	rt.Corrector.SetConfig(ClockConfig(next))
	rt.Hub.SetLimits(next.Live.MaxSubscribers, next.Live.Ring)
	rt.Agents.SetMaxConnections(next.Agents.MaxConnections)
	if err := rt.HEP.SetSources(next.HEP.Sources); err != nil {
		rt.Log.Error("HEP sources not reloaded", "error", err)
	}
	rt.Authority.SetValidity(next.Agents.CertValidity.D())
	for _, sh := range rt.Shards {
		sh.SetConfig(AssemblyConfig(next))
	}
	rt.Series.SetMax(int64(next.Analysis.SeriesMaxBytes))
	rt.Closer.SetDayRule(DayRule(next))
	rt.lateLimits.Set(next.Assembly.LateWindow.D(), next.Limits.LateIndex, old.Assembly.Shards)
	rt.Router.Flows().SetCap(FlowCap(next))
	rt.Queue.SetLimits(int64(next.WriteQ.MaxBytes), next.WriteQ.Batch)
	rt.Aggregates.SetKeyCap(next.Limits.AggregateKeys)
	rt.Quality.SetLimit(next.Limits.QualityKeys)
	rt.page.Calls.SetLimit(next.Observe.MaxSeries)
	if rt.Observe != nil {
		rt.setNames(next)
	}
	rt.cfg.Store(next)
	rt.correlator.set()
	rt.alerting.set()
	if rt.maintenance != nil {
		rt.maintenance.Kick()
	}
	if rt.API != nil {
		rt.API.Reload()
	}
	rt.Log.Info("configuration reloaded")
	return next, nil
}

// auditReload records a reload in the audit file; the zero code is a
// reload that applied. The signal's sender is not known: the actor is the
// collector process.
func (rt *Runtime) auditReload(code errcode.Code, changes ...string) error {
	rec := admin.Record{At: rt.Clock.Now(), Actor: processActor(), Action: admin.ActionConfigReload, Target: rt.path, Result: admin.ResultOK, Changes: changes}
	if code.Number != 0 {
		rec.Result, rec.Code = admin.ResultRefused, code.ID()
	}
	err := rt.Audit.Write(rec)
	if err != nil {
		rt.Log.Error("audit record not written", "code", errcode.CollectorAuditUnwritable.ID(), "action", admin.ActionConfigReload, "error", err)
	}
	return err
}

func processActor() state.Actor {
	a := state.Actor{Kind: state.ActorProcess, User: "collector"}
	if uid := os.Getuid(); uid >= 0 {
		a.UID = uint32(uid)
	}
	return a
}
