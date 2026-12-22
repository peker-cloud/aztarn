---

description: "Task list for collector ingest and call assembly (002)"
---

# Tasks: Collector Ingest and Call Assembly

**Input**: Design documents from `specs/002-collector-ingest/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI and the spec's Testing Requirements make tests mandatory, and they are written before the code they verify. Go tests sit next to the code (`*_test.go`) with the 012 suite build tags. Every test function carries `// Requirements: 002/FR-xxx`.

**Organization**: Tasks are grouped by user story so each story can be implemented and tested on its own.

**Upstream dependencies**: 012 (tooling, golden runner, test kits, bench harness) and 001 (agent protocol, `internal/{sip,sdp,rtcp,hep}`, agent binary for contract tests) are in place. The database writers of 003 are not: closed calls go to `memsink` and `slowsink` behind `CallSink` (plan, Complexity Tracking).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: User story the task belongs to (US1–US5)
- Every new source file starts with the SPDX header (`SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors`, `SPDX-License-Identifier: AGPL-3.0-or-later`)
- Every new user-facing string gets an English and a Spanish catalog entry
- Field constraints are cited as `data-model.md` `Entity.field`; the data model is canonical

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Shared configuration machinery, package skeletons, schemas and codes.

- [X] T001 Move the generic configuration machinery (struct tags `yaml`, `default`, `reload`, `doc`; environment overrides; validation with key paths; restart-key revert) from `internal/agent/config` to a new `internal/conf` package, parameterized by environment prefix and default path, and move the rate-limited log handler from `internal/agent/ratelog` to `internal/ratelog`; keep `internal/agent/config` as the agent's structs on top of `internal/conf`, with every existing agent config, reload and logging test passing unchanged (research.md R-17)
- [X] T002 [P] Create package skeletons with SPDX headers and package docs as listed in the plan's Source Code tree: `internal/collector/{config,state,pki,agentsrv,hepsrv,ingest,assembly,order,clockcorr,live,closer,writeq,aggregate,nodes,admin,observe,metrics}`; add the `//aztarn:parser` marker to `agentsrv`, `hepsrv` and `admin` together with their fuzz targets (the `parsers` check requires a Fuzz function in every marked package)
- [X] T003 [P] Write `internal/proto/call/v1/detail.proto` with the schema of [contracts/call-sink.md](./contracts/call-sink.md#detail-block) (CallDetail, Hop, HopKey, Observation, ClockCorrection, Flow; reusing `agent.v1` types), extend `make proto` to generate it, and commit the generated Go
- [X] T004 [P] Register the collector error codes AZ-1101 to AZ-1180 of [contracts/cli.md](./contracts/cli.md#error-codes) in `internal/errcode/collector.go`, with English and Spanish message keys in the catalogs
- [X] T005 [P] Add the `aztarn collector` command tree (`run`, `--check-config`, `status`, `token create`, `agent list`, `agent revoke`) with help texts through the catalogs, each subcommand returning "not implemented" for now, in `internal/cli/collector.go`, registered in `cmd/aztarn/main.go`
- [X] T006 [P] Add `testdata/collector/valid.yaml` and `testdata/collector/invalid.yaml` (one error per validated key class, example domains and RFC 5737 addresses only) for quickstart section 9

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Configuration, input items, shard routing, node registry, state store, events, metrics and the service wiring that every story uses.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for the foundation (write first, see them fail)

- [X] T007 [P] Config tests in `internal/collector/config/config_test.go`: every default of [contracts/configuration.md](./contracts/configuration.md), `AZTARN_COLLECTOR_` overrides, unknown keys refused, ranges (AZ-1141) and cross-checks (AZ-1140: HEP listener without sources, overlapping CIDRs, neither or both of `key_env` and `no_key`), reload class of each key; `--check-config` on both testdata files (exit 0 and exit 2 with key paths) (FR-031)
- [X] T008 [P] Input item tests in `internal/collector/ingest/item_test.go`: an agent `SipMessage` with `truncated_fields` is re-extracted from `raw` with `internal/sip` before routing; extracted values never exceed `data-model.md` `Active call.call_id`; a Call-ID longer than `data-model.md` `Active call.call_id` allows is refused and counted `call_id_too_long`; a message without a capture timestamp is refused with `missing_timestamp` (FR-027, FR-028)
- [X] T009 [P] Router tests and benchmark in `internal/collector/ingest/router_test.go`: the same Call-ID always reaches the same shard, flow-keyed items reach their call's shard through the flow index, the `Owner` interface returns this collector; `BenchmarkRoute` at 0 allocs/op (R-01, FR-020)
- [X] T010 [P] State store tests in `internal/collector/state/state_test.go`: atomic write (temp, fsync, rename) survives an interrupted write, directory mode 0700 and wider modes refused with AZ-1101, round trip of nodes and token records with `data-model.md` `Node.id` and `Enrollment token.node_name` length limits enforced (R-05)
- [X] T011 [P] Node registry tests in `internal/collector/nodes/nodes_test.go`: `data-model.md` `Node.kind`, `Node.auth` and `Node.connection` accept only their enum values; agent drop counters accumulate per boot and reset on a new boot ID; HEP node naming `<source>/<capture id>` (FR-003, FR-026, R-06)
- [X] T012 [P] Collector event and metrics tests in `internal/collector/observe/events_test.go` and `internal/collector/metrics/metrics_test.go`: `data-model.md` `Collector event.type` enum, the ring keeps the last 1,000, one log line per type per minute; Prometheus text output of every metric in [contracts/metrics.md](./contracts/metrics.md) with fixed label values and the 1,000-node `other` fold (FR-022, R-15)

### Implementation

- [X] T013 Implement the collector configuration structs with `doc` tags for docgen, defaults and validation in `internal/collector/config/config.go` and `validate.go` on top of `internal/conf` (depends on T001)
- [X] T014 [P] Implement `ingest.Item` (SIP observation, flow snapshot, RTCP report, dialog close, fingerprint, non-INVITE row) and the re-extraction of truncated fields in `internal/collector/ingest/item.go` (data-model.md "Input item")
- [X] T015 Implement the shard router with bounded inboxes (`data-model.md` Bounds "Shard inbox"), the per-shard flow index and the `Owner` interface in `internal/collector/ingest/router.go` (depends on T014)
- [X] T016 [P] Implement the file state store behind the `State` interface in `internal/collector/state/state.go` (R-05)
- [X] T017 [P] Implement the node registry with the fields of `data-model.md` Node (`Node.id`, `Node.kind`, `Node.auth`, `Node.connection`, `Node.drops`, `Node.replaced_sessions`, `Node.last_refusal`) in `internal/collector/nodes/nodes.go`, with a read-only `Nodes` interface (list and get node status) for the web layer (005) next to `live.Hub` (FR-026)
- [X] T018 [P] Implement the fixed metric registry and Prometheus text writer in `internal/collector/metrics/metrics.go`, including process CPU, resident memory and heap readings (`/proc/self/stat` and `statm` on Linux, runtime stats elsewhere, as the agent's `self_linux.go` does); and the collector event ring with `data-model.md` `Collector event.type` and rate-limited logging through `internal/ratelog` in `internal/collector/observe/events.go` (FR-022)
- [X] T019 Implement the observability HTTP server with `/healthz` and `/metrics` on `observe.listen` in `internal/collector/observe/http.go` (`/readyz` conditions come in US3)
- [X] T020 Implement `internal/collector/run.go`: startup order (config, state dir check, observability, shards, listeners), signal handling (`SIGTERM` stop, `SIGHUP` placeholder), structured JSON logs; wire `aztarn collector run` and `--check-config` in `internal/cli/collector.go`

**Checkpoint**: `aztarn collector run` starts with an empty configuration, serves `/healthz` and `/metrics`, and stops on `SIGTERM`.

---

## Phase 3: User Story 1 – Calls in progress appear live, complete and in order (Priority: P1) 🎯 MVP

**Goal**: Assemble calls from items of several nodes, merge duplicates, order hops causally with clock correction, and publish live events.

**Independent Test**: Golden multi-node captures with known skews produce the reference hop order, merged duplicates and corrections; a live subscriber sees `call_started` within 1 s.

### Tests for User Story 1 (write first, see them fail)

- [X] T021 [P] [US1] Dialog and call tests in `internal/collector/assembly/call_test.go`: forks (several To tags), CANCEL races, 3xx, 401/407 then a new INVITE with higher CSeq, re-INVITE, UPDATE, PRACK, BYE; the state transitions of data-model.md "Active call"; `data-model.md` `Active call.state` enum, `Active call.dialogs` cap; in-dialog messages for an unknown Call-ID create `Active call.partial` calls (FR-005)
- [X] T022 [P] [US1] Deduplication tests in `internal/collector/assembly/dedup_test.go`: the same message on two nodes within the window is one hop with two observations (`data-model.md` `Hop.observations` cap; a ninth observation is counted `observations_cap` and not kept); the same message on one node is a new hop with `Hop.retransmission`; a proxied message with a new Via branch is a separate hop; window boundaries in corrected time (FR-007, R-11)
- [X] T023 [P] [US1] Ordering tests in `internal/collector/order/order_test.go`: each edge of R-09 (response after request, CANCEL after INVITE, ACK after 2xx, in-dialog after establishment, per-node capture order); ties broken by corrected time then node then arrival; contradictory edges counted and `order_conflict` set; `data-model.md` `Hop.seq` starts at 1 and is dense; property test: 1,000 random arrival permutations per case give identical order; `BenchmarkOrder1000` under 2 ms (FR-008, SC-002)
- [X] T024 [P] [US1] Clock correction tests in `internal/collector/clockcorr/clockcorr_test.go`: measured offsets applied as capture − offset with linear interpolation between values and a new segment on a step; estimated offset from both directions and from one direction with halved confidence; `data-model.md` `Clock offset record.source` enum and `Clock offset record.confidence` in [0, 1]; estimates below `clock.min_confidence` leave hops `Hop.uncorrected`; AZ-1170 and AZ-1171 events at the thresholds, with no notification (FR-009, FR-010, R-10)
- [X] T025 [P] [US1] Live hub tests in `internal/collector/live/hub_test.go`: `data-model.md` `Live event.type` enum; `call_started` and `call_closed` immediate, `hop_added` and `counters_updated` at most one per call per second; a slow subscriber gets a `gap` event with the count lost; scope predicates filter in the hub; subscriber cap AZ-1163 (FR-018, R-12)
- [X] T026 [P] [US1] Live index tests in `internal/collector/live/index_test.go`: filter by text, node, address, state and partial; fan-out across shards with the 1,000-row limit and `more`; field names equal to [contracts/live-events.md](./contracts/live-events.md#index-row) (FR-019)
- [X] T027 [P] [US1] Assembly benchmark `BenchmarkAssembleMessage` (at most 20 µs/op) in `internal/collector/assembly/bench_test.go`
- [X] T028 [P] [US1] Flow attachment tests in `internal/collector/assembly/flows_test.go`: flow snapshots from two nodes for the same call attach to the flows announced in SDP (`data-model.md` `Active call.flows`), RTCP reports join by flow key and by Call-ID, a re-INVITE that changes the SDP updates the expected flows, flows of unknown calls are counted (FR-006)
- [X] T029 [P] [US1] Correlation summary tests in `internal/collector/assembly/correlate_test.go`: the `Correlator` receives a summary when a call starts, when its SDP or flows change (at most once per call per second) and at close, with Call-ID, From, To, nodes, start time, media endpoints and fingerprints; the default does nothing (FR-021, research.md R-13)

### Golden corpus for User Story 1

- [X] T030 [US1] Add golden cases with `expected/assembly.yaml` under `testdata/golden/`: two-node skew 40 ms, three-node skew up to 50 ms, drift, step, forked INVITE, CANCEL race, 401 challenge then new INVITE, retransmissions versus duplicates, partial call, HEP-only node with estimated offset; generated with `internal/synth` and the 012 tools, `reviewed: false` (a human reviews them, as for 001 T042)

### Implementation for User Story 1

- [X] T031 [US1] Implement calls, dialogs and hops with the fields and caps of data-model.md (`Active call.call_id`, `Active call.dialogs`, `Active call.hops`, `Active call.raw_bytes`, `Active call.flows`, `Active call.rtcp`, `Active call.overflow`, `Hop.key`, `Hop.observations`) in `internal/collector/assembly/call.go` and `dialog.go`
- [X] T032 [US1] Implement hop deduplication and retransmission marking in `internal/collector/assembly/dedup.go` (R-11)
- [X] T033 [P] [US1] Implement the causal partial order and topological sort in `internal/collector/order/order.go` (R-09)
- [X] T034 [P] [US1] Implement per-node offsets (measured segments, passive estimation with a 5-minute window and 512 samples per pair, events) with `data-model.md` `Clock offset record.source` and `Clock offset record.confidence` in `internal/collector/clockcorr/clockcorr.go` (R-10)
- [X] T035 [US1] Implement the shard loop (inbox, call map, flow and RTP/RTCP attachment to calls by SDP flows, dirty set) in `internal/collector/assembly/shard.go`, wired to the router (depends on T015, T031–T034) (FR-006)
- [X] T036 [US1] Implement the `Correlator` interface with a no-op default and the shard's summary publication (start, coalesced changes, close) in `internal/collector/assembly/correlate.go`; the closer reuses it for the close-time summary (FR-021)
- [X] T037 [US1] Implement the live hub with `data-model.md` `Live event.type`, bounded subscriber rings and scope predicates in `internal/collector/live/hub.go`, and the per-shard live index with fan-out queries in `internal/collector/live/index.go` (R-12)
- [X] T038 [US1] Register the `assembly` golden stage in `internal/collector/assembly/goldenstage/stage.go`: replay each node's capture through the 001 pipeline into batches, apply the case's `clock_skews`, feed an in-process collector, render with `golden.Ladder`; import it in `internal/golden/golden_test.go`
- [X] T039 [US1] In-process tests `TestCollectorLive` and `TestCollectorMultiNode` in `internal/collector/live_e2e_test.go`: batches from two nodes produced by the 001 pipeline (as the golden stage does) are fed to the router at their capture pace with a test subscriber; `call_started` within 1 s of the INVITE batch, p95 capture-to-subscriber delay under 2 s (User Story 1 scenarios 2–3, SC-004). The same check over real agent sessions is part of T046

**Checkpoint**: `make test SUITES=unit,golden RUN='assembly|order|clockcorr|live'` passes; golden cases render the expected ladders.

---

## Phase 4: User Story 5 – Agents enroll, connect and stay trusted (Priority: P1)

**Goal**: The collector side of the 001 protocol: internal CA, tokens, enrollment, sessions with acknowledgment, resume, clock replies, renewal and revocation, plus the admin CLI.

**Independent Test**: The real 001 agent enrolls with a token, connects and is acknowledged; token reuse is refused; a revoked agent is disconnected within 60 s; a reconnection resends without duplicates.

### Tests for User Story 5 (write first, see them fail)

- [X] T040 [P] [US5] PKI tests in `internal/collector/pki/pki_test.go`: CA creation (ECDSA P-256, 10 years), server certificate with `agents.server_names` SANs, agent certificates with `data-model.md` `Agent certificate.serial` random 128-bit and `Agent certificate.not_after` from `agents.cert_validity`, CN = node ID; CSR key types accepted and refused; renewal keeps the node; revoked node refused in verification (FR-001, FR-025, R-04)
- [X] T041 [P] [US5] Token tests in `internal/collector/state/tokens_test.go`: `data-model.md` `Enrollment token.secret_sha256` only (no secret stored), `Enrollment token.expires_at` within 1 min to 30 days, single use, concurrent use succeeds once, constant-time comparison, 1,000 unused tokens then AZ-1112, cleanup after 30 days; the printed token decodes with `internal/agent/enroll` and carries the CA pin (FR-025)
- [X] T042 [P] [US5] Enrollment handler tests in `internal/collector/agentsrv/enroll_test.go`: each outcome of [contracts/collector-session.md](./contracts/collector-session.md#enrollment-aztarn-enroll1) (AZ-1010, AZ-1011, AZ-1012 for unknown and wrong secret alike, AZ-1022 for an invalid CSR), node ID choice and suffixes (`data-model.md` `Node.id`), secret never in logs (FR-025, R-06)
- [X] T043 [P] [US5] Session tests in `internal/collector/agentsrv/session_test.go`: Hello timeout, node ID versus certificate CN, version selection and AZ-1021, `resume_from_seq` per R-03, re-acknowledged duplicates not applied, gaps accepted, `ClockReply` times, Ping/Pong, unknown frames counted, 45 s idle close, frame and decompressed size limits (AZ-1022), second session replaces the first (AZ-1180), revocation sweep closes within 60 s (FR-004, FR-024, FR-025)
- [X] T044 [P] [US5] Fuzz targets `FuzzCollectorFrame` (frame decode plus batch decompress and decode with size bounds) in `internal/collector/agentsrv/fuzz_test.go` and `FuzzEnrollRequest` in `internal/collector/agentsrv/enroll_fuzz_test.go`
- [X] T045 [P] [US5] Admin socket tests in `internal/collector/admin/admin_test.go`: `status` and `diag` for root and `admin.group`, `token.create`, `agent.list` and `agent.revoke` for root only (AZ-1151 otherwise), one request per connection, 64 KiB request limit, every token and revocation action written to the append-only audit file with the fields of `data-model.md` Audit record (`Audit record.actor`, `Audit record.action`, `Audit record.target`, `Audit record.result`, `Audit record.prev_sha256`): opened with `O_APPEND` and mode 0600, never rewritten, hash chain verified, a removed or edited line detected, rotation at 16 MiB, actions refused with AZ-1152 when the record cannot be written or 16 files exist; `FuzzAdminRequest` (R-16, Principle IV)
- [X] T046 [US5] Contract tests with the real 001 agent binary in `internal/collector/integration_agent_test.go` (build tag `integration`, network namespace): enroll, token reuse AZ-1011, connect and acknowledge, forced reconnection without duplicates, clock offset reported and applied as measured, revocation of an open session within 60 s, renewal (User Story 5 scenarios 1–5); with two real agents replaying one call, a test subscriber sees `call_started` within 1 s and a p95 capture-to-subscriber delay under 2 s (SC-004 end to end)

### Implementation for User Story 5

- [X] T047 [US5] Implement the internal CA, issuing, renewal and revocation checks in `internal/collector/pki/pki.go` (R-04)
- [X] T048 [US5] Implement token records and node persistence (`data-model.md` `Enrollment token.id`, `Enrollment token.secret_sha256`, `Enrollment token.expires_at`, `Enrollment token.node_name`, `Enrollment token.created_by`, `Enrollment token.used_at`; `Node.cert`, `Node.revoked`, `Node.boot_id`, `Node.last_applied_seq`) in `internal/collector/state/tokens.go` and `nodes.go`
- [X] T049 [US5] Implement the TLS listener with ALPN routing, handshake timeout and connection cap in `internal/collector/agentsrv/listener.go`
- [X] T050 [US5] Implement the enrollment handler in `internal/collector/agentsrv/enroll.go` per [contracts/collector-session.md](./contracts/collector-session.md)
- [X] T051 [US5] Implement the session: Hello, HelloAck, clock replies, batch decode and routing with acknowledgment after routing (R-02), dedup and resume (R-03), drop records, clock status (`data-model.md` `Node.host_clock`, unknown fields absent) and metrics into the node registry, renewal, Ping, revocation sweep, in `internal/collector/agentsrv/session.go`
- [X] T052 [US5] Implement the admin socket server with `SO_PEERCRED` checks (Linux; tests only elsewhere) in `internal/collector/admin/server.go`, and the `AuditSink` interface with the append-only, hash-chained file implementation of `data-model.md` Audit record (`Audit record.actor`, `Audit record.action`, `Audit record.target`, `Audit record.result`, `Audit record.prev_sha256`) under `state.dir/audit/` (research.md R-16) in `internal/collector/admin/audit.go`; chain verification reported by `status --diag`
- [X] T053 [US5] Implement `aztarn collector token create`, `agent list`, `agent revoke` and `status` (view and `--json` per [contracts/cli.md](./contracts/cli.md)) in `internal/cli/collector.go`, with exit codes 0, 5, 6, 7, 8, 9

**Checkpoint**: The real agent enrolls and streams to the collector; quickstart section 7 passes.

---

## Phase 5: User Story 2 – Ingest from heplify, PBXs and SIP proxies without an agent (Priority: P1)

**Goal**: HEP v2 and v3 over UDP, TCP and TLS with allowlist, key policy, source mapping and both RTCP forms, merged into the same calls as agent data.

**Independent Test**: Keyed sources over each transport join calls; wrong key, unknown source and keyed v2 are refused and counted; a `no_key` v2 source is accepted and shown as unauthenticated; no HEP port is open without sources.

### Tests for User Story 2 (write first, see them fail)

- [X] T054 [P] [US2] Packet check tests in `internal/collector/hepsrv/check_test.go`: each check of [contracts/hep-input.md](./contracts/hep-input.md#packet-checks-in-order) in order with its counter reason, constant-time key comparison, `no_key` sources with `data-model.md` `Node.auth` = `none` (FR-002, FR-003, FR-027)
- [X] T055 [P] [US2] Stream framing tests and `FuzzHEPStream` in `internal/collector/hepsrv/stream_test.go`: `HEP3` magic, length ≤ 64 KiB, malformed streams closed, idle close after 5 minutes, 256 connection cap
- [X] T056 [P] [US2] RTCP JSON decoder tests and `FuzzHEPRTCPJSON` in `internal/collector/hepsrv/rtcpjson_test.go`: known fields mapped to the RTCP report, unknown fields ignored, wrong types and sizes above 16 KiB refused (`hep_rtcp_malformed`); binary RTCP through `internal/rtcp`
- [X] T057 [P] [US2] Normalization tests in `internal/collector/hepsrv/normalize_test.go`: HEP SIP becomes the same `ingest.Item` as agent SIP for the same message, with SDP flows; RTCP joins by correlation ID or flow key
- [X] T058 [US2] Integration test `TestCollectorHEP` in `internal/collector/integration_hep_test.go` (build tag `integration`): UDP, TCP and TLS with key, wrong key, unknown source, keyed v2, `no_key` v2, no listener without sources (`ss -lntu`), and a HEP node whose offset is estimated against an agent node and shown as estimated with confidence (User Story 2 scenarios 1–5, SC-008)

### Implementation for User Story 2

- [X] T059 [US2] Implement source configuration loading (CIDRs, capture IDs, keys from `key_env` or `key_file`, resolved by `config.ResolveKeys`) with reload support in `internal/collector/hepsrv/sources.go`
- [X] T060 [US2] Implement the packet checks in `internal/collector/hepsrv/check.go` (R-07)
- [X] T061 [P] [US2] Implement the TCP/TLS stream framer in `internal/collector/hepsrv/stream.go` and the RTCP JSON decoder in `internal/collector/hepsrv/rtcpjson.go`
- [X] T062 [US2] Implement the UDP, TCP and TLS listeners (opened only when configured with sources), the bounded UDP queue (`data-model.md` Bounds "HEP UDP queue") and normalization into `ingest.Item` in `internal/collector/hepsrv/listen.go` and `normalize.go`, wired in `internal/collector/run.go`

**Checkpoint**: Quickstart section 4 passes.

---

## Phase 6: User Story 3 – Calls are written once when they end and memory is released (Priority: P1)

**Goal**: Close rules, summary and detail records, the bounded write queue with an idempotent sink, late additions, per-minute aggregates, readiness and graceful stop.

**Independent Test**: 10,000 synthetic calls are each written once, memory returns to baseline within a minute, aggregates match the calls; with the sink down the queue drops oldest and `/readyz` reports not ready.

### Tests for User Story 3 (write first, see them fail)

- [X] T063 [P] [US3] Close rule tests in `internal/collector/assembly/close_test.go`: each close reason of data-model.md "Active call" with the defaults of [contracts/configuration.md](./contracts/configuration.md) (grace 32 s, no media 5 min, Session-Expires + 32 s, 24 h, unanswered 3 min) on a fake clock; an agent `DialogClose` alone does not close the call (FR-011, R-08)
- [X] T064 [P] [US3] Closer tests in `internal/collector/closer/closer_test.go`: summary fields of data-model.md "Closed call record"; the detail block decodes to the schema of [contracts/call-sink.md](./contracts/call-sink.md#detail-block) with `raw` byte-identical to the input and unknown values absent; the `Analyzer` hook and the close-time `Correlator` summary called once per call with no-op defaults (FR-016, FR-021)
- [X] T065 [P] [US3] Write queue tests in `internal/collector/writeq/writeq_test.go`: batches of at most 500 records or 1 s, retries with backoff, drop oldest at `writeq.max_bytes` with `write_queue_full` and AZ-1161, exactly one write per call UUID through retries (recording sink) (FR-015, SC-005)
- [X] T066 [P] [US3] Late message tests in `internal/collector/closer/late_test.go`: messages within `assembly.late_window` become `LateAddition` records without touching the stored call; later messages and evicted late-index entries counted as `late_dropped` (FR-012, R-14)
- [X] T067 [P] [US3] Aggregate tests in `internal/collector/aggregate/aggregate_test.go`: `data-model.md` `Per-minute aggregate.kind` enum and `Per-minute aggregate.name` length; minute m flushed at m + 1 min + 10 s; late contributions as correction rows; agent `NonInviteRow`s and HEP non-INVITE messages counted per minute, node, source and method, while HEP in-dialog requests (BYE, ACK, UPDATE…) and their responses join their call and are not counted here; the key cap folds into `other` (FR-013, FR-017)
- [X] T068 [P] [US3] Readiness and stop tests in `internal/collector/observe/ready_test.go` and `internal/collector/close_test.go`: `/readyz` 503 with the failing conditions when the sink fails or the queue is above the threshold; graceful stop closes active calls with `collector_shutdown`, drains within `shutdown.timeout` and counts the rest (FR-023, FR-030)
- [X] T069 [US3] Integration tests `TestCollectorClose`, `TestCollectorSinkDown`, `TestCollectorBurst` (10,000 calls, RSS within 10 % of baseline within 60 s of the last close) and `TestCollectorStop` in `internal/collector/integration_close_test.go` (build tag `integration`) (SC-003, SC-005)

### Implementation for User Story 3

- [X] T070 [US3] Implement the per-shard timers (deadline heap) and close rules with close reasons in `internal/collector/assembly/timers.go` and `close.go`
- [X] T071 [US3] Implement the closer (summary, detail encoding with zstd, `Analyzer` and `Correlator` interfaces with no-op defaults, per-shard late index) in `internal/collector/closer/closer.go` and `late.go`
- [X] T072 [US3] Implement the bounded write queue and writer with batching, retries and drop-oldest, the `CallSink` interface, `memsink` and `slowsink` in `internal/collector/writeq/`
- [X] T073 [P] [US3] Implement per-minute aggregates with `data-model.md` `Per-minute aggregate.kind` and `Per-minute aggregate.name`, flush timing and correction rows in `internal/collector/aggregate/aggregate.go`
- [X] T074 [US3] Implement `/readyz` conditions and the graceful stop sequence in `internal/collector/observe/http.go` and `internal/collector/run.go`

**Checkpoint**: Quickstart section 5 passes.

---

## Phase 7: User Story 4 – Stay stable under floods (Priority: P2)

**Goal**: Bounded behavior under floods: eviction order, per-call caps, agent backpressure and HEP queue drops, with live and search latency kept.

**Independent Test**: An INVITE flood 10× above the active-call cap keeps memory under the limit, keeps established calls, counts evicted early dialogs only in aggregates and keeps live events within 2 s.

### Tests for User Story 4 (write first, see them fail)

- [X] T075 [P] [US4] Eviction tests in `internal/collector/assembly/evict_test.go`: `trying` calls evicted first and only counted in aggregates with outcome `evicted`; then `early` or later calls closed with reason `evicted` and stored; a new INVITE with nothing evictable dropped as `active_calls_cap`; AZ-1162 event; lowering `limits.active_calls` on reload evicts in the same order (FR-014, R-08)
- [X] T076 [P] [US4] Per-call cap tests in `internal/collector/assembly/caps_test.go`: `data-model.md` `Active call.hops`, `Active call.raw_bytes`, `Active call.flows`, `Active call.rtcp` and `Active call.dialogs` caps count into `Active call.overflow` or their drop reason (FR-014)
- [X] T077 [P] [US4] Backpressure tests in `internal/collector/agentsrv/backpressure_test.go`: a full shard inbox makes the session wait; after 5 s the session closes with AZ-1020 and the agent keeps its queue; HEP UDP drops with `hep_queue_full` (R-02)
- [X] T078 [US4] Integration test `TestCollectorFlood` in `internal/collector/integration_flood_test.go` (build tag `integration`): flood 10× the cap from a replayed source while two calls are established; memory under the limit, established calls kept, live events within 2 s (SC-006; search latency is verified with 004)

### Implementation for User Story 4

- [X] T079 [US4] Implement the eviction policy and the per-call caps in `internal/collector/assembly/evict.go` and `call.go`
- [X] T080 [US4] Implement session backpressure with the 5 s limit and AZ-1020 in `internal/collector/agentsrv/session.go`

**Checkpoint**: Quickstart section 6 passes.

---

## Phase 8: Polish & Cross-Cutting Concerns

**Purpose**: Reload, diag bundle, benchmarks, documentation and the release gates.

- [X] T081 [P] Reload tests and implementation: `SIGHUP` applies `sighup` keys (caps, timeouts, windows, thresholds, HEP sources and keys, log level) without dropping calls; `restart` keys keep their running value with AZ-1142, in `internal/collector/reload.go` and `reload_test.go` (FR-031)
- [X] T082 [P] Diag bundle tests and implementation in `internal/collector/observe/diag.go` and `diag_test.go`: configuration with secrets replaced by `"<redacted>"`, node status, counters, recent events, build and runtime info; a test scans the bundle for the CA key, tokens, HEP keys and database passwords (FR-029)
- [X] T083 [P] Add the `collector-sustain` (synthetic agents with `internal/synth`, 5,000 concurrent calls, 50 new calls/s, duration configurable, `memsink` with `slowsink` latency; `BENCH_SINK=postgres` reserved for 003) and `collector-idle` system profiles in `tools/bench/collector_linux.go`, `bench/profiles/collector-sustain.yaml` and `bench/profiles/collector-idle.yaml`, measuring `collector_drops_total`, `live_latency_p99` and `collector_idle_rss` (SC-001, SC-004, SC-007; the budget checks p99, stricter than SC-004's p95)
- [X] T084 [P] Write `docs/en/overview/collector.md` and `docs/es/overview/collector.md`: how assembly, ordering, deduplication and clock correction work, with examples
- [X] T085 [P] Write `docs/en/installation/collector-configuration.md` and `docs/es/installation/collector-configuration.md`, and `docs/en/installation/hep-sources.md` and `docs/es/installation/hep-sources.md` (heplify, PBX HEP modules, SIP proxy trace modules, key and `no_key`)
- [X] T086 [P] Write `docs/en/operations/collector-agents.md` and `docs/es/operations/collector-agents.md` (tokens, enrollment, revocation, node status), `docs/en/operations/collector-limits.md` and `docs/es/operations/collector-limits.md` (every bound of data-model.md "Bounds"), and `docs/en/operations/collector-troubleshooting.md` and `docs/es/operations/collector-troubleshooting.md` (misordered or missing messages, offsets, drops)
- [X] T087 Add the new pages to `docs/map.yaml`, record the Spanish hashes with `go run ./tools/check translated <page>`, extend docgen for the collector configuration, metrics and error codes, run `go run ./tools/docgen`, and fix every docs check finding
- [X] T088 Run the gates: `gofumpt`, `go vet ./...` (also with `GOOS=linux` and the `integration` tag), `make test` with the golden suite, `make fuzz` for the new targets at the release time, `make check`, and `make bench` for the collector micro benchmarks and the two profiles; record the results; mark the full SC-001 one-hour run with the database as blocked on 003 rather than done
- [X] T089 Run [quickstart.md](./quickstart.md) sections 1–9 on Linux and fix every command that does not work as written

**Results (2026-12-22, development machine: 8 cores, Linux 6.18 under WSL2, not the reference hardware)**

| Check | Result |
|---|---|
| `collector-sustain`, 60 s window (default 600 s) | 0 drops, at least 5,323 active calls, p99 live delay 1,001 ms (p95 450 ms), 18 % of one core, 251 MiB peak |
| `collector-idle` | 15.4 MiB resident after 60 s |
| Micro benchmarks | `BenchmarkAssembleMessage` 2.8 µs/op, `BenchmarkOrder1000` 0.34 ms/op, `BenchmarkRoute` 117 ns/op |
| Fuzzing, 60 s per target | `HEPStream`, `HEPRTCPJSON`, `CollectorFrame`, `EnrollRequest`, `AdminRequest`: no findings |

**Still open, outside this feature's tasks:**

- SC-001's one-hour run with the database is blocked on 003, and the budgets still have to be measured on the reference hardware.
- `non_invite.store_full` is accepted but has no effect: the call sink has no record for a non-INVITE message until 003 defines one (the optional part of FR-013).
- The golden cases wait for their human review.

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies. T001 must finish before T013.
- **Foundational (Phase 2)**: Depends on Setup; blocks every story.
- **User Story 1 (Phase 3)**: Depends on Foundational. The golden stage and T039 feed batches in process, so US1 does not need US5.
- **User Story 5 (Phase 4)**: Depends on Foundational. T046 uses real sessions, so it runs after T051; it also repeats US1's live latency check end to end.
- **User Story 2 (Phase 5)**: Depends on Foundational and on US1's shard loop (T035) to join calls; the estimated-offset part of T058 needs US5 sessions.
- **User Story 3 (Phase 6)**: Depends on US1 (calls to close).
- **User Story 4 (Phase 7)**: Depends on US1 and US3 (eviction stores calls), and on US5 for backpressure.
- **Polish (Phase 8)**: After the stories it documents and measures.

### User Story Dependencies

- US1 is the MVP and stands alone with the golden stage and in-process feeding.
- US5 is independent of US1 for enrollment and sessions; its contract test checks that batches are applied, which needs US1.
- US2 and US3 can proceed in parallel after US1.
- US4 comes last among the stories.

### Within Each User Story

- Tests first, and they must fail before the implementation.
- Data structures before the loops that use them; handlers before wiring; wiring before integration tests.

### Parallel Opportunities

- Setup: T002–T006 in parallel after T001 starts.
- Foundational tests T007–T012 in parallel; implementation T014, T016, T017, T018 in parallel.
- US1 tests T021–T029 in parallel; T033 and T034 in parallel.
- US5 tests T040–T045 in parallel.
- US2 tests T054–T057 in parallel; T061 in parallel with T059–T060.
- US3 tests T063–T068 in parallel; T073 in parallel with T070–T072.
- Polish T081–T086 in parallel.

## Parallel Example: User Story 1

```text
Task: "Dialog and call tests in internal/collector/assembly/call_test.go"
Task: "Deduplication tests in internal/collector/assembly/dedup_test.go"
Task: "Ordering tests in internal/collector/order/order_test.go"
Task: "Clock correction tests in internal/collector/clockcorr/clockcorr_test.go"
Task: "Live hub tests in internal/collector/live/hub_test.go"
Task: "Live index tests in internal/collector/live/index_test.go"

Then, in parallel:
Task: "Implement the causal partial order in internal/collector/order/order.go"
Task: "Implement per-node offsets in internal/collector/clockcorr/clockcorr.go"
```

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Phase 1 and Phase 2.
2. Phase 3: assembly, ordering, clock correction and live events, proven by the golden stage.
3. Stop and validate: multi-node golden cases render the reference ladders.

### Incremental Delivery

1. US1: calls assembled and ordered in memory, live.
2. US5: real agents enroll and stream.
3. US2: HEP sources join the same calls.
4. US3: calls are written once and memory is released.
5. US4: floods stay bounded.
6. Polish: reload, diag, benchmarks, docs, gates.

## Notes

- [P] tasks touch different files and do not depend on incomplete tasks.
- Commit after each phase; the maintainer commits.
- The golden cases added in T030 need a human review (`reviewed: true`) before they count; this is not set by tooling.
- SC-001 with the real database and SC-006's search latency are verified when 003 and 004 land; 002 marks them as blocked, not done.
