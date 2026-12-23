# Contract: Live Events and Live Index

The internal interface between the collector and the web layer (005). 005 serves the events to browsers over Server-Sent Events; this contract is in-process Go.

## Subscription

> **Changed by 004** ([R-15](../../004-search-api/research.md#r-15-live-calls-fr-015-sc-009)): `Filter` becomes a compiled query of the search language, `Scope` comes from the access decision of 004 (extended by 008), and an event carries the row before the change, so that a call that stops matching can be reported. The code below is the version of 002.

```go
// Package live
type Filter struct {
	Text     string     // matched against Call-ID, From/To user parts and URIs
	NodeIDs  []string
	Addr     netip.Prefix
	States   []State
	Partial  *bool
}

type Scope func(e *Event) bool // supplied by 008; evaluated in the hub

type Hub interface {
	Subscribe(f Filter, s Scope) (*Subscription, error) // AZ-1163 beyond live.max_subscribers
	Query(f Filter, s Scope, limit int) (rows []IndexRow, more bool) // limit ≤ 1,000
}

type Subscription struct{ C <-chan Event; /* Close() */ }
```

## Events

| Type | Sent | Payload |
|---|---|---|
| `call_started` | At once | Index row |
| `hop_added` | Coalesced, ≤ 1 per call per second | New hops (seq, node, corrected time, summary line) and changed positions |
| `counters_updated` | Coalesced, ≤ 1 per call per second | Flow counters changed since the last event |
| `call_closed` | At once | Close reason, final index row |
| `call_linked` | When 007 links legs | Linked call UUIDs, method, confidence (probable links labeled as such) |
| `gap` | When the subscriber's ring overflowed | Number of events lost; the client should re-query |

Every event carries `call_uuid`, `node_ids`, `trunk` (empty until 006/008 provide trunk mapping) and the collector time it was emitted. Out-of-scope events are never delivered (008 scope evaluated in the hub).

## Index row

`call_uuid`, `call_id`, `state`, `partial`, `caller`, `callee`, `from_uri`, `to_uri`, `node_ids`, `src`, `dst` (first INVITE), `first_at` (corrected), `hops`, `flows`. The same field names as the 004 search API, so one filter expression serves both.
