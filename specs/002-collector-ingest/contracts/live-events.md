# Contract: Live Events and Live Index

The internal interface between the collector and the web layer (005). 005 serves the events to browsers over Server-Sent Events; this contract is in-process Go.

## Subscription

> **Changed by 004** ([R-15](../../004-search-api/research.md#r-15-live-calls-fr-015-sc-009)): `Filter` becomes a compiled query of the search language, `Scope` comes from the access decision of 004 (extended by 008), and an event carries the row before the change, so that a call that stops matching can be reported.
>
> New messages and counters of the same second are one event, `hop_added`, with both. When only the row changed, for example because another node saw the call, it is a `hop_added` without hops.

```go
// Package live
type Hub interface {
	// A nil query matches every call; the zero scope allows none.
	Subscribe(q *query.Query, s access.Scope) (*Subscription, error) // AZ-1163 beyond live.max_subscribers
	Query(q *query.Query, s access.Scope, limit int) (rows []*IndexRow, more bool) // limit ≤ 1,000
	Current(q *query.Query, s access.Scope) []*IndexRow // all of them
	Seq() uint64 // number of the latest event
}

type Delivery struct {
	*Event    // shared by every subscriber
	Left bool // the call goes on, but its new row no longer matches
}

type Subscription struct{ C <-chan Delivery; /* Lost(), Close() */ }
```

## Events

| Type | Sent | Payload |
|---|---|---|
| `call_started` | At once | Index row |
| `hop_added` | Coalesced, ≤ 1 per call per second | New hops (seq, node, corrected time, summary line, method or status), and the counters when they changed |
| `counters_updated` | Coalesced, ≤ 1 per call per second | Flow counters changed since the last event |
| `call_closed` | At once | Close reason, final index row |
| `call_linked` | When 007 links legs, or withdraws a link | Both call UUIDs, method, kind (`deterministic`, `probable`), confidence of a probable one, state |
| `gap` | When the subscriber's ring overflowed, once there is room for it; `Lost()` tells it before | Number of events lost; the client should re-query |

Every event carries `call_uuid`, `node_ids`, `trunk` (the incoming one; empty until 006 is built and a trunk matches) and the collector time it was emitted. Out-of-scope events are never delivered (008 scope evaluated in the hub).

## Index row

`call_uuid`, `call_id`, `state`, `partial`, `caller`, `callee`, `from_uri`, `to_uri`, `node_ids`, `src`, `dst` (as in a stored call: the first sender and the last receiver), `first_at` (corrected), `hops`, `flows`. The same field names as the 004 search API, so one filter expression serves both.

> **Added by 006** ([R-07](../../006-quality-analytics/research.md#r-07-findings-while-the-call-is-in-progress-fr-026-sc-013)): `trunk_out`, and `provisional`, the findings so far, in the row and in the events. At most two rules are evaluated during a call.

> **Added by 007** ([R-14](../../007-leg-correlation/research.md#r-14-lists-live-and-search-fr-025)): `legs`, how many the group of the call has.

> **Added by 008** ([data model](../../008-users-access-audit/data-model.md#call-003-additive)): `tenant` and `tenant_out`. A call that leaves the limits of a subscriber ends for them, and the names that they may not know are taken out before it is sent.

> **Added by 005** ([R-07](../../005-web-ui/research.md#r-07-live-panel-one-board-per-filter-fr-003-fr-010-fr-030-sc-002-sc-009)): `media`, with `from_caller` and `from_callee`: the RTP totals (`packets`, `lost`) of each direction by the rule of a stored call, `null` while the direction is not known. They change with the counters of the call, at most once per second.
