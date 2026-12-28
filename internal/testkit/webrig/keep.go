// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webrig

import (
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Keep analyzes a call with the definitions in use, stores it and returns
// its UUID. Messages of late arrive after the analysis. Of an expired one
// the detail cannot be read.
func (r *Rig) Keep(rec *writeq.CallRecord, d *callv1.CallDetail, expired bool, late ...*callv1.Hop) string {
	r.t.Helper()
	enc, err := calldetail.NewEncoder()
	if err != nil {
		r.t.Fatal(err)
	}
	id := sha256.Sum256([]byte(rec.CallID))
	rec.UUID = writeq.UUID(id[:16])
	d.CallUuid = rec.UUID[:]
	rec.Day, rec.CloseReason, rec.Hops = storage.DateOf(rec.FirstAt), "bye", len(d.Hops)
	for i, h := range d.Hops {
		h.Seq = uint32(i + 1)
	}
	set := r.Definitions.Current()
	analysis.Analyze(rec, d, set, analysis.Options{Rules: rules.All}).Fill(rec, d, set.Ref())
	b, err := enc.Detail(d)
	if err != nil {
		r.t.Fatal(err)
	}
	if rec.Detail, rec.DetailDictID = b.Data, b.DictID; expired {
		rec.Detail = b.Data[:10]
	}
	r.Quality.Call(rec)
	r.Queue.Push(rec)
	if len(late) > 0 {
		id := writeq.UUID(id[16:])
		b, err := enc.Late(&callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Uuid: id[:], CallUuid: rec.UUID[:], Hops: late})
		if err != nil {
			r.t.Fatal(err)
		}
		r.Queue.Push(&writeq.LateAddition{UUID: id, CallUUID: rec.UUID, Day: rec.Day, Detail: b.Data, DetailDictID: b.DictID})
	}
	r.Until("the call to be stored", func() bool { return r.Queue.Len() == 0 })
	r.Clock.Forward(time.Second)
	return rec.UUID.String()
}

// Count stores calls without a detail, and counts them in the statistics.
func (r *Rig) Count(calls ...*writeq.CallRecord) {
	r.t.Helper()
	for i, c := range calls {
		id := sha256.Sum256(fmt.Appendf(nil, "%s %s %d", c.CallID, c.FirstAt, i))
		c.UUID, c.Day = writeq.UUID(id[:16]), storage.DateOf(c.FirstAt)
		if c.CloseReason == "" {
			c.CloseReason = "bye"
		}
		if c.LastAt.IsZero() {
			c.LastAt = c.FirstAt
		}
		r.Quality.Call(c)
		r.Queue.Push(c)
	}
	r.Until("the calls to be stored", func() bool { return r.Queue.Len() == 0 })
}
