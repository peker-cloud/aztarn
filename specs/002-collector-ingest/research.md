# Research: Collector Ingest and Call Assembly

Decisions for [plan.md](./plan.md). Each entry gives the decision, why, and what else was considered.

## R-01. Process structure, shards and ownership (FR-005, FR-020, SC-001)

- **Decision**: Every input item (SIP message, flow snapshot, dialog close, RTCP report, fingerprint) is normalized into an `ingest.Item` and routed by `hash(Call-ID) mod shards` to one assembly shard.
  - Each shard is one goroutine with a bounded inbox and owns its calls, timers and live index slice. No locks are taken on the call path.
  - Items without a Call-ID go to the shard of their call, found through a per-shard flow index (RTCP reports and flow snapshots carry the flow key and, from agents, the Call-ID).
  - The router is the `Owner` interface. In 002 it always returns "this collector, shard n"; a multi-collector deployment would replace it (FR-020).
  - Default: 4 shards, capped at `runtime.NumCPU()`.
- **Rationale**: Single-owner loops are what made the agent's pipeline allocation-free and simple to reason about (001 R-04). Sharding by Call-ID keeps every message of a call on one goroutine. Four shards use the 2 vCPU reference host fully, with headroom for the readers and the writer.
- **Alternatives considered**: One global map with a mutex (contention at 50 calls/s with ~10 items per call per second is fine, but live queries and the close path would stall ingest). Actor per call (millions of goroutines under flood; unbounded).

## R-02. Backpressure and acknowledgment (FR-004, FR-024, SC-005)

- **Decision**:
  - **Agent sessions.** A session decodes a batch, routes its items to the shard inboxes, and sends `Ack{up_to_seq}` once every item of the batch is in an inbox ("applied in memory", spec Assumptions). If an inbox is full, the session waits, which pushes back over TCP so the agent's bounded queue absorbs the burst (001 FR-019); nothing is dropped at the collector for agent data. A session waits at most 5 s per batch; after that it closes with AZ-1020 (overloaded) and the agent reconnects with backoff, keeping its queue. The collector remembers how many items of that batch the shards took, so the batch sent again continues from there and no item is applied twice.
  - **HEP over UDP** cannot push back. Packets go into a bounded queue (65,536) and are dropped and counted with reason `hep_queue_full` when it is full.
  - **HEP over TCP or TLS** pushes back like an agent session.
- **Rationale**: Agent data has a bounded, acknowledged queue on the far end, so blocking is the lossless choice under short overloads. UDP has no such buffer.
- **Alternatives considered**: Ack on receipt before routing (a full inbox would then have to drop data the agent believes is delivered). Ack after persistence (impossible: calls in progress are written only at close).

## R-03. Batch deduplication and resume (FR-004, User Story 5 scenario 3)

- **Decision**:
  - For each node, the collector keeps `(boot_id, last_applied_seq)` in memory and saves it in the node record of the state store on graceful stop and every 60 s.
  - On `Hello`, `resume_from_seq` is `last_applied_seq + 1` when the boot ID matches, and 0 otherwise. A batch with `seq <= last_applied_seq` for the current boot is acknowledged again and not applied.
  - A new boot ID resets the sequence.
- **Rationale**: This is exactly the contract of 001 (`(node_id, boot_id, seq)`). Saving the last sequence lets a collector restarted gracefully refuse the batches it already applied, which SC-005 needs across graceful restarts.
- **Alternatives considered**: A per-batch hash set (memory proportional to history).

## R-04. Internal CA, certificates and revocation (FR-001, FR-025)

- **Decision**:
  - **CA.** Generated at first start: ECDSA P-256, validity 10 years, subject `Aztarn collector CA`. Key at mode 0600 in the state store.
  - **Server certificate.** The agent port uses a certificate issued by the same CA, with the SANs listed in `agents.server_names` (default: the host name). The enrollment ALPN sends the CA in the chain so the agent can match the pin (001 contract).
  - **Agent certificates.** Validity 90 days (`agents.cert_validity`), subject CN = node ID, client-auth key usage. The agent renews at two thirds of the lifetime over its session (`RenewRequest`), and the collector reissues for the same node after checking that the CSR key signature is valid.
  - **Revocation** is by node ID:
    - The revoked set is checked in `VerifyPeerCertificate` at every handshake (AZ-1013).
    - A sweep every 30 s closes open sessions of revoked nodes, so they close within the one minute FR-025 allows.
    - Renewal is refused for revoked nodes.
- **Rationale**: The standard library covers everything, and the agent side was built against exactly this. Revocation by node ID is simpler than CRLs and enough because the collector is the only verifier.
- **Alternatives considered**: An external CA or ACME (an operator could still bring one later; not needed for an internal mutual-TLS link). OCSP or CRL files (no other verifier exists).

## R-05. State store (FR-025, FR-026)

- **Decision**: Files under `state.dir` (default `/var/lib/aztarn/collector`, 0700):
  - `ca.key`, `ca.crt`, `server.key`, `server.crt`;
  - `nodes.json` (node ID, kind, first enrollment, certificate serial and expiry, last boot ID and sequence, revoked flag with time and actor);
  - `tokens.json` (token ID, SHA-256 of the secret, expiry, creator, intended node name, use time, resulting node).

  Each write goes to a temp file, then fsync and rename. Used and expired tokens are kept for 30 days for audit, then removed. At most 1,000 unused tokens exist at once (AZ-1112 beyond). The store sits behind a `State` interface so 003 can move it into the database later if the deployment needs several collectors.
- **Rationale**: A few kilobytes of slowly changing data do not justify a database dependency before 003 exists (Principle XI), and the collector must start even when the database is down (FR-015, US3 scenario 3).
- **Alternatives considered**: An embedded key-value store (new dependency). The PostgreSQL database (couples startup and enrollment to database availability).

## R-06. Node identity (FR-003, FR-026, edge case "same node ID twice")

- **Decision**:
  - **Agent nodes.** The node ID is decided at enrollment. It is the token's intended node name when one was given (`token create --node edge-1`); otherwise it is the agent's host name, lower-cased and limited to `[a-z0-9-]` (64 characters), with `-2`, `-3`… added when taken.
  - **HEP nodes** are named `<source name>/<hep node id>`, from the configured source and the HEP capture ID.
  - **Same node connected twice.** A second session with the same node ID replaces the first: the old one is closed with AZ-1180, both events are counted, and the node status shows `replaced_sessions`.
- **Rationale**: Readable IDs help operators; a deterministic suffix avoids collisions. Replacing rather than refusing keeps a restarted agent connected when its old TCP connection is still half-open.
- **Alternatives considered**: UUID node IDs (unreadable in the UI). Refusing the second session (a crashed agent would wait for the old connection to time out).

## R-07. HEP input (FR-002, FR-003, FR-027, SC-008)

- **Decision**:
  - **Listeners:** UDP, TCP and TLS, each opened only when `hep.listen.<proto>` is set and at least one source is configured.
  - **Sources:** each `hep.sources[]` entry has a name, `addresses` (CIDRs), optional `node_ids` (allowed HEP capture IDs), and exactly one of `key_env` (the name of an environment variable, read at start), `key_file` (a file at mode 0600, read again on `SIGHUP` so a key can be rotated without a restart) or `no_key: true`.
  - **Packet checks, in order:**
    1. Source address in some source's CIDRs, else `hep_unknown_source`.
    2. HEP v2 only for `no_key` sources, else `hep_v2_needs_no_key`.
    3. The v3 auth key chunk equal to the source key in constant time (`crypto/subtle`), else `hep_wrong_key`.
    4. Capture ID allowed when `node_ids` is set, else `hep_unknown_node_id`.
    5. A non-zero capture timestamp, else `missing_timestamp`.
  - **Payloads:**
    - SIP (type 1) is parsed with `internal/sip` into the same fields the agent sends.
    - SDP bodies are parsed with `internal/sdp` to learn the call's flows.
    - RTCP arrives either as raw binary (decoded with `internal/rtcp`) or as the JSON report form that common HEP senders use for type 5. That JSON is decoded into the same `RtcpReport` by a small strict decoder (bounded size, known fields only).
    - Other HEP types are counted as `hep_unsupported_type`.
  - **TCP framing:** read `HEP3` + 16-bit length per packet, with a maximum of 64 KiB. HEP v2 over TCP is refused.
  - **Logging:** nothing per packet; reasons go to counters, and node status shows the last refusal reason per source.
- **Rationale**: Implements the clarified key policy (required by default, explicit `no_key`). Normalizing HEP into the same item type as agent data means one assembly path.
- **Alternatives considered**: Accepting any key-less v3 packet (spoofable from an allowed address). Opening the listeners by default (inbound surface nobody asked for).

## R-08. Calls, dialogs and close rules (FR-005, FR-011, FR-014, edge cases)

- **Decision**:
  - **Structure.** A call is keyed by Call-ID. Dialogs inside it are keyed by From tag plus To tag; an early dialog without a To tag is attached to its INVITE transaction until a tagged response creates it.
  - **What is tracked:** forks (several To tags), CANCEL, 3xx, 401/407 followed by a new INVITE with a higher CSeq in the same call, re-INVITE, UPDATE, PRACK, BYE, and session timers (`Session-Expires`, refresher).
  - **Final status:** that of the last final response to the initial INVITE, until a 2xx answers it. What another branch of a fork answers later (487 after its CANCEL, for example) is in the messages and does not replace the 2xx. The Reason header of an answered call is that of its BYE: those of branches that failed or were cancelled do not count.
  - **States:** `trying → early → confirmed → terminating → closed`, plus `failed` for final non-2xx responses.
  - **Timers** live in a per-shard deadline heap with 1 s resolution: one entry per active call, moved when its deadline changes and removed when it closes. Defaults:

    | Close condition | Default |
    |---|---|
    | BYE answered, or final failure response | 32 s grace period |
    | No RTP or RTCP after answer | 5 min |
    | Session timer negotiated | Session-Expires + 32 s without a refresh |
    | Any call | 24 h absolute maximum |
    | Unanswered INVITE | 3 min after its last message |

    An agent `DialogClose` record does not close the collector call by itself (other nodes may still see it). It ends that node's flows and is kept as evidence of the close reason.
  - **Partial calls.** An in-dialog request (To tag present) or a response for an unknown Call-ID creates a call with `partial: true`.
  - **Eviction** at the active-call cap (clarified), in this order:
    1. Calls in `trying` (no response beyond 100), oldest first. They are only counted in the per-minute aggregates with outcome `evicted`.
    2. Then calls that progressed without being established (`early`, `failed`, `terminating`, challenged and partial calls), oldest first. They are closed with reason `evicted` and stored.
    3. Established calls (`confirmed`, not partial) are never evicted for a new call. Only lowering `limits.active_calls` evicts them, after every other call; they are stored too.

    A new call that finds only established calls is dropped and counted (`active_calls_cap`; an initial INVITE also in the aggregates with outcome `dropped`). Each shard applies its share of the cap.
  - **Per-call caps:** at 1,000 hops or 1 MiB of raw SIP per call, further messages are counted per method in the call's `overflow` summary and not kept. They still move the call's state, so a BYE beyond the cap ends the call. The raw SIP of every kept copy counts, also the copies of other nodes.
- **Rationale**: Defaults match the agent's (001 clarification) so both sides close the same calls. Eviction protects calls that already progressed, which are the ones an operator investigates during a flood.
- **Alternatives considered**: Closing on the agent's `DialogClose` (wrong when another node still sees the call). LRU eviction regardless of state (a flood would evict established calls).

## R-09. Causal ordering (FR-008, SC-002)

- **Decision**: Hops form a partial order with these edges:
  1. the request before each of its responses (same top Via branch and CSeq);
  2. the INVITE before its CANCEL;
  3. the 2xx before the ACK that acknowledges it (same dialog, CSeq number, method ACK);
  4. the first 2xx establishing a dialog before every later in-dialog request of that dialog;
  5. on one node, hops in that node's capture order (one clock, so its order is true).

  The hop sequence is a topological sort, Kahn's algorithm with a min-heap keyed by corrected time, then node ID, then arrival order. Contradictory edges (possible only with corrupted input) are dropped and counted (`order_conflicts`), and the call carries `order_conflict: true`.
  - **Live calls:** the order is recomputed on change, coalesced to once per second per call.
  - **Closed calls:** computed once at close.
  - **Bound:** at most 1,000 hops, so a full sort costs well under 2 ms.
- **Rationale**: This is Principle I's rule set as edges. Timestamps only break ties between unrelated hops, so any skew below the transit time is harmless, and larger skews cannot invert causally related messages. A property test shuffles arrival orders and asserts identical output.
- **Alternatives considered**: Sorting by corrected timestamp and fixing violations afterwards (order depends on skew size). Vector clocks (the information is not on the wire).

## R-10. Clock correction (FR-009, FR-010, clarified reference)

- **Decision**: The reference is the collector's clock. Corrected time = capture time − node offset.
  - **Measured (agent nodes):** the agent's `ClockStatus.offset` to the collector, sent in batches (001 R-11). Between two measurements the offset is interpolated linearly to follow drift. A jump larger than the step threshold (50 ms) between consecutive values starts a new segment instead of interpolating, and records a `clock_step` event. If the agent reports its clock as not synchronized, the node status shows that, and the offset is still applied.
  - **Estimated (HEP nodes):**
    1. For each message seen both on HEP node H and on a corrected agent node A within the deduplication window, compute d = t_H − t_A(corrected).
    2. Keep d for messages A→H and H→A separately over a 5-minute sliding window (at most 512 samples per pair).
    3. For A→H, d = offset_H + transit, so the smallest d is the closest to the offset; for H→A, d = offset_H − transit, so the largest d is. When both directions have samples, offset_H = (min d(A→H) + max d(H→A)) / 2. This is the minimum-transit estimate with symmetric paths.
    4. With one direction only, offset_H = min d(A→H) or max d(H→A). Transit is then assumed to be zero, so the confidence is lower. The direction comes from the agent node's own address (the address present in most of its captures): a message from it is A→H, to it is H→A.
    5. Confidence in [0, 1] is min(samples, 32) / 32, divided by 1 + spread in milliseconds (the distance between the extreme and the 10th percentile), and halved for one direction.
    6. Only estimates with confidence ≥ 0.3 are applied; otherwise the node is shown as uncorrected.
  - **Events:** an `|offset|` above `clock.offset_threshold` (50 ms) or a change above `clock.step_threshold` (50 ms) records a collector event (AZ-1170, AZ-1171) and updates `collector_node_clock_offset_seconds`. No one is notified (FR-010).
- **Rationale**: The agents already measure against the collector, so the collector clock is the natural reference (clarification). The minimum-transit method is NTP's insight applied passively; it is robust to queuing delay because it uses the minimum.
- **Alternatives considered**: The mean of d (biased by queueing). Regression over time (more state; drift is already handled through the agent nodes).

## R-11. Hop deduplication (FR-007)

- **Decision**:
  - **Key:** Call-ID, CSeq number and method, request method or response status, top Via branch, To tag (so forked responses with the same status are separate hops), and a 64-bit FNV-1a hash of the body.
  - **Window:** an observation whose key matches an existing hop from a different node within `assembly.dedup_window` (2 s, corrected time) is added to that hop. An observation on the same node is a retransmission: a new hop with `retransmission: true`.
  - **Changed messages:** a message changed by a proxy (different Via branch on the second hop) is a different hop by design. That is a hop between nodes, not a duplicate.
- **Rationale**: A message relayed through a proxy gets a new branch; a copy of the same message seen at two capture points keeps all fields identical. Same-node copies are true retransmissions and must stay visible (terminology: Retransmission).
- **Alternatives considered**: Comparing raw bytes (fails on nodes that capture with different encapsulations or truncation). A dedup window in arrival time (fails under batching delay).

## R-12. Live events and live index (FR-018, FR-019, SC-004)

- **Decision**:
  - **Coalescing.** Each shard marks a call "dirty" on change and emits at most one event per dirty call whose last emission is at least 1 s old: as soon as its inbox is drained (a batch fully applied), and every 100 ms for calls whose second has not passed yet. `call started` and `call closed` are always sent at once.
  - **Hub.** Events go to a hub with one bounded ring per subscriber (default 8,192 events; 1,024 before 004, see its R-15). A slow subscriber loses the oldest events and receives a `gap` event with the number lost.
  - **Subscribers** register with a filter and scope predicate supplied by the web layer (005 and 008). The collector evaluates them, so out-of-scope calls never leave the hub.
  - **Live index.** Each shard keeps an index entry per active call with the search filter fields: Call-ID, caller and callee user parts, From and To URIs, node IDs, source and destination addresses, state, start time, partial flag, current hop count. A live query fans out to the shards and merges, limited to 1,000 rows.
- **Rationale**: Emitting when the inbox drains plus 100 ms ticks keep p95 under 2 s from capture: batches flush every 1 s, plus routing, plus at most 1.1 s of coalescing in the worst case, which needs a change to arrive just after its call's last emission. That worst case is for message-added events only; call-started events are immediate. Measured with two real agents (T046), the 250 ms tick first chosen put about one event in ten above 2 s.
- **Alternatives considered**: An event per message (thousands per second under load, for nothing). A global index map (lock contention with ingest).

## R-13. Close, detail block and write queue (FR-016, FR-015, SC-005)

- **Decision**:
  - **Records.** At close the shard hands the call to the closer, which builds:
    1. a `CallSummary` (search fields, timings, close reason, counts, outcome, partial flag, corrections summary);
    2. a `CallDetail` Protobuf (`internal/proto/call/v1`): every hop with every observation, its raw SIP as captured, its corrected time and correction, the flows with their final snapshots, RTCP reports, silence and SSRC history, overflow counts, correlation hints (fingerprints and the summaries for 007).

    The detail is compressed with zstd (level "default"). A dictionary trained on SIP is 003's decision, so the dictionary ID field exists but is 0 in 002.
  - **Hooks.** `Analyzer` (006: measurements and findings) runs in the closer. `Correlator` (007, FR-021) receives call summaries from the shard at three points: when a call starts, when its SDP or flows change (coalesced to at most once per call per second, like live events), and at close. Summaries hold Call-ID, From and To, nodes, start time, SDP media endpoints and fingerprints; 007 adds header values, `Replaces`, trunk, times of answer and end, and the addresses, codec and encryption of each flow ([007 R-01](../007-leg-correlation/research.md#r-01-one-correlation-step-beside-reception-fr-001-fr-009-fr-021)). Both interfaces have defaults that do nothing.
  - **Write queue.**
    - Records go to a queue bounded by encoded bytes (256 MiB); when full, the oldest record is dropped (`write_queue_full`), counted, and an AZ-1161 event is recorded.
    - The writer takes batches of up to 500 records or 1 s, whichever comes first, and calls `CallSink.Write(ctx, batch)`.
    - A failed write is retried with backoff (1 s to 30 s) while records keep queuing. `/readyz` reports not ready while the sink fails or the queue is above 80 %.
    - Exactly-once: each record carries a call UUID (random v4, generated at call creation). The sink contract says writes are idempotent by that UUID, so a retried batch cannot duplicate (SC-005).
  - **Sinks in 002:** `memsink` (keeps records, used by tests and the golden stage) and `slowsink` (wraps a sink and adds configured latency and failures, for benchmarks and failure tests).
- **Rationale**: Idempotency by UUID is the simplest exactly-once with retries. The UUID exists before the first write attempt, so a restart after a partial write is also safe.
- **Alternatives considered**: Sequence numbers per collector (break across restarts). Exactly-once through a two-phase commit (no second resource to coordinate with).

## R-14. Late messages and per-minute aggregates (FR-012, FR-013, FR-017)

- **Decision**:
  - **Late index.** Closed calls stay in a per-shard late index (Call-ID → call UUID and close time) for `assembly.late_window` (5 min), bounded at 200,000 entries in total; beyond that the oldest is evicted.
  - **Late additions.** A message for an indexed call becomes a `LateAddition{call_uuid, observations[]}` record, batched and written through the same queue. Messages after the window, or for evicted entries, are counted as `late_dropped`: an entry stays indexed for twice the window so a message after it is still recognized and counted, and each eviction beyond the bound is counted once.
  - **Aggregates** are keyed by (minute, node, source address, method or call outcome) and kept in memory. Minute m is flushed at m + 1 min + 10 s. A contribution to an already flushed minute (late close, late batch) is written as a correction row with the same key and the delta (insert-only, summed by readers). At most 100,000 keys per minute; beyond that, contributions go to an `other` key and are counted.
  - **Non-INVITE inputs:** agent `NonInviteRow`s and HEP non-INVITE messages feed these aggregates. For HEP, "non-INVITE" means requests outside an INVITE dialog (no To tag of a known INVITE dialog, method other than INVITE, ACK, CANCEL, BYE, PRACK, UPDATE, INFO, REFER) and their responses; in-dialog messages join their call. Full non-INVITE messages are stored only when `non_invite.store_full: true` (default false).
- **Rationale**: Principle V forbids rewriting; addition and correction rows keep every write an insert.
- **Alternatives considered**: Reopening the closed call in memory (unbounded under late floods). Updating aggregate rows (not insert-only).

## R-15. Observability endpoints and collector events (FR-022, FR-023, FR-029, FR-010)

- **Decision**:
  - **HTTP endpoints** on `observe.listen` (default `127.0.0.1:9062`, separate from the UI as 011 FR-015 requires):
    - `/healthz` returns 200 while the process runs;
    - `/readyz` returns 200 when the sink accepts writes, the write queue is below `observe.ready_queue_pct` (80 %) and the agent listener is up, and 503 with a JSON body listing the failing conditions otherwise;
    - `/metrics` serves Prometheus text format with a fixed set of names and low-cardinality labels ([contracts/metrics.md](./contracts/metrics.md)). Per-node gauges are limited to 1,000 nodes; the rest are summed in node `other`.
  - **Collector events** (clock offset, step, write queue overflow, cap reached, duplicate node session) go to a bounded ring of 1,000. They are logged once per type per minute through the rate-limited handler and shown in status and the diag bundle; 009 reads them through an `Events` interface.
  - **Diag bundle:** configuration with secrets replaced by `"<redacted>"`, node status, counters, recent events, build info and runtime stats. Never CA or server keys, tokens, HEP keys or database passwords. A test scans the bundle for known secret values.
- **Rationale**: Prometheus text is a short writer, with no dependency. Binding to localhost keeps the default inbound surface minimal.
- **Alternatives considered**: The Prometheus client library (large dependency tree for a fixed set of metrics).

## R-16. Admin socket and audit (FR-025 token management until 005 and 008)

- **Decision**: A Unix socket at `admin.socket` (default `/run/aztarn/collector.sock`, mode 0660, group `admin.group`, default `aztarn`), with one JSON request per connection, like the agent status socket (001 R-17).
  - **Who can do what** (checked with `SO_PEERCRED`):
    - root and group members: `status` and `diag`;
    - root only: `token.create`, `agent.revoke`, `agent.list`.
  - **CLI commands:**
    - `aztarn collector token create [--node NAME] [--ttl 24h] [--address host:port]` prints the token once.
    - `aztarn collector agent list` and `aztarn collector agent revoke NODE`.
    - `aztarn collector status [--json] [--diag]`.
  - **Audit.** Every token and revocation action is passed to an `AuditSink` with actor (uid and user name), action, target, result and time. In 002 the sink is an append-only file, `state.dir/audit/audit-NNNN.jsonl`:
    - opened with `O_APPEND`, mode 0600, one JSON record per line, `fsync` after each record, never rewritten;
    - each record carries the SHA-256 of the previous line, so a removed or edited record breaks the chain, and `aztarn collector status --diag` reports whether the chain verifies;
    - files rotate at 16 MiB, and at most 16 files are kept. When the limit is reached, admin actions are refused with AZ-1152 instead of deleting audit data (Principle III bounds disk use; Principle IV keeps the log append-only). Since 008 the files are limited by age and size, and the period that is deleted leaves a record of its own (008 R-10).

    The action is refused (AZ-1152) if its audit record cannot be written. 008 imports these files into its audit log and then takes over through the same interface.

  On non-Linux development systems the socket serves tests only (no peer credentials; root-only actions refused).
- **Rationale**: Operators need tokens before the web UI exists. Root-only keeps the power with the host administrator until 008 defines permissions.
- **Alternatives considered**: An HTTP admin API (needs authentication that is 008's). Tokens in the config file (secrets at rest, no single use).

## R-17. Configuration and reload (FR-031)

- **Decision**:
  - **Shared machinery.** The agent's configuration code (struct tags `yaml`, `default`, `reload:"sighup|restart"`, `doc`; environment overrides; validation with key paths; restart-key revert on reload) moves from `internal/agent/config` to `internal/conf`. The prefix and default path become parameters (`AZTARN_AGENT_`, `AZTARN_COLLECTOR_`). The agent keeps its behavior and tests.
  - **Collector config** is `/etc/aztarn/collector.yaml`.
  - **Reloaded on `SIGHUP`:** caps, timeouts, windows, thresholds, HEP sources and keys, log level and the observability threshold. Listen addresses, state dir, shards and TLS names need a restart: they keep their running value and AZ-1142 is logged.
  - Docgen generates `reference/configuration.md` sections for both modes.
- **Rationale**: Principle IX requires identical behavior across binaries' modes; one machinery gives one generated reference.
- **Alternatives considered**: Copying the agent code (two copies drift).

## R-18. Testing strategy (Testing Requirements, SC-001 to SC-008)

- **Decision**:
  - **Golden stage `assembly`.** Replays each case's captures (one pcapng per node, with the `clock_skews` of the case) through the agent pipeline (reusing 001's `goldenstage` to produce batches) and HEP sources, into an in-process collector with `memsink`. It renders `expected/assembly.yaml` (hops, merged duplicates, corrections) with `golden.Ladder`.
  - **New golden cases:** two-node skew 40 ms, three-node skew up to 50 ms, drift, step, forked INVITE, CANCEL race, 401 challenge then new INVITE, late BYE, partial call, retransmissions vs duplicates, HEP-only node with estimated offset.
  - **Property tests:** random permutations of each case's arrival order give identical hop order (SC-002).
  - **Fuzz targets:** HEP stream framer, HEP RTCP JSON decoder, collector-side `Frame` decode and batch decompress (bounded sizes), enrollment request handling, admin socket requests.
  - **Contract tests:** the real 001 agent binary in a network namespace against the collector — enrollment, token reuse (AZ-1011), version selection, ack and resume across a forced reconnection, clock replies, revocation of an open session within 60 s, renewal.
  - **Integration:** HEP UDP, TCP and TLS with key, wrong key, `no_key` v2, unknown source (SC-008); database-down simulation with `slowsink`; agent reconnect storm (100 agents reconnecting at once); graceful stop with queued records.
  - **Benchmarks:**
    - micro: router, assembly per message, order of 1,000 hops, detail encode;
    - system profiles `collector-sustain` (synthetic agents with `internal/synth`, 5,000 concurrent, 50 cps, duration configurable; one hour on reference hardware) and `collector-idle` (RSS after 60 s idle).
    - The bench harness adds `collector_drops_total`, `live_latency_p99` and `collector_idle_rss` to its measurements; their budgets are already defined in `bench/budgets.yaml`.
  - **Memory after a burst:** a test runs 10,000 calls over a collector carrying 2,000 open calls, waits for close, forces GC and checks that the live heap is within 10 % of its pre-burst level within 60 s (SC-003); RSS is logged. The bytes that correlation counts as its own (`collector_correlation_bytes`, about 820 for a closed leg, for `correlation.window`) are taken off, since 007. RSS is not the measure: after a burst the Go runtime keeps the span metadata and partly used spans of the peak (about 10 MB after 10,000 calls, measured), which is not memory the collector holds and is not returned to the system.
- **Rationale**: Exercises each success criterion directly with tools 012 already provides.
- **Alternatives considered**: An external load generator (another runtime; Principle VII).

## R-19. Dependencies and licenses (Principle XII)

- **Decision**: No new module.
  - Already present: `google.golang.org/protobuf` (BSD-3-Clause), `github.com/klauspost/compress` (Apache-2.0 / BSD-3-Clause), `go.yaml.in/yaml/v3` (Apache-2.0 / MIT), `golang.org/x/sys` (BSD-3-Clause).
  - `github.com/jackc/pgx/v5` (MIT) is in `go.mod` for 012's test kit; it is not used by 002 code.
- **Rationale**: Everything else is the standard library.
- **Alternatives considered**: Listed per decision above.

## R-20. Error codes (Principle VIII)

- **Decision**: 002 owns AZ-1100 to AZ-1199 (`internal/errcode` blocks). The collector sends the agent-protocol codes defined by 001 (AZ-1010 to AZ-1022) on the wire, as that contract requires. Its own codes are listed in [contracts/cli.md](./contracts/cli.md#error-codes), with en and es catalog messages.
- **Rationale**: One block per spec is the 012 rule; protocol codes belong to the protocol owner.
- **Alternatives considered**: Duplicating protocol codes in the 002 block (two codes for one condition).
