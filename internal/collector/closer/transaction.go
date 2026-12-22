// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"fmt"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/noninvite"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// maxMethod is data-model.md `Non-INVITE transaction.method`.
const maxMethod = 32

// Correct returns a capture time on the common clock (clockcorr).
type Correct func(node string, captureNS int64) (int64, clockcorr.Record)

// Transaction queues the record of an ended non-INVITE transaction, with
// its messages as captured, one hop each. ended is the time of the collector.
func (cl *Closer) Transaction(t *noninvite.Transaction, ended time.Time, correct Correct) {
	req := &t.Items[0]
	start, _ := correct(req.Node, req.CaptureNS)
	r := &writeq.NonInviteTx{
		UUID: writeq.UUID(assembly.NewUUID()), StartAt: nsTime(start), Node: clean(req.Node, maxNodeID), Method: clean(req.SIP.Method, maxMethod),
		Src: req.SIP.Src, Dst: req.SIP.Dst, FromURI: text(string(req.SIP.FromURI), maxURI), ToURI: text(string(req.SIP.ToURI), maxURI), Messages: t.Messages,
	}
	r.Day, _ = cl.rule.Load().DayOf(r.StartAt, ended)
	if f := t.Final; f != nil {
		end, _ := correct(f.Node, f.CaptureNS)
		at, status := nsTime(end), f.SIP.Status
		r.EndAt, r.FinalStatus = &at, &status
	}
	d := &callv1.CallDetail{Schema: callv1.Schema_SCHEMA_V1, CallUuid: r.UUID[:]}
	for i := range t.Items {
		it := &t.Items[i]
		m := it.SIP
		corrected, corr := correct(it.Node, it.CaptureNS)
		h := &callv1.Hop{
			Seq:          uint32(i + 1),
			Key:          keyPB(assembly.HopKey{CSeq: m.CSeq, CSeqMethod: m.CSeqMethod, Method: m.Method, Status: m.Status, Branch: string(m.ViaBranch), ToTag: string(m.ToTag)}),
			Observations: []*callv1.Observation{observationPB(it.Node, it.CaptureNS, corrected, corr, m.Src, m.Dst, m.Transport, m.Raw)},
		}
		d.Hops = append(d.Hops, h)
	}
	b, err := cl.enc.Detail(d)
	if err != nil { // only invalid UTF-8 in a string field; as in Record
		panic(fmt.Sprintf("closer: transaction %s: %v", r.UUID, err))
	}
	r.Detail, r.DetailDictID = b.Data, b.DictID
	cl.push(r)
}
