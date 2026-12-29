// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"encoding/json"
	"net/netip"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// values are the rows of the day files. They have every column of the
// shared lists except the day, which is the file. Each value is nil, an
// int64, a string or bytes: the journal keeps them as they are.
var values = rows.Values{Call: callValues, Detail: detailValues, Addition: additionValues, Aggregate: aggregateValues, Quality: qualityValues, Tx: txValues, Link: linkValues, PerDay: true}

// Times are stored in microseconds.
func micros(t time.Time) int64 { return t.UnixMicro() }

func optMicros(t *time.Time) any {
	if t == nil {
		return nil
	}
	return micros(*t)
}

func fromMicros(us int64) time.Time { return time.UnixMicro(us).UTC() }

func optTime(us *int64) *time.Time {
	if us == nil {
		return nil
	}
	return new(fromMicros(*us))
}

func optText(s *string) any {
	if s == nil {
		return nil
	}
	return rows.Text(*s)
}

func number[T int32 | int64](n *T) any {
	if n == nil {
		return nil
	}
	return int64(*n)
}

func flag(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func optFlag(b *bool) any {
	if b == nil {
		return nil
	}
	return flag(*b)
}

func blob(b []byte) any {
	if b = rows.Block(b); b == nil {
		return nil
	}
	return b
}

func jsonText(v any, absent bool) any {
	b := rows.JSON(v, absent)
	if b == nil {
		return nil
	}
	return string(b)
}

func list(l []string) any { return jsonText(rows.Texts(l), l == nil) }

func address(a *netip.AddrPort) (ip, port any) {
	if a == nil || !a.IsValid() {
		return nil, nil
	}
	return a.Addr().WithZone("").String(), int64(a.Port())
}

func rtpValues(t *writeq.RTPTotals) [4]any {
	if t == nil {
		return [4]any{}
	}
	return [4]any{rows.Count(t.Packets), rows.Count(t.Bytes), rows.Count(t.Lost), number(t.JitterUS)}
}

func callValues(r *writeq.CallRecord, _ storage.Date) []any {
	srcIP, srcPort := address(r.Src)
	dstIP, dstPort := address(r.Dst)
	fwd, rev := rtpValues(r.RTPFwd), rtpValues(r.RTPRev)
	nodes := list(r.Nodes)
	if nodes == nil {
		nodes = "[]"
	}
	return []any{
		r.UUID[:], rows.Text(r.CallID), micros(r.FirstAt), micros(r.LastAt), optMicros(r.AnswerAt), number(rows.Positive(r.SetupMS)), number(rows.Positive(r.DurationMS)),
		flag(r.Partial), rows.Text(r.CloseReason), optText(r.Outcome), number(rows.Status(r.FinalStatus)), optText(r.ReleasedBy), number(rows.OptInteger(r.ReleaseStatus)), number(rows.OptInteger(r.Q850Cause)), optText(r.ReleaseReason),
		optText(r.Caller), optText(r.Callee), optText(r.CallerDigits), optText(r.CalleeDigits), optText(r.CallerRev), optText(r.CalleeRev), optText(r.FromURI), optText(r.ToURI),
		srcIP, srcPort, dstIP, dstPort, nodes, list(r.UserAgents), list(r.Codecs),
		fwd[0], fwd[1], fwd[2], fwd[3], rev[0], rev[1], rev[2], rev[3],
		int64(rows.Integer(r.Hops)), int64(rows.Integer(r.Retransmissions)), int64(rows.Integer(r.Flows)),
		jsonText(r.Corrections, r.Corrections == nil), jsonText(r.Overflow, r.Overflow == nil), optText(r.AnalysisRef),
		optText(r.Trunk), optText(r.TrunkOut), number(rows.OptInteger(r.MOSx100)), optFlag(r.MOSEstimated), optText(r.MediaClass), optText(r.CountNode), optText(r.Destination),
		list(r.FindingRules), number(rows.OptInteger((*int)(r.FindingSeverity))), jsonText(r.Findings, r.Findings == nil), optText(r.Tenant), optText(r.TenantOut),
	}
}

func detailValues(r *writeq.CallRecord, _ storage.Date) []any {
	return []any{r.UUID[:], int64(calldetail.Schema), int64(r.DetailDictID), blob(r.Detail)}
}

func additionValues(r *writeq.LateAddition, _ storage.Date) []any {
	return []any{r.UUID[:], r.CallUUID[:], int64(calldetail.Schema), int64(r.DetailDictID), blob(r.Detail)}
}

func aggregateValues(r *writeq.AggregateRow, _ storage.Date) []any {
	id := rows.ID(r.RowID)
	out := []any{id[:], micros(r.Minute), rows.Text(r.Node), rows.Text(r.SourceAddr), rows.Text(r.Name), rows.Count(r.Count), flag(r.Correction)}
	if r.Kind != writeq.KindMethod {
		out = append(out, list(r.Tenants), list(r.Trunks))
	}
	return out
}

func qualityValues(r *writeq.QualityRow, _ storage.Date) []any {
	return []any{r.ID[:], micros(r.At), r.Scope, rows.Text(r.Node), rows.Text(r.Trunk), rows.Text(r.Destination), flag(r.Correction), blob(r.Values), rows.Text(r.Tenant)}
}

func txValues(r *writeq.NonInviteTx, _ storage.Date) []any {
	src, srcPort := address(&r.Src)
	dst, dstPort := address(&r.Dst)
	return []any{
		r.UUID[:], micros(r.StartAt), optMicros(r.EndAt), rows.Text(r.Node), rows.Text(r.Method), number(rows.Status(r.FinalStatus)),
		src, srcPort, dst, dstPort, optText(r.FromURI), optText(r.ToURI), int64(rows.Integer(r.Messages)), int64(r.DetailDictID), blob(r.Detail),
	}
}

// scanner is a row of a query.
type scanner interface{ Scan(dest ...any) error }

// scanCall reads the call columns of a row that is stored in day.
func scanCall(row scanner, day storage.Date) (*storage.CallRow, error) {
	r := &storage.CallRow{Day: day}
	var (
		id                       []byte
		start, end               int64
		answer                   *int64
		srcIP, dstIP             *string
		srcPort, dstPort         *uint16
		nodes                    string
		agents, codecs           *string
		fwdP, fwdB, fwdL, fwdJ   *int64
		revP, revB, revL, revJ   *int64
		corrections, overflowing *string
		rules, findings          *string
		severity                 *int
	)
	err := row.Scan(
		&id, &r.CallID, &start, &end, &answer, &r.SetupMS, &r.DurationMS,
		&r.Partial, &r.CloseReason, &r.Outcome, &r.FinalStatus, &r.ReleasedBy, &r.ReleaseStatus, &r.Q850Cause, &r.ReleaseReason,
		&r.Caller, &r.Callee, &r.CallerDigits, &r.CalleeDigits, &r.CallerRev, &r.CalleeRev, &r.FromURI, &r.ToURI,
		&srcIP, &srcPort, &dstIP, &dstPort, &nodes, &agents, &codecs,
		&fwdP, &fwdB, &fwdL, &fwdJ, &revP, &revB, &revL, &revJ,
		&r.Hops, &r.Retransmissions, &r.Flows, &corrections, &overflowing, &r.AnalysisRef,
		&r.Trunk, &r.TrunkOut, &r.MOSx100, &r.MOSEstimated, &r.MediaClass, &r.CountNode, &r.Destination,
		&rules, &severity, &findings, &r.Tenant, &r.TenantOut,
	)
	if err != nil {
		return nil, err
	}
	copy(r.UUID[:], id)
	r.FindingSeverity = (*writeq.Severity)(severity)
	r.FirstAt, r.LastAt, r.AnswerAt = fromMicros(start), fromMicros(end), optTime(answer)
	if r.Src, err = addrPort(srcIP, srcPort); err != nil {
		return nil, err
	}
	if r.Dst, err = addrPort(dstIP, dstPort); err != nil {
		return nil, err
	}
	r.RTPFwd, r.RTPRev = rows.RTPTotals(fwdP, fwdB, fwdL, fwdJ), rows.RTPTotals(revP, revB, revL, revJ)
	for _, j := range []struct {
		text *string
		into any
	}{{&nodes, &r.Nodes}, {agents, &r.UserAgents}, {codecs, &r.Codecs}, {corrections, &r.Corrections}, {overflowing, &r.Overflow}, {rules, &r.FindingRules}, {findings, &r.Findings}} {
		if j.text == nil {
			continue
		}
		if err := json.Unmarshal([]byte(*j.text), j.into); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func addrPort(ip *string, port *uint16) (*netip.AddrPort, error) {
	if ip == nil || port == nil {
		return nil, nil
	}
	a, err := netip.ParseAddr(*ip)
	if err != nil {
		return nil, err
	}
	return new(netip.AddrPortFrom(a, *port)), nil
}
