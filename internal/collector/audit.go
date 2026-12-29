// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"io"
	"time"

	"github.com/peker-cloud/aztarn/internal/audit"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// watchAudit sets how long the administrative record is kept, and who else
// gets it.
func (rt *Runtime) watchAudit() {
	rt.Forwarder = &audit.Forwarder{
		Server: func() audit.Server {
			c := &rt.Config().Audit
			network, address, host := c.SyslogHost()
			return audit.Server{Network: network, Address: address, Host: host, CAFile: c.Syslog.CAFile}
		},
		Clock: rt.Clock, Metrics: rt.Metrics, Event: rt.Events.Add,
	}
	rt.Verifier = &audit.Verifier{StateDir: rt.Config().State.Dir, Administrative: rt.Audit, Clock: rt.Clock, Event: rt.Events.Add}
	rt.Audit.Limits = func() (int64, time.Duration) {
		c := rt.Config()
		return int64(c.Audit.MaxBytes), c.Storage.Retention.Audit.D()
	}
	rt.Audit.Written = rt.Forwarder.Administrative
	rt.Audit.Deleted = func(e admin.Expired) {
		const day = "2006-01-02"
		rt.Events.Add(observe.Event{
			Type: observe.EventRecordsExpired, Subject: e.From.Format(day) + "/" + e.To.Format(day), Value: float64(e.Records), Unit: "items", Reason: e.Reason,
		})
	}
}

func (rt *Runtime) auditSizes() {
	for record, n := range audit.Sizes(rt.Config().State.Dir) {
		rt.Metrics.Gauge("collector_audit_bytes", record).Set(float64(n))
	}
}

// records reads both records for the API.
type records struct {
	*audit.Verifier
	reader *audit.Reader
}

func (r records) Read(ctx context.Context, who string, f *audit.Filter, cursor string, limit int) (*audit.Page, error) {
	return r.reader.Read(ctx, who, f, cursor, limit)
}

func (r records) Export(ctx context.Context, who string, f *audit.Filter, format string, out io.Writer, started func() error) error {
	return r.reader.Export(ctx, who, f, format, out, started)
}
