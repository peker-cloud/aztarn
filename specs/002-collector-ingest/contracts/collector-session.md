# Contract: Collector Side of the Agent Protocol

The collector implements exactly the agent protocol of [001 agent-protocol.md](../../001-capture-agent/contracts/agent-protocol.md) (source of truth: `internal/proto/agent/v1/agent.proto`). This document fixes the collector's behavior where that contract leaves it to the collector.

## Listener

| Item | Value |
|---|---|
| Address | `agents.listen`, default `:9060` (011 documents the firewall rule) |
| TLS | 1.3 only; server certificate from the internal CA with SANs `agents.server_names` |
| ALPN | `aztarn-enroll/1`: no client certificate requested. `aztarn-agent/1`: client certificate required, verified against the internal CA, revoked node IDs refused in the handshake |
| Unknown ALPN | Handshake fails; counted `agent_handshake_refused{reason="alpn"}` |
| Handshake timeout | 10 s |
| Concurrent connections | `agents.max_connections`, default 2,000; beyond, accepted and closed at once with AZ-1020 |

## Enrollment (`aztarn-enroll/1`)

1. Read one `EnrollRequest` (frame ≤ 64 KiB).
2. Look up `token_id`:
   - unknown: `Reject{AZ-1012}`;
   - used: `Reject{AZ-1011}`;
   - expired: `Reject{AZ-1010}`.
3. Compare SHA-256 of `secret` with the stored hash in constant time; mismatch → `Reject{AZ-1012}` (the same code as unknown, so a guess learns nothing).
4. Verify the CSR signature; the key must be ECDSA P-256 or Ed25519. Otherwise `Reject{AZ-1022}` (malformed request, an existing 001 code; the agent backs off).
5. Choose the node ID (research R-06), mark the token used, write the state store, then answer `EnrollOK{node_id, certificate_der, ca_chain_der: [CA]}`.
6. Close. The secret and CSR are never logged. Each outcome is counted in `collector_enrollments_total{result}`.

Steps 2 to 5 run under one lock, so a token used concurrently succeeds once.

## Session (`aztarn-agent/1`)

| Step | Collector behavior |
|---|---|
| `Hello` | Must be the first frame within 10 s, else close. `node_id` must equal the certificate CN, else `Reject{AZ-1013}`. Selects the highest version in `protocol_versions ∩ {1}`; none → `Reject{AZ-1021}`. A live session of the same node is closed with AZ-1180 (replaced). |
| `HelloAck` | `protocol_version`, `server_time_ns` (collector clock), `resume_from_seq` per R-03 |
| `ClockProbe` | Answered at once with `ClockReply{id, t1, t2 = receive time, t3 = send time}`, both from the collector's realtime clock read as close to the socket as the runtime allows |
| `BatchEnvelope` | `uncompressed_size` ≤ 16 MiB, else AZ-1022. Decompress, decode `Batch`, check `agent_id`/`boot_id` match the session. `seq ≤ last_applied_seq` → `Ack` again, not applied. `seq > last_applied_seq + 1` (gap after the agent dropped batches): accepted; the gap is visible in the agent's drop records. Route items (R-02), then `Ack{up_to_seq: seq}` |
| `RenewRequest` | CSR checked as at enrollment; same node ID; revoked → `Reject{AZ-1013}` |
| `Ping` | `Pong` with the same `sent_ns` |
| `InstructionResult`, `MediaChunk` | Passed to the 010 instruction interface; with no 010 handler, counted in `collector_agent_ignored_frames_total{kind}` and ignored |
| Unknown `oneof` | Counted `collector_agent_ignored_frames_total{kind="unknown"}`, ignored |
| No frame for 45 s | Close |

Revocation while connected: the sweep (every 30 s) sends `Reject{AZ-1013}` and closes.

Graceful stop: stop accepting, send `Reject{AZ-1020}` to each session after its last applied batch is acknowledged, and close. Agents keep unacknowledged batches and reconnect with backoff.

## Batch application

- Every `SipMessage` with `truncated_fields` is re-parsed from `raw` with `internal/sip` before routing (FR-028).
- `drops[]` add to the node's drop counters (cumulative per boot) and to `collector_agent_drops_total{reason}`.
- `clock` updates the node's measured offset (R-10).
- `metrics` updates the node status snapshot.
- `non_invite_summary[]` goes to the aggregates.
