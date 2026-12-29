// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"encoding/json"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// values are the rows of COPY.
var values = rows.Values{Call: callValues, Detail: detailValues, Addition: additionValues, Aggregate: aggregateValues, Quality: qualityValues, Tx: txValues, Link: linkValues}

func pgUUID(u writeq.UUID) pgtype.UUID { return pgtype.UUID{Bytes: u, Valid: true} }

func address(a *netip.AddrPort) (ip *netip.Prefix, port *int32) {
	if a == nil || !a.IsValid() {
		return nil, nil
	}
	addr := a.Addr().WithZone("")
	pre, p := netip.PrefixFrom(addr, addr.BitLen()), int32(a.Port())
	return &pre, &p
}

func addrPort(ip *netip.Prefix, port *int32) *netip.AddrPort {
	if ip == nil || port == nil {
		return nil
	}
	a := netip.AddrPortFrom(ip.Addr(), uint16(*port))
	return &a
}

func rtpValues(t *writeq.RTPTotals) [4]any {
	if t == nil {
		return [4]any{}
	}
	return [4]any{rows.Count(t.Packets), rows.Count(t.Bytes), rows.Count(t.Lost), t.JitterUS}
}

func callValues(r *writeq.CallRecord, day storage.Date) []any {
	srcIP, srcPort := address(r.Src)
	dstIP, dstPort := address(r.Dst)
	fwd, rev := rtpValues(r.RTPFwd), rtpValues(r.RTPRev)
	nodes := rows.Texts(r.Nodes)
	if nodes == nil {
		nodes = []string{}
	}
	return []any{
		pgDate(day), pgUUID(r.UUID), rows.Text(r.CallID), r.FirstAt, r.LastAt, r.AnswerAt, rows.Positive(r.SetupMS), rows.Positive(r.DurationMS),
		r.Partial, rows.Text(r.CloseReason), rows.OptText(r.Outcome), rows.Status(r.FinalStatus), r.ReleasedBy, rows.OptInteger(r.ReleaseStatus), rows.OptInteger(r.Q850Cause), rows.OptText(r.ReleaseReason),
		rows.OptText(r.Caller), rows.OptText(r.Callee), rows.OptText(r.CallerDigits), rows.OptText(r.CalleeDigits), rows.OptText(r.CallerRev), rows.OptText(r.CalleeRev), rows.OptText(r.FromURI), rows.OptText(r.ToURI),
		srcIP, srcPort, dstIP, dstPort, nodes, rows.Texts(r.UserAgents), rows.Texts(r.Codecs),
		fwd[0], fwd[1], fwd[2], fwd[3], rev[0], rev[1], rev[2], rev[3],
		rows.Integer(r.Hops), rows.Integer(r.Retransmissions), rows.Integer(r.Flows),
		rows.JSON(r.Corrections, r.Corrections == nil), rows.JSON(r.Overflow, r.Overflow == nil), rows.OptText(r.AnalysisRef),
		rows.OptText(r.Trunk), rows.OptText(r.TrunkOut), rows.OptInteger(r.MOSx100), r.MOSEstimated, rows.OptText(r.MediaClass), rows.OptText(r.CountNode), rows.OptText(r.Destination),
		rows.Texts(r.FindingRules), rows.OptInteger((*int)(r.FindingSeverity)), rows.JSON(r.Findings, r.Findings == nil), rows.OptText(r.Tenant), rows.OptText(r.TenantOut),
	}
}

// scanCall reads rows.CallColumns and then the values of more.
func scanCall(row pgx.CollectableRow, more ...any) (*storage.CallRow, error) {
	r := &storage.CallRow{}
	var (
		day                   time.Time
		id                    pgtype.UUID
		srcIP, dstIP          *netip.Prefix
		srcPort, dstPort      *int32
		fwdP, fwdB, fwdL      *int64
		revP, revB, revL      *int64
		fwdJ, revJ            *int64
		corrections, overflow []byte
		findings              []byte
		severity              *int
	)
	err := row.Scan(append([]any{
		&day, &id, &r.CallID, &r.FirstAt, &r.LastAt, &r.AnswerAt, &r.SetupMS, &r.DurationMS,
		&r.Partial, &r.CloseReason, &r.Outcome, &r.FinalStatus, &r.ReleasedBy, &r.ReleaseStatus, &r.Q850Cause, &r.ReleaseReason,
		&r.Caller, &r.Callee, &r.CallerDigits, &r.CalleeDigits, &r.CallerRev, &r.CalleeRev, &r.FromURI, &r.ToURI,
		&srcIP, &srcPort, &dstIP, &dstPort, &r.Nodes, &r.UserAgents, &r.Codecs,
		&fwdP, &fwdB, &fwdL, &fwdJ, &revP, &revB, &revL, &revJ,
		&r.Hops, &r.Retransmissions, &r.Flows, &corrections, &overflow, &r.AnalysisRef,
		&r.Trunk, &r.TrunkOut, &r.MOSx100, &r.MOSEstimated, &r.MediaClass, &r.CountNode, &r.Destination,
		&r.FindingRules, &severity, &findings, &r.Tenant, &r.TenantOut,
	}, more...)...)
	if err != nil {
		return nil, err
	}
	r.Day, r.UUID = storage.DateOf(day), id.Bytes
	r.FindingSeverity = (*writeq.Severity)(severity)
	r.Src, r.Dst = addrPort(srcIP, srcPort), addrPort(dstIP, dstPort)
	r.RTPFwd, r.RTPRev = rows.RTPTotals(fwdP, fwdB, fwdL, fwdJ), rows.RTPTotals(revP, revB, revL, revJ)
	if corrections != nil {
		if err := json.Unmarshal(corrections, &r.Corrections); err != nil {
			return nil, err
		}
	}
	if overflow != nil {
		if err := json.Unmarshal(overflow, &r.Overflow); err != nil {
			return nil, err
		}
	}
	if findings != nil {
		if err := json.Unmarshal(findings, &r.Findings); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func detailValues(r *writeq.CallRecord, day storage.Date) []any {
	return []any{pgDate(day), pgUUID(r.UUID), calldetail.Schema, int32(r.DetailDictID), rows.Block(r.Detail)}
}

func additionValues(r *writeq.LateAddition, day storage.Date) []any {
	return []any{pgDate(day), pgUUID(r.UUID), pgUUID(r.CallUUID), calldetail.Schema, int32(r.DetailDictID), rows.Block(r.Detail)}
}

func aggregateValues(r *writeq.AggregateRow, day storage.Date) []any {
	out := []any{pgDate(day), pgUUID(rows.ID(r.RowID)), r.Minute, rows.Text(r.Node), rows.Text(r.SourceAddr), rows.Text(r.Name), rows.Count(r.Count), r.Correction}
	if r.Kind != writeq.KindMethod {
		out = append(out, rows.Texts(r.Tenants), rows.Texts(r.Trunks))
	}
	return out
}

func qualityValues(r *writeq.QualityRow, day storage.Date) []any {
	return []any{pgDate(day), pgUUID(r.ID), r.At, r.Scope, rows.Text(r.Node), rows.Text(r.Trunk), rows.Text(r.Destination), r.Correction, r.Values, rows.Text(r.Tenant)}
}

func txValues(r *writeq.NonInviteTx, day storage.Date) []any {
	src, srcPort := address(&r.Src)
	dst, dstPort := address(&r.Dst)
	return []any{
		pgDate(day), pgUUID(r.UUID), r.StartAt, r.EndAt, rows.Text(r.Node), rows.Text(r.Method), rows.Status(r.FinalStatus),
		src, srcPort, dst, dstPort, rows.OptText(r.FromURI), rows.OptText(r.ToURI), rows.Integer(r.Messages), int32(r.DetailDictID), rows.Block(r.Detail),
	}
}
