// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package clocksync

import agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"

// Kernel constants from adjtimex(2).
const (
	staUnsync = 0x0040
	staNano   = 0x2000
	timeError = 5
)

// Status is the host clock status read from the kernel (data-model.md,
// Clock status). Known is false when the kernel could not be read; the
// fields are then absent from the batch, never 0.
type Status struct {
	Known            bool
	Synchronized     bool
	EstimatedErrorUs int64
	MaxErrorUs       int64
	KernelOffsetUs   int64
}

// FromTimex maps the adjtimex result: the return value (clock state), the
// status bits, the estimated and maximum errors (µs) and the offset (µs,
// or ns when STA_NANO is set).
func FromTimex(ret int, status int32, esterror, maxerror, offset int64) Status {
	if status&staNano != 0 {
		offset /= 1000
	}
	return Status{
		Known:            true,
		Synchronized:     ret != timeError && status&staUnsync == 0,
		EstimatedErrorUs: esterror,
		MaxErrorUs:       maxerror,
		KernelOffsetUs:   offset,
	}
}

// Proto builds the batch's clock status from the kernel status, the
// latest offset estimate and the steps since the last batch. Unknown
// values are left absent.
func Proto(s Status, o Offset, steps []Step) *agentv1.ClockStatus {
	out := &agentv1.ClockStatus{}
	if s.Known {
		sync, est, mx, off := s.Synchronized, s.EstimatedErrorUs, s.MaxErrorUs, s.KernelOffsetUs
		out.Synchronized, out.EstimatedErrorUs, out.MaxErrorUs, out.KernelOffsetUs = &sync, &est, &mx, &off
	}
	if o.Samples > 0 {
		off, rtt, at := o.OffsetNs, o.RoundTripNs, o.At
		out.CollectorOffsetNs, out.RoundTripNs, out.ProbeAtNs = &off, &rtt, &at
	}
	for _, st := range steps {
		out.Steps = append(out.Steps, &agentv1.ClockStep{AtNs: st.At, SizeNs: st.Size})
	}
	return out
}
