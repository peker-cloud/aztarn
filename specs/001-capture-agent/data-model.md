# Data Model: Capture Agent

**Feature**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md) | **Date**: 2026-12-21

All entities live in the agent's memory and are owned by the pipeline goroutine unless stated otherwise (R-04). Nothing here is stored on disk except the credential files of the agent identity. The wire form of the entities that travel to the collector is in [contracts/agent-protocol.md](./contracts/agent-protocol.md).

---

## Agent identity

| Field | Type | Rules |
|---|---|---|
| `node_id` | UUID | Assigned by the collector at enrollment; carried in the certificate subject |
| `display_name` | string | Hostname by default; max 64 characters; set at enrollment |
| `certificate` | X.509, ECDSA P-256 | Issued by the collector CA; key generated locally; files mode 0600 in a 0700 directory |
| `ca_certificate` | X.509 | Verified against the SPKI pin carried in the token |
| `enrollment_state` | enum | See state machine |
| `instructions_allowed` | set | Subset of {`capture`, `live`}, from local configuration only |
| `boot_id` | UUID | New on every process start; batch sequence numbers restart with it |

**Enrollment state**

```text
unenrolled --(valid token, EnrollOK)--> enrolled --(2/3 lifetime, RenewOK)--> enrolled
unenrolled --(token error)--> unenrolled            (retry ≥ 1 min, AZ-1010..1012)
enrolled --(revoked / unknown cert)--> rejected     (idle with backoff, AZ-1013)
rejected --(new enrollment by operator)--> enrolled
```

## Dialog

Created only by an INVITE outside a known dialog (FR-009).

| Field | Type | Rules |
|---|---|---|
| `key` | Call-ID hash + Call-ID bytes | Unique in the table; collisions resolved by comparing bytes |
| `call_id` | bytes | Max 256 bytes; longer values are truncated and flagged |
| `from_tag`, `to_tag` | bytes | `to_tag` set on the first response that carries one; forks keep the first and count others |
| `state` | enum | `early`, `confirmed`, `terminating`, `closed` |
| `created_at`, `answered_at`, `last_message_at`, `last_media_at` | kernel timestamp (ns) | `last_media_at` is updated by RTP or RTCP of any of its flows |
| `session_expires` | duration | From `Session-Expires` when a session timer was negotiated; 0 otherwise |
| `media` | list of Expected media | Max 16 media sections |
| `close_reason` | enum | `bye`, `cancel`, `rejected` (final non-2xx), `timeout_no_media`, `timeout_session_timer`, `timeout_max_duration`, `timeout_unanswered`, `evicted`, `shutdown` |

**State machine**

```text
early --2xx--> confirmed --BYE--> terminating --final response or 32 s--> closed(bye)
early --CANCEL--> terminating --> closed(cancel)
early --final non-2xx--> closed(rejected)
early --3 min without messages--> closed(timeout_unanswered)
confirmed --5 min no RTP/RTCP either direction--> closed(timeout_no_media)
confirmed --Session-Expires + 32 s without refresh--> closed(timeout_session_timer)
any --24 h since created_at--> closed(timeout_max_duration)
any --table full, oldest idle--> closed(evicted)
closed(rejected or cancel) --2xx to the INVITE while it lingers--> confirmed
```

On `closed`, the dialog's final record (counters of all its flows, close reason) goes into the next batch and its flows are released.

After `bye`, `cancel` or `rejected` the dialog **lingers** (FR-032): its messages are still recognized and forwarded. It ends 5 s after its last message and at most 32 s after it closed. A new INVITE with the same Call-ID and no To tag ends it at once and starts another dialog. At most 1,024 dialogs linger; the one that closed first gives way to another, and to a new dialog when the table is full. Lingering dialogs are not counted as active. After any other reason, or when it stops lingering, the slot returns to the free list.

## Expected media

One per SDP media section of a dialog.

| Field | Type | Rules |
|---|---|---|
| `index` | int | Position of `m=` line; re-INVITE/UPDATE updates by index |
| `offer_endpoint`, `answer_endpoint` | (IP, port) | From `c=` and `m=`; port 0 closes the section |
| `rtcp_endpoint` | (IP, port) | From `a=rtcp`, else port + 1, unless `rtcp_mux` |
| `rtcp_mux` | bool | `a=rtcp-mux` on both sides |
| `payload_types` | list of (PT, encoding, clock rate) | From `a=rtpmap` or the RFC 3551 static table; max 32 |
| `direction` | enum per side | `sendrecv`, `sendonly`, `recvonly`, `inactive`; history kept for hold and resume |
| `secure` | enum | `none`, `srtp` (`a=crypto`), `dtls_srtp` (`a=fingerprint`) |

## Media flow

One per observed RTP stream direction matched to an expected endpoint (5-tuple).

| Field | Type | Rules |
|---|---|---|
| `key` | 5-tuple (src IP, src port, dst IP, dst port, UDP) | Unique in the flow table |
| `dialog` | slab index | Owning dialog |
| `media_index` | int | Expected media section |
| `direction` | enum | `offerer_to_answerer` or `answerer_to_offerer` |
| `sdp_origin` | enum | `offer`, `answer`, `reinvite`, `update`, `candidate_promoted` |
| `sdp_address_mismatch` | optional (announced, observed) | Set when matched by the local port only (R-06) |
| `counters` | RTP statistics | See below |
| `ssrc_history` | list of (SSRC, first seen, packets) | Max 8 entries; then counted only |
| `fingerprint` | Fingerprint | Optional |
| `rtcp` | counters | Reports seen per type |

**RTP statistics** (per flow and current SSRC segment, totals kept across segments): `packets`, `bytes` (as seen on the wire), `first_at`, `last_at`, `ssrc`, `payload_type` (last), `payload_type_changes`, `ext_highest_seq`, `base_seq`, `expected`, `received`, `lost` (≥ 0), `duplicates`, `out_of_order`, `max_burst_loss`, `jitter` (RTP timestamp units and ms; unknown when no clock rate), `silence_count`, `silence_total`, `silence_longest`, `silence_recent` (last 16 as start + length).

Snapshots sent in batches are **cumulative** (totals since the flow began), not deltas. A dropped batch then loses no counts: the next snapshot carries them. The spec's Key Entities list "flow counter deltas"; cumulative snapshots carry the same information, and the collector derives per-second deltas and series by subtracting snapshots (002).

## Flow candidate

RTP in the configured port ranges that matches no expected endpoint yet (early media, RTP before SDP).

| Field | Type | Rules |
|---|---|---|
| `key` | 5-tuple | Unique |
| `first_at`, `last_at` | timestamp | Expires 2 s after `first_at` without promotion |
| `counters` | RTP statistics | Carried over on promotion |

Bound: 1,024 candidates. Overflow and expiry are counted (`candidates_dropped{reason}`).

## Fingerprint

| Field | Type | Rules |
|---|---|---|
| `flow` | flow key | |
| `first_seq`, `first_timestamp` | uint16, uint32 | Of the first hashed packet |
| `hashes` | list of uint64 | FNV-1a 64 over the RTP payload; N entries (default 20) |
| `complete` | bool | False when the full-length entry expired before N packets |

## Full-length entry

An endpoint whose RTP the kernel filter returns whole (R-03).

| Field | Type | Rules |
|---|---|---|
| `endpoint` | (IP, port) | Unique |
| `purpose` | enum | `fingerprint`, `capture`, `live` |
| `owner` | flow key or instruction ID | |
| `expires_at` | monotonic time | Fingerprint: added + 3 s; capture/live: instruction end |

Bound: 512 entries in total, at most 128 with purpose `fingerprint`. Changes re-attach the filter at most every 50 ms.

## TCP stream

| Field | Type | Rules |
|---|---|---|
| `key` | 4-tuple | Unique |
| `next_seq` | uint32 | |
| `buffer` | bytes | Max 64 KiB |
| `held_segments` | list | Max 8 out of order |
| `mode` | enum | `sip`, `websocket_upgrade`, `websocket` |
| `last_at` | timestamp | Idle timeout 5 min |

Bound: 1,024 streams.

## Non-INVITE summary row

| Field | Type | Rules |
|---|---|---|
| `source_ip` | IP | |
| `method_or_class` | string | Method for requests, `1xx`..`6xx` for responses |
| `transport` | enum | `udp`, `tcp`, `ws` |
| `count` | uint64 | Within the batch window |
| `first_at`, `last_at` | timestamp | |

Bound: 4,096 rows per batch window; the rest goes to one `other` row and to `non_invite_overflow`.

## Instruction

| Field | Type | Rules |
|---|---|---|
| `id` | UUID | From the collector; unique among active instructions |
| `type` | enum | `capture`, `live` (closed set) |
| `target` | Call-ID, or criteria (normalized numbers, endpoints) | Live: exactly one Call-ID |
| `max_duration`, `max_bytes` | requested | Clamped to local maximums |
| `effective_duration`, `effective_bytes` | applied | Reported back in `InstructionResult` |
| `state` | enum | See below |
| `started_at` | monotonic time | |
| `bytes_used`, `packets` | uint64 | Enforced locally |

```text
received --disabled locally--> refused(AZ-1031)
received --invalid or over capacity--> refused(code)
received --valid--> active --stop / duration / bytes / call end / connection lost (live)--> ended(reason)
```

Bounds: 16 active captures, 4 active live forwards (configurable).

## Batch

| Field | Type | Rules |
|---|---|---|
| `agent_id`, `boot_id` | UUID | |
| `seq` | uint64 | Monotonic per boot, starting at 1 |
| `window_start`, `window_end` | timestamp | Kernel time of the window |
| `sip_messages` | list | Raw bytes, capture time, addresses, transport, interface, extracted fields |
| `flow_snapshots` | list | Cumulative statistics of flows active in the window |
| `fingerprints` | list | Completed in the window |
| `dialog_closes` | list | Dialog key, close reason, final flow statistics |
| `rtcp_reports` | list | Parsed values and raw bytes |
| `non_invite_summary` | list | Rows of the window |
| `drops` | list of Drop record | Since the previous batch |
| `clock` | optional | Host clock status, offset result |
| `metrics` | optional | Every 60 s |

Bounds: 256 KiB uncompressed (closes the batch early); encoded batches go to the queue.

## Queue entry

| Field | Type | Rules |
|---|---|---|
| `seq` | uint64 | |
| `encoded` | bytes | zstd-compressed batch |
| `counts` | per kind | Messages, snapshots, reports (used for drop accounting) |
| `sent` | bool | Sent but not acknowledged; resent after reconnection |

Bound: 8 MiB of `encoded` in total; drop oldest.

## Drop record

| Field | Type | Rules |
|---|---|---|
| `reason` | enum | `kernel_ring`, `queue_full`, `table_full`, `evicted`, `message_too_large`, `tcp_buffer`, `tcp_streams`, `fragments`, `candidates`, `full_length_set`, `hep_queue`, `live_buffer`, `parse_error` |
| `kind` | enum | `packet`, `sip_message`, `flow`, `dialog`, `batch`, `rtcp_report`, `media_chunk` |
| `count` | uint64 | |
| `window_start`, `window_end` | timestamp | |

## Clock status

| Field | Type | Rules |
|---|---|---|
| `synchronized` | bool | False when `STA_UNSYNC` or `TIME_ERROR` |
| `estimated_error_us`, `max_error_us` | int64 | From adjtimex |
| `kernel_offset_us` | int64 | From adjtimex, when available |
| `collector_offset_ns`, `round_trip_ns` | int64 | Best of the last probe series |
| `probe_at` | timestamp | |
| `steps` | list of (at, size) | Last 8 |

## HEP destination

| Field | Type | Rules |
|---|---|---|
| `name` | string | Unique |
| `address` | host:port | |
| `transport` | enum | `udp`, `tcp`, `tls` |
| `node_id`, `password` | uint32, secret | Password never logged nor shown in status |
| `queue_bytes` | int | Default 1 MiB; drop oldest |
| `counters` | sent, dropped, errors, state | |

## Bounds summary

| Bound | Default | Key | When reached |
|---|---|---|---|
| Ring per interface | 4 × 1 MiB | `capture.ring.blocks`, `capture.ring.block_bytes` | Kernel drops, `drops{reason="kernel_ring"}` |
| Active dialogs | 5,000 | `limits.dialogs` | Evict oldest idle, else refuse |
| Lingering dialogs | 1,024; 5 s idle, 32 s at most | fixed | The one that closed first gives way; later messages count as outside dialogs |
| Followed flows | 20,000 | `limits.flows` | Evict oldest idle, else refuse |
| Flow candidates | 1,024, 2 s | `limits.candidates` | Drop new, count |
| Full-length set | 512 (128 fingerprint) | `limits.full_length` | Skip fingerprint / refuse instruction |
| SIP message size | 65,535 B | `sip.max_message_bytes` | Count, not forwarded |
| TCP streams | 1,024 | `sip.tcp.max_streams` | Drop new stream |
| TCP buffer per stream | 64 KiB | `sip.tcp.max_buffer_bytes` | Resynchronize, count |
| Fragment table | 256 datagrams, 2 s | `capture.fragment_table` | Drop, count |
| Non-INVITE rows | 4,096 per window | `sip.non_invite.max_rows` | `other` row, count |
| Batch size | 256 KiB | `batch.max_bytes` | Close batch early |
| Queue | 8 MiB | `queue.max_bytes` | Drop oldest, count |
| HEP queue per destination | 1 MiB | `hep.destinations[].queue_bytes` | Drop oldest, count |
| Live forward buffer | 1 MiB | `instructions.live.buffer_bytes` | Drop, count |
| Active instructions | 16 capture, 4 live | `instructions.*.max_active` | Refuse |
| Status connections | 4 | fixed | Close extra |
| Diag log buffer | 100 lines | fixed | Oldest line overwritten |
| Go heap soft limit | 20 MiB | `limits.memory_soft` | GC pressure; RSS stays near the cap |

> **Added by 007** ([data model](../007-leg-correlation/data-model.md#agent-protocol-agentv1-additive)): window of streams in progress, 64 streams for 1 to 3 s.
