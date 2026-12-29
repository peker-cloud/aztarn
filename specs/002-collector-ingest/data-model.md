# Data Model: Collector Ingest and Call Assembly

Entities kept by the collector, their states and their bounds. Calls in progress live only in memory (Principle V); the state store holds identity data only (R-05). Times are nanoseconds since the Unix epoch unless noted. "Corrected" means aligned to the collector's clock (R-10).

## Node

| Field | Type | Notes |
|---|---|---|
| `id` | string ≤ 64 | Agent: from enrollment (R-06). HEP: `<source>/<capture id>` |
| `kind` | enum | `agent`, `hep` |
| `auth` | enum | `certificate`, `hep_key`, `none` (HEP `no_key`, shown as unauthenticated) |
| `source_name` | string | HEP only: the configured source |
| `connection` | enum | `connected`, `disconnected`, `revoked`; HEP: `receiving`, `idle` (no packet for 5 min) |
| `protocol_version` | uint32 | Agents only |
| `boot_id`, `last_applied_seq` | string, uint64 | Agents only (R-03) |
| `last_data_at` | time | |
| `capabilities` | {capture, live} | From `Hello` |
| `clock` | Clock offset record | Current correction |
| `host_clock` | {synchronized, est_error_ns, max_error_ns} | Agents: from `ClockStatus`; unknown fields absent |
| `agent_metrics` | {at, counters, gauges} | Agents: the last `AgentMetrics` of a batch, at most 512 series each |
| `drops` | map reason → uint64 | Agent-reported drops (cumulative per boot) plus collector-side drops for this node |
| `replaced_sessions` | uint64 | Second sessions with the same ID (R-06) |
| `last_refusal` | {reason, at} | HEP: last packet refusal |
| `cert` | {serial, not_after} | Agents only |
| `revoked` | {at, actor} | Absent unless revoked |

Persisted in `nodes.json`: id, kind, cert, revoked, boot_id, last_applied_seq. Everything else is in memory.

## Enrollment token

| Field | Type | Notes |
|---|---|---|
| `id` | 16 random bytes | Also in the printed token (001 token format) |
| `secret_sha256` | 32 bytes | The secret is never stored; compared in constant time |
| `expires_at` | time | Default creation + 24 h (`agents.token_ttl`, 1 min to 30 days) |
| `node_name` | string ≤ 64 | Optional intended node ID |
| `created_by` | {uid, user} | From `SO_PEERCRED` |
| `used_at`, `node_id` | time, string | Set on use |

States: `unused → used` or `unused → expired`. Used or expired tokens are deleted 30 days later. At most 1,000 unused tokens (AZ-1112).

## Agent certificate

| Field | Type | Notes |
|---|---|---|
| `serial` | 128-bit random | |
| `node_id` | string | Certificate subject CN |
| `not_before`, `not_after` | time | Validity `agents.cert_validity`, default 90 days |

Renewal issues a new serial for the same node. Revocation is by node ID (R-04).

## Input item

The normalized unit routed to a shard (R-01). It is one of:

- **SIP observation:** node, capture time, corrected time, correction, src, dst, transport, raw (complete), the extracted fields of 001's `SipMessage` (re-extracted when truncated, FR-028), and the parsed SDP when present.
- **Flow snapshot:** node, flow key, Call-ID, media index, direction, SDP origin, cumulative RTP statistics, SSRC history (001 data model).
- **RTCP report:** node, capture time, addresses, flow key when known, parsed blocks, raw, form (`binary` or `hep_json`).
- **Dialog close (agent):** node, Call-ID, tags, reason, time, final snapshots.
- **Fingerprint:** node, flow key, hashes (passed through to 007).
- **Non-INVITE row:** goes to the aggregates, not to a call.

## Active call

| Field | Type | Notes |
|---|---|---|
| `uuid` | UUID v4 | Created with the call; idempotency key for writes (R-13) |
| `call_id` | bytes ≤ 1,024 | Longer Call-IDs are refused and counted `call_id_too_long` |
| `state` | enum | `trying`, `early`, `confirmed`, `terminating`, `failed`, `closed` |
| `partial` | bool | Created from an in-dialog message (FR-005) |
| `dialogs` | list ≤ 16 | From tag, To tag, state, CSeq tracking, session timer |
| `hops` | list ≤ 1,000 | See Hop |
| `raw_bytes` | uint32 | ≤ 1 MiB per call |
| `flows` | list ≤ 32 | Flow key per node and direction, last snapshot, expected from SDP |
| `rtcp` | list ≤ 2,000 | RTCP reports |
| `overflow` | map method → count | Messages beyond the per-call caps |
| `order_conflict` | bool | R-09 |
| `first_at`, `last_at` | corrected time | |
| `timers` | {grace, no_media, session, absolute, unanswered} | R-08 |
| `nodes` | set of node IDs | |

State transitions:

```text
trying ──1xx──▶ early ──2xx──▶ confirmed ──BYE──▶ terminating ──grace──▶ closed
  │               │                 │
  │               └──final ≥300──▶ failed ──grace──▶ closed
  └──final ≥300──▶ failed
any ── timeout (no media, session, absolute, unanswered) ──▶ closed
any ── evicted (early or later) ──▶ closed   (trying: counted only, never stored)
```

Close reasons: `bye`, `cancel`, `failure_response`, `no_media`, `session_timer`, `max_duration`, `unanswered`, `evicted`, `collector_shutdown`.

## Hop

| Field | Type | Notes |
|---|---|---|
| `seq` | uint32 | Causal position (R-09), from 1 |
| `key` | {cseq_num, cseq_method, method or status, via_branch, to_tag, body_hash} | Dedup key (R-11) |
| `observations` | list ≤ 8 | Further observations are counted `observations_cap`, not kept. One per node: node, capture time, corrected time, correction {offset_ns, source, confidence}, src, dst, transport, raw |
| `retransmission` | bool | Same node, same key |
| `uncorrected` | bool | Node without a usable offset |

## Clock offset record

| Field | Type | Notes |
|---|---|---|
| `node_id` | string | |
| `offset_ns` | int64 | Node clock − collector clock; corrected = capture − offset |
| `source` | enum | `measured`, `estimated`, `none` |
| `estimated_against` | node ID | Estimated only |
| `confidence` | float [0, 1] | Measured: 1. Estimated: R-10 |
| `samples` | uint32 | |
| `at` | time | Collector time of the value |

At most 64 segments kept per node (drift interpolation), 512 samples per estimated pair.

## Closed call record

- `CallSummary`: uuid, call_id, partial, close reason, first and last corrected time, caller and callee (from the first INVITE: From and To user parts and URIs), nodes, hop count, retransmissions, outcome (final status of the INVITE or `answered`), release cause fields (status, Reason header, Q.850 when present), flow count, overflow counts, corrections summary (per node offset and source), analyzer output reference (006).
- `CallDetail` (Protobuf, zstd): every hop with every observation and raw SIP, flows with final snapshots and SSRC history, RTCP reports, clock offset records used, overflow, correlation hints. Schema in [contracts/call-sink.md](./contracts/call-sink.md#detail-block).
- `LateAddition`: call uuid, observations, written separately (R-14).

## Audit record

| Field | Type | Notes |
|---|---|---|
| `at` | time | |
| `actor` | {uid, user} | From `SO_PEERCRED` |
| `action` | enum | `token_create`, `agent_revoke`, `config_reload` (SIGHUP; actor is the collector process, target the configuration file) |
| `target` | string | Token ID or node ID; never the token secret |
| `result` | enum | `ok`, `refused` with error code (`code`) |
| `prev_sha256` | 32 bytes, hex | SHA-256 of the previous line; zeros for the first record |

Written to `state.dir/audit/`, append-only (research R-16). The file `end` has the hash of the newest record (008 research R-10).

## Per-minute aggregate

| Field | Type | Notes |
|---|---|---|
| `minute` | time (UTC, truncated) | |
| `node_id`, `source_addr` | string, IP | |
| `kind` | enum | `method` (non-INVITE) or `outcome` (calls) |
| `name` | string ≤ 32 | Method, or outcome: `answered`, `failed`, `cancelled`, `evicted`, `dropped` |
| `count` | uint64 | |
| `correction` | bool | Delta row for an already flushed minute (R-14) |

## Live event

| Field | Type | Notes |
|---|---|---|
| `type` | enum | `call_started`, `hop_added`, `counters_updated`, `call_closed`, `call_linked`, `gap` |
| `call_uuid` | UUID | |
| `node_ids`, `trunk` | list, string | Scope fields (008); trunk is filled by 006/008 mapping, empty in 002 |
| `delta` | object | Fields changed since the last event of that call |
| `at` | time | |

## Collector event

| Field | Type | Notes |
|---|---|---|
| `type` | enum | `clock_offset` (AZ-1170), `clock_step` (AZ-1171), `write_queue_full` (AZ-1161), `cap_reached` (AZ-1162), `node_replaced` (AZ-1180), `sink_failing` (AZ-1160) |
| `subject` | string | Node ID or cap name |
| `value`, `threshold` | number | Measured value next to its threshold (Principle XV) |
| `at` | time | |

## Bounds

| Bound | Default | Key | When reached |
|---|---|---|---|
| Active calls | 20,000 | `limits.active_calls` | Evict per R-08 (`collector_evicted_total`); with only established calls, drop and count `active_calls_cap` |
| Hops per call | 1,000 | `limits.hops_per_call` | Count in call `overflow` |
| Raw SIP per call | 1 MiB | `limits.raw_bytes_per_call` | Count in call `overflow` |
| Flows per call | 32 | `limits.flows_per_call` | Count `flows_cap` |
| RTCP reports per call | 2,000 | `limits.rtcp_per_call` | Count `rtcp_cap` |
| Dialogs per call | 16 | `limits.dialogs_per_call` | Count `dialogs_cap` |
| Observations per hop | 8 | fixed | Count `observations_cap` |
| Dialog close records per call | 64 | fixed | Count `closes_cap` |
| Fingerprints per call | 64 | fixed | Count `fingerprints_cap` |
| Call-ID length | 1,024 bytes | fixed | Refuse and count `call_id_too_long` |
| Shard inbox | 16,384 items | `assembly.inbox` | Agents wait (R-02); HEP UDP drops |
| HEP UDP queue | 65,536 packets | `hep.queue` | Drop `hep_queue_full` |
| HEP packet size | 64 KiB | fixed | Drop `hep_too_large` |
| Agent frame | 4 MiB | fixed (001) | Close with AZ-1022 |
| Write queue | 256 MiB encoded | `writeq.max_bytes` | Drop oldest `write_queue_full` |
| Late index | 200,000 calls | `limits.late_index` | Evict oldest; later messages `late_dropped` |
| Aggregate keys per minute | 100,000 | `limits.aggregate_keys` | Fold into `other`; count |
| Live subscribers | 256 | `live.max_subscribers` | Refuse new subscriber |
| Subscriber ring | 8,192 events | `live.ring` | Drop oldest; `gap` event |
| Live query rows | 1,000 | fixed | Truncate with `more: true` |
| Collector events | 1,000 | fixed | Drop oldest |
| Unused tokens | 1,000 | fixed | AZ-1112 |
| Nodes with per-node metrics | 1,000 | fixed | Sum into `other` |
| Admin request | 64 KiB | fixed | Close |
| Audit storage | 256 MiB, 365 days (008) | `audit.max_bytes`, `storage.retention.audit` | Delete the oldest files, with a record of their period |
