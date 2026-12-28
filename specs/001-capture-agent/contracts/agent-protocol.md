# Contract: Agent Protocol v1

The agent side of the agent ↔ collector protocol. The collector side is implemented in 002, which must accept exactly this. The source of truth is `internal/proto/agent/v1/agent.proto`; this document fixes its behavior.

## Transport

| Item | Value |
|---|---|
| Direction | Agent connects out; the collector never connects to the agent |
| TLS | 1.3 only. Mutual authentication after enrollment |
| ALPN | `aztarn-enroll/1` for enrollment (server authentication only, CA pinned by token), `aztarn-agent/1` for sessions |
| Port | One collector port for both ALPNs (chosen by 011; documented default 9060) |
| Framing | `uint32` big-endian length + Protobuf `Frame`. Maximum frame 4 MiB; a larger declared length closes the connection with AZ-1022 |
| Keepalive | `Ping` every 15 s without traffic; connection closed after 45 s without any frame |

`Frame` is a `oneof` of the messages below. Unknown `oneof` cases are counted and ignored (forward compatibility), except inside the instruction set, where unknown types are refused (closed set).

## Versions

`Hello.protocol_versions` lists what the agent implements: the current version and the previous one (FR-020). The collector answers with the selected version in `HelloAck`, or `Reject{code: AZ-1021}` when none matches. v1 is the first version; until v2 exists, the list is `[1]`.

## Enrollment (ALPN `aztarn-enroll/1`)

```text
agent → EnrollRequest{token_id, secret, csr_der, hostname, agent_version}
agent ← EnrollOK{node_id, certificate_der, ca_chain_der[]}            or
agent ← Reject{code, message}     codes: AZ-1010 expired, AZ-1011 already used, AZ-1012 unknown
```

The agent closes the connection after the answer. The token secret is never logged.

The collector's certificate chain on this ALPN includes its CA certificate. The agent verifies the leaf against the chain certificate whose SHA-256 SubjectPublicKeyInfo pin matches the token (AZ-1014 otherwise), then checks that the issued certificate carries its own key, chains to that CA and names `node_id` as its subject.

**Enrollment token**: base64url without padding of `version (1 byte, 1) | id length (1 byte, 1–64) | id | secret (32 bytes) | CA pin (32 bytes, SHA-256 of the CA's SubjectPublicKeyInfo) | address length (1 byte) | address (host:port, may be empty)`.

## Session (ALPN `aztarn-agent/1`)

```text
agent → Hello{node_id, boot_id, agent_version, protocol_versions[], last_acked_seq_known, capabilities{capture, live}, addresses[] (since 007)}
agent ← HelloAck{protocol_version, server_time, resume_from_seq}
agent ↔ ClockProbe / ClockReply   ×8, then every clock.offset_interval
agent → Batch (zstd)              repeated
agent ← Ack{up_to_seq}            cumulative
agent ← Instruction               any time
agent → InstructionResult
agent → MediaChunk                only for active live forwards
agent → RenewRequest{csr_der}     at 2/3 of certificate lifetime
agent ← RenewOK{certificate_der} | Reject
agent ↔ Ping / Pong
agent ← Reject{code, message}     then the collector closes
```

- Batches are sent in sequence order. After reconnection, the agent resends every queued batch with `seq >= resume_from_seq`. The collector deduplicates by `(node_id, boot_id, seq)` (002 FR-004).
- `Ack{up_to_seq}` removes every queued batch up to that sequence.
- `capabilities` reflects local configuration, so the collector can show a refused node without sending instructions (010 scenario 3).

## Clock exchange

```text
ClockProbe{id, t1}              agent send time (CLOCK_REALTIME, ns)
ClockReply{id, t1, t2, t3}      collector receive and send times
```

The agent records t4 on receipt and reports `offset = ((t2 − t1) + (t3 − t4)) / 2` of the probe with the smallest `(t4 − t1) − (t3 − t2)` in the next batch's `clock` field (R-11).

## Batch

`Frame.batch` = `BatchEnvelope{seq, codec: ZSTD, uncompressed_size, data}`. `data` decompresses to `Batch`, whose fields are those in [../data-model.md](../data-model.md#batch):

| Field | Content |
|---|---|
| `sip_messages[]` | `raw`, `ts_ns`, `src`, `dst`, `transport`, `interface`, `call_id`, `method` or `status`, `cseq_num`, `cseq_method`, `from_uri`, `from_tag`, `to_uri`, `to_tag`, `via_branch`, `contact`, `user_agent`, `reason`, `custom_headers{}`, `truncated_fields` |
| `flow_snapshots[]` | flow key, dialog `call_id`, media index, direction, `sdp_origin`, `sdp_address_mismatch`, cumulative RTP statistics, current SSRC, SSRC history |
| `fingerprints[]` | flow key, `first_seq`, `first_timestamp`, `hashes[]`, `complete`; since 007 `in_progress`, `first_ns`, `not_looked_at` |
| `dialog_closes[]` | `call_id`, tags, `close_reason`, `closed_at`, final flow snapshots |
| `rtcp_reports[]` | `ts_ns`, addresses, flow key when matched, parsed SR/RR/SDES/BYE/XR, `raw`, `encrypted` |
| `non_invite_summary[]` | rows of [Non-INVITE summary row](../data-model.md#non-invite-summary-row) |
| `drops[]` | [Drop records](../data-model.md#drop-record) |
| `clock` | [Clock status](../data-model.md#clock-status) |
| `metrics` | Present every 60 s; names in [metrics.md](./metrics.md) |

Unknown values are encoded as absent fields (Protobuf `optional`), never as 0 (Principle I).

Extracted fields longer than their bound (for example a Call-ID over 256 bytes, [data-model.md](../data-model.md#dialog) `Dialog.call_id`) are truncated and listed in `truncated_fields`. The collector MUST then re-extract them from `raw`, which is always complete, before joining messages into calls.

## Instructions (closed set, FR-022)

| Message | Fields | Agent behavior |
|---|---|---|
| `StartCapture` | `id`, `target` (`call_id` or `criteria{numbers[], endpoints[]}`), `max_duration`, `max_bytes` | Validate, clamp to local maximums, add full-length entries for matching calls, feed `CaptureSink` |
| `StopCapture` | `id` | End; idempotent |
| `StartLiveForward` | `id`, `call_id`, `max_duration`, `max_bytes` | Validate, clamp, send `MediaChunk`s; ends on stop, limit, call end or connection loss |
| `StopLiveForward` | `id` | End; idempotent |

`InstructionResult{id, status: accepted|refused|ended, code, effective_duration, effective_bytes, end_reason, bytes_used}`. Refusal codes: AZ-1031 disabled locally, AZ-1032 limit exceeded locally (too many active), AZ-1033 full-length set full, AZ-1034 invalid target, AZ-1035 unknown instruction type.

`MediaChunk{instruction_id, packets[]{ts_ns, src, dst, raw}}`: at most 64 KiB per chunk, sent outside the batch queue.

There are no other instruction types. A test checks the generated `oneof` against this table.

## Errors on the session

| Code | Meaning | Agent behavior |
|---|---|---|
| AZ-1013 | Certificate revoked or unknown | Idle; exponential backoff; log at most once per step |
| AZ-1020 | Collector overloaded | Reconnect with backoff; keep queue |
| AZ-1021 | No common protocol version | Idle with backoff; status shows versions |
| AZ-1022 | Frame too large or malformed | Close; reconnect with backoff |
