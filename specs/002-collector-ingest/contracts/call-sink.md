# Contract: Call Sink (interface to 003)

The collector hands closed calls, late additions and aggregates to storage through one interface. 002 ships `memsink` and `slowsink`; 003 implements the PostgreSQL and SQLite sinks.

Since 003, records also carry their storage day, and a `NonInviteTx` record exists; see 003's [storage-interface.md](../../003-storage-retention-archive/contracts/storage-interface.md) and [data-model.md](../../003-storage-retention-archive/data-model.md#sink-records-changes-to-002).

## Interface

```go
// Package writeq
type Record interface{ isRecord() } // *CallRecord | *LateAddition | *AggregateRows

type CallSink interface {
	// Write stores a batch. It MUST be idempotent: a record whose key was
	// already stored is skipped without error (call UUID; late addition
	// UUID; aggregate row ID). It returns only after the batch is committed
	// (003 R-05: with asynchronous commit, a crash of the database host can
	// lose a documented window of at most a second).
	Write(ctx context.Context, batch []Record) error
	// Ready reports whether writes can currently succeed (used by /readyz).
	Ready(ctx context.Context) error
}
```

- Batches hold at most 500 records and are written by one goroutine in queue order.
- On error, the same batch is retried with backoff (1 s doubling to 30 s) until it succeeds or the queue drops its oldest records.
- A context deadline of 30 s applies per attempt.

## Records

| Record | Key | Content |
|---|---|---|
| `CallRecord` | `call_uuid` | `CallSummary` fields ([data-model.md](../data-model.md#closed-call-record)) + `detail` (zstd bytes) + `detail_dict_id` (0 in 002) |
| `LateAddition` | `uuid` (new per addition) | `call_uuid`, `detail` of the added observations |
| `AggregateRows` | `row_id` = hash(minute, node, source, kind, name, flush sequence) | rows of [Per-minute aggregate](../data-model.md#per-minute-aggregate) |

> **Added by 006**: `QualityRows`, written together or not at all. Each row has `id` (new per row), the start of its minute or quarter, scope and names, whether it is a difference, and the encoded values ([data model](../../006-quality-analytics/data-model.md)).

Unknown values are absent (null), never 0.

## Detail block

`internal/proto/call/v1/detail.proto`, schema version 1:

```text
CallDetail {
  uint32 schema = 1;                       // 1
  bytes  call_uuid = 2;
  repeated Hop hops = 3;                   // causal order
  repeated Flow flows = 4;
  repeated RtcpReport rtcp = 5;            // agent.v1.RtcpReport plus node and form
  repeated ClockCorrection corrections = 6;
  map<string, uint64> overflow = 7;
  repeated agent.v1.Fingerprint fingerprints = 8;
  bool partial = 9;
  bool order_conflict = 10;
}
Hop { uint32 seq; HopKey key; bool retransmission; bool uncorrected; repeated Observation observations; }
Observation { string node_id; int64 capture_ns; int64 corrected_ns; optional ClockCorrection correction;
              agent.v1.Endpoint src; agent.v1.Endpoint dst; agent.v1.Transport transport; bytes raw; }
ClockCorrection { string node_id; int64 offset_ns; Source source; float confidence; string estimated_against; }
Flow { string node_id; agent.v1.FlowSnapshot snapshot; repeated agent.v1.SsrcEntry ssrc_history; }
```

`raw` is the message exactly as captured (Principle I). Fields reuse `agent.v1` types where they are identical, so 004 can decode them with one generated package set. Readers MUST reject a `schema` they do not know.
