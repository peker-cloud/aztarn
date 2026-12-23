---

description: "Task list for the capture agent (001)"
---

# Tasks: Capture Agent

**Input**: Design documents from `specs/001-capture-agent/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI and the spec's Testing Requirements make tests mandatory, and they are written before the code they verify. Go tests sit next to the code (`*_test.go`) with suite build tags from 012. Every test function carries `// Requirements: 001/FR-xxx` (012 R-02).

**Organization**: Tasks are grouped by user story so each story can be implemented and tested on its own.

**Upstream dependency**: The 012 foundation pass must be in place: `go.mod`, `Makefile`, `cmd/aztarn`, `internal/{cli,clock,pcapio,netpkt,hep,golden,errcode,testkit}`, `tools/`, message catalogs, `docs/map.yaml`, `bench/`. This feature adds to them and does not recreate them.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: User story the task belongs to (US1–US5)
- Every new source file starts with the SPDX header (`SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors`, `SPDX-License-Identifier: AGPL-3.0-or-later`)
- Every new user-facing string gets an English and a Spanish catalog entry in the 012 message catalogs

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Dependencies, package skeletons and the protocol definition.

- [X] T001 Add `golang.org/x/sys`, `golang.org/x/net`, `google.golang.org/protobuf` and `github.com/klauspost/compress` to `go.mod` with pinned versions, and record their licenses in the license allowlist checked by `make check` (research.md R-19)
- [X] T002 [P] Pin `github.com/bufbuild/buf` and `google.golang.org/protobuf/cmd/protoc-gen-go` in `tools/devtools/go.mod`, and add a `make proto` target that regenerates `internal/proto/agent/v1/*.pb.go` and fails `make check` on drift (Makefile)
- [X] T003 [P] Create package skeletons with SPDX headers and package docs, as listed in the plan's Source Code tree: `internal/capture/{source.go,afpacket,filter}`, `internal/{sip,sdp,stream,rtp,rtcp}`, `internal/agent/{config,pipeline,dialog,flow,summary,batch,transport,enroll,clocksync,instr,hepout,status,privs,metrics,ratelog}`. Add the `//aztarn:parser` marker to `sip`, `sdp`, `stream`, `rtp`, `rtcp`, `capture/filter` and `agent/transport`
- [X] T004 Write `internal/proto/agent/v1/agent.proto` with every message of [contracts/agent-protocol.md](./contracts/agent-protocol.md) (Frame oneof, Hello, HelloAck, ClockProbe, ClockReply, BatchEnvelope, Batch and its parts, Ack, the four instructions, InstructionResult, MediaChunk, EnrollRequest, EnrollOK, RenewRequest, RenewOK, Reject, Ping, Pong). Unknown values are `optional` fields. Generate the Go code with `make proto`
- [X] T005 [P] Register the agent error codes AZ-1001 to AZ-1061 from [contracts/cli.md](./contracts/cli.md) in `internal/errcode/agent.go`, with English and Spanish message keys in the catalogs

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Configuration, metrics, logging, packet sources and the shared parsers that every story needs.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for the foundation (write first, see them fail)

- [X] T006 [P] Configuration tests: defaults, unknown key rejection, `AZTARN_AGENT_*` overrides, every validation rule of [contracts/configuration.md](./contracts/configuration.md), and the `reload` tag on every key, in `internal/agent/config/config_test.go`
- [X] T007 [P] Rate-limited log handler tests (10 per key per minute, summary line with suppressed count, fake clock) in `internal/agent/ratelog/ratelog_test.go`
- [X] T008 [P] Metrics registry tests: fixed names and labels from [contracts/metrics.md](./contracts/metrics.md), no allocation on increment, in `internal/agent/metrics/metrics_test.go`
- [X] T009 [P] pcapng `PacketSource` tests: kernel timestamps preserved, link type reported, in `internal/capture/source_test.go`
- [X] T010 [P] SIP parser tests: start line, header index, compact forms, folded headers, `Content-Length`, the limits from research.md R-05, and field extraction for FR-007 (method or status, Call-ID, From/To URI and tag, CSeq, Via branch, Contact, User-Agent, Reason, Session-Expires, custom headers), in `internal/sip/parser_test.go`
- [X] T011 [P] `FuzzSIP` with seeds pulled from the golden corpus, in `internal/sip/fuzz_test.go`
- [X] T012 [P] SDP parser tests: `c=`, `m=`, `a=rtpmap`, direction attributes, `a=rtcp`, `a=rtcp-mux`, `a=crypto` and `a=fingerprint`, the limits of 16 media sections and 64 attributes, in `internal/sdp/parser_test.go`
- [X] T013 [P] `FuzzSDP` in `internal/sdp/fuzz_test.go`
- [X] T014 [P] RTP header parser tests (version, CC, X, extension length, marker, payload type) in `internal/rtp/header_test.go`, and `FuzzRTPHeader` in `internal/rtp/fuzz_test.go`
- [X] T015 [P] RTCP compound packet tests (SR, RR report blocks, SDES CNAME only, BYE, XR VoIP Metrics block type 7, 1,500-byte bound, SRTCP marked encrypted) in `internal/rtcp/parser_test.go`, and `FuzzRTCP` in `internal/rtcp/fuzz_test.go`

### Implementation

- [X] T016 Implement the configuration structs with `yaml`, `default`, `reload` and `doc` tags for every key of [contracts/configuration.md](./contracts/configuration.md), plus environment overrides and validation, in `internal/agent/config/config.go` and `internal/agent/config/validate.go`
- [X] T017 [P] Implement the rate-limited `slog` handler in `internal/agent/ratelog/ratelog.go`
- [X] T018 [P] Implement the fixed counter and gauge registry, with the metric names and labels of [contracts/metrics.md](./contracts/metrics.md), in `internal/agent/metrics/metrics.go`
- [X] T019 [P] Define the `PacketSource` interface (block iteration, timestamp, link type, release) and the pcapng implementation over `internal/pcapio`, in `internal/capture/source.go` and `internal/capture/pcapng.go`
- [X] T020 [P] Implement the zero-copy SIP parser and header index in `internal/sip/parser.go` and `internal/sip/fields.go`
- [X] T021 [P] Implement the SDP parser, with clock rates from `a=rtpmap` and the RFC 3551 static table, in `internal/sdp/parser.go` and `internal/sdp/static_pt.go`
- [X] T022 [P] Implement the RTP header parser in `internal/rtp/header.go`
- [X] T023 [P] Implement the RTCP parser in `internal/rtcp/parser.go`
- [X] T024 Implement the `aztarn agent` command group (`run`, `enroll`, `status`, `--check-config`) with flags, catalog help strings and the exit codes of [contracts/cli.md](./contracts/cli.md), as stubs that later phases fill in, in `internal/cli/agent.go`. `--check-config` is complete here (exit 0 or 2 with key paths, AZ-1040 and AZ-1041)

**Checkpoint**: Configuration, logging, metrics, packet sources and parsers are ready. User story work can begin.

---

## Phase 3: User Story 1 – See every call on a node with almost no cost (Priority: P1) 🎯 MVP

**Goal**: Every SIP dialog and its per-direction RTP counters reach a collector within the resource budget.

**Independent Test**: Replay golden captures through a test interface on a node running the agent with a stub collector. Every SIP message and per-direction RTP counter received must match the expected values, and CPU and memory are measured against the budget (quickstart sections 1–3).

### Tests for User Story 1 (write first, see them fail)

- [X] T025 [P] [US1] Filter tests: run the generated cBPF in `x/net/bpf.VM` over crafted packets (Ethernet, one VLAN tag, QinQ, no link header, IPv4 with options, IPv6, IPv4 and IPv6 fragments, SIP over UDP, TCP and WebSocket ports, RTP with CSRC and extensions, rtcp-mux, odd-port RTCP, STUN, DTLS, include and exclude rules, full-length set hits and misses). Compare each result with an independent reference function, in `internal/capture/filter/filter_test.go` and `internal/capture/filter/reference_test.go`
- [X] T026 [P] [US1] `FuzzFilterVsReference` in `internal/capture/filter/fuzz_test.go`; add the `//aztarn:parser` line to the package's `doc.go` in the same change
- [X] T027 [P] [US1] RTP stream statistics tests: RFC 3550 A.1 sequence handling with wraparound, probation and restarts, loss never negative, duplicates, out-of-order, maximum burst loss, jitter (RFC 3550 6.4.1) against an independent reference implementation in the test, unknown jitter without a clock rate, SSRC change segments, silence periods, in `internal/rtp/stats_test.go`
- [X] T028 [P] [US1] TCP reassembly and WebSocket tests: split and coalesced messages, out-of-order hold of 8, buffer and stream caps, resync on a start line, TLS records on SIP ports counted as `tls_record` and not parsed, HTTP upgrade skip, masked frames, in `internal/stream/tcp_test.go` and `internal/stream/websocket_test.go`
- [X] T029 [P] [US1] `FuzzTCPReassembly` and `FuzzWebSocket` in `internal/stream/fuzz_test.go`; add the `//aztarn:parser` line to the package's `doc.go` in the same change
- [X] T030 [P] [US1] Dialog lifecycle tests with the fake clock: every transition and close reason of the state machine in [data-model.md](./data-model.md#dialog), the four timeouts with their defaults, eviction of the oldest idle dialog, refusal when none is idle, in `internal/agent/dialog/dialog_test.go`
- [X] T031 [P] [US1] Flow matching tests: offer and answer endpoints, re-INVITE and UPDATE updates by media index without duplicates, port 0 close, hold and resume direction history, NAT match by local port with `sdp_address_mismatch`, candidate promotion and expiry, flow eviction, in `internal/agent/flow/flow_test.go`
- [X] T032 [P] [US1] Fingerprint tests: N hashes over the payload, stable FNV-1a values, `first_seq` and `first_timestamp`, a partial fingerprint when the entry expires, no payload kept after hashing, in `internal/agent/flow/fingerprint_test.go`
- [X] T033 [P] [US1] Non-INVITE summary tests: rows per source, method or class and transport; the 4,096 cap with an `other` row; `full` and `sample` modes; in-dialog requests forwarded whole, in `internal/agent/summary/summary_test.go`
- [X] T034 [P] [US1] Batch builder tests: interval and size triggers, cumulative snapshots, dialog close records, drop records, unknown values left absent, zstd round trip, in `internal/agent/batch/batch_test.go`
- [X] T035 [P] [US1] Clock tests: adjtimex status mapping, best-of-8 offset over the lowest round trip, step detection above 50 ms with a fake clock pair, in `internal/agent/clocksync/clocksync_test.go`
- [X] T036 [P] [US1] Register the golden stages `sip`, `counters`, `rtcp` and `dialogs` and their tests, running the pipeline over each case's pcapng with the fake clock, in `internal/agent/pipeline/golden_test.go` (build tag `golden`)
- [X] T037 [P] [US1] Zero-allocation benchmarks `BenchmarkRTPPath`, `BenchmarkRTCPPath`, `BenchmarkSIPIndex` and `BenchmarkFilterVM`, with `testing.AllocsPerRun == 0` assertions for FR-014, in `internal/agent/pipeline/bench_test.go` and `internal/capture/filter/bench_test.go`
- [X] T038 [US1] Integration test in a network namespace: real AF_PACKET capture of `aztarn replay --iface` traffic, a stub collector receives the expected SIP sequence and counters, live counters arrive within 1.5 s at p95 (SC-006), in `internal/agent/integration_capture_test.go` (build tag `integration`)
- [X] T039 [P] [US1] Interface lifecycle test in a network namespace: delete and recreate the veth under a running reader, which must report `down` with AZ-1002, retry with backoff and resume capture on the new interface index, in `internal/capture/afpacket/lifecycle_linux_test.go` (build tag `integration`)
- [X] T040 [P] [US1] Promiscuous mode test: membership is added only when `capture.promiscuous` is true (FR-004), checked through the interface flags in a namespace, in `internal/capture/afpacket/promisc_linux_test.go` (build tag `integration`)
- [X] T041 [P] [US1] Limits test: `GOMAXPROCS` and the Go soft memory limit match `limits.max_procs` and `limits.memory_soft` after start and after `SIGHUP` (FR-028), in `internal/agent/limits_test.go`

### Golden corpus for User Story 1

- [ ] T042 [US1] Add the golden cases listed in the spec's Testing Requirements with `make golden-add`, using the 012 synthetic generator where no anonymized field capture exists: basic call, cancelled, busy, re-INVITE with hold, codec change, early media, SRTP, TLS duplicated in clear, SIP over TCP split and coalesced, WebSocket SIP, rtcp-mux, NAT mismatch, one-way media, loss bursts, sequence wraparound, SSRC change, calls without BYE. Review each expected file, under `testdata/golden/<case>/`

### Implementation for User Story 1

- [X] T043 [P] [US1] Implement the cBPF generator: link-layer variants, IPv4 and IPv6, fragments, SIP and WebSocket ports, RTP port ranges, STUN and DTLS drop, RTCP detection, RTP header length computation capped by `capture.rtp.max_header_bytes`, and include and exclude rules (research.md R-02), in `internal/capture/filter/filter.go`
- [X] T044 [US1] Implement the full-length set as two balanced port trees with address leaves, the 512 and 128 caps, and re-attach coalescing every 50 ms (research.md R-03; data-model.md Full-length entry.endpoint, Full-length entry.purpose, Full-length entry.owner, Full-length entry.expires_at), in `internal/capture/filter/fulllength.go`
- [X] T045 [US1] Implement the TPACKET_V3 ring reader: socket per interface, ring setup from `capture.ring.*`, `poll` with a 100 ms timeout, block walk with kernel timestamps, block release, `PACKET_STATISTICS` each second, optional promiscuous membership (FR-004), filter attach and replace, and re-opening with backoff when an interface disappears or is recreated (AZ-1002, status `down`), in `internal/capture/afpacket/ring_linux.go` and `internal/capture/afpacket/stats_linux.go`
- [X] T046 [P] [US1] Implement RTP per-direction statistics (data-model.md Media flow.counters, Media flow.ssrc_history) in `internal/rtp/stats.go`
- [X] T047 [P] [US1] Implement TCP reassembly and WebSocket deframing (data-model.md TCP stream.key, TCP stream.next_seq, TCP stream.buffer, TCP stream.held_segments, TCP stream.mode, TCP stream.last_at) in `internal/stream/tcp.go` and `internal/stream/websocket.go`. Count TLS records on SIP ports as `sip_parse_errors{reason="tls_record"}` without parsing them (research.md R-07). Wire IP fragment reassembly through `internal/netpkt` with the `capture.fragment_table` bound
- [X] T048 [US1] Implement the dialog table with slab, free list, Call-ID hash map, timer wheel, close reasons and eviction (data-model.md Dialog.key, Dialog.call_id, Dialog.from_tag, Dialog.to_tag, Dialog.state, Dialog.created_at, Dialog.answered_at, Dialog.last_message_at, Dialog.last_media_at, Dialog.session_expires, Dialog.media, Dialog.close_reason), in `internal/agent/dialog/table.go` and `internal/agent/dialog/timers.go`
- [X] T049 [US1] Implement expected media from SDP offers and answers, with re-INVITE and UPDATE handling (data-model.md Expected media.index, Expected media.offer_endpoint, Expected media.answer_endpoint, Expected media.rtcp_endpoint, Expected media.rtcp_mux, Expected media.payload_types, Expected media.direction, Expected media.secure), in `internal/agent/dialog/media.go`
- [X] T050 [US1] Implement the flow table and candidates: matching by 5-tuple and local port, NAT flag, promotion and expiry, eviction (data-model.md Media flow.key, Media flow.dialog, Media flow.media_index, Media flow.direction, Media flow.sdp_origin, Media flow.sdp_address_mismatch, Media flow.rtcp; Flow candidate.key, Flow candidate.first_at, Flow candidate.last_at, Flow candidate.counters), in `internal/agent/flow/table.go` and `internal/agent/flow/candidates.go`
- [X] T051 [US1] Implement fingerprints that hash in place without copying, and add and remove fingerprint entries in the full-length set (data-model.md Fingerprint.flow, Fingerprint.first_seq, Fingerprint.first_timestamp, Fingerprint.hashes, Fingerprint.complete; Media flow.fingerprint), in `internal/agent/flow/fingerprint.go`
- [X] T052 [P] [US1] Implement the non-INVITE summary table (data-model.md Non-INVITE summary row.source_ip, Non-INVITE summary row.method_or_class, Non-INVITE summary row.transport, Non-INVITE summary row.count, Non-INVITE summary row.first_at, Non-INVITE summary row.last_at) in `internal/agent/summary/summary.go`
- [X] T053 [US1] Implement the pipeline loop that owns all state. It decodes link, IP, UDP and TCP; dispatches to SIP (forward or summarize), SDP and dialogs, RTP and flows, and RTCP; releases blocks; and runs timers once per second. Drop records are kept per reason and kind (data-model.md Drop record.reason, Drop record.kind, Drop record.count, Drop record.window_start, Drop record.window_end). Files: `internal/agent/pipeline/pipeline.go` and `internal/agent/pipeline/decode.go`
- [X] T054 [US1] Implement the batch builder with a reusable arena and a zstd encoder (data-model.md Batch.agent_id, Batch.boot_id, Agent identity.boot_id generated once per process start, Batch.seq, Batch.window_start, Batch.window_end, Batch.sip_messages, Batch.flow_snapshots, Batch.fingerprints, Batch.dialog_closes, Batch.rtcp_reports, Batch.non_invite_summary, Batch.drops, Batch.clock, Batch.metrics), in `internal/agent/batch/builder.go`
- [X] T055 [US1] Implement clock status from adjtimex and step detection (data-model.md Clock status.synchronized, Clock status.estimated_error_us, Clock status.max_error_us, Clock status.kernel_offset_us, Clock status.steps), in `internal/agent/clocksync/status_linux.go` and `internal/agent/clocksync/steps.go`
- [X] T056 [US1] Implement the session client for one collector: TLS 1.3 with ALPN `aztarn-agent/1`, client certificate files from `identity.dir`, length-prefixed frames up to 4 MiB, Hello and HelloAck, Ping and Pong, sending batches in order, and handling `Ack`. Add the bounded queue with drop-oldest (data-model.md Queue entry.seq, Queue entry.encoded, Queue entry.counts, Queue entry.sent). Files: `internal/agent/transport/session.go`, `internal/agent/transport/frame.go`, `internal/agent/transport/queue.go`
- [X] T057 [US1] Implement the clock offset probes over the session, best of 8 every `clock.offset_interval` (data-model.md Clock status.collector_offset_ns, Clock status.round_trip_ns, Clock status.probe_at), in `internal/agent/clocksync/offset.go`
- [X] T058 [US1] Wire `aztarn agent run`. Startup order: load config, kernel check, open sockets, start the pipeline, sender and clock goroutines. Then set `GOMAXPROCS` and the Go soft memory limit from `limits.*`, send self metrics every 60 s, and handle `SIGTERM` with a final flush of up to 2 s. Files: `internal/agent/run.go` and `internal/cli/agent.go`
- [X] T059 [US1] Add the agent reference profile to `bench/profiles/reference.yaml` and the agent harness in `tools/bench`: namespace, collector stub, replay at 100 calls and 10,000 packets/s, and measurement of `agent.cpu`, `agent.rss`, `agent.disk_writes` and `agent.net_per_call` (SC-001), in `tools/bench/agent.go`

**Checkpoint**: User Story 1 works on its own with a pre-provisioned test certificate: golden stages pass, benchmarks meet the budgets, and the stub collector receives correct data.

---

## Phase 4: User Story 2 – Connect securely without opening anything on the host (Priority: P1)

**Goal**: One-time-token enrollment, a locally generated key, outbound mutual TLS only, least privilege, and the closed instruction set.

**Independent Test**: Enroll against a test collector, check the credential file permissions, list sockets and verify none belongs to the agent, then check that revoked and reused tokens are handled (quickstart section 4).

### Tests for User Story 2 (write first, see them fail)

- [X] T060 [P] [US2] Token decoding and enrollment client tests against a stub with the 012 test PKI: valid token, expired (AZ-1010), used (AZ-1011), unknown (AZ-1012), CA pin mismatch (AZ-1014), files written 0600 in a 0700 directory, token errors retried no faster than once a minute, in `internal/agent/enroll/enroll_test.go`, and `FuzzToken` over the token decoder in `internal/agent/enroll/fuzz_test.go`
- [X] T061 [P] [US2] Renewal and revocation tests: renewal at two thirds of the lifetime with a new key, revoked certificate leads to idle with backoff and AZ-1013 logged once per step, in `internal/agent/enroll/renew_test.go` and `internal/agent/transport/reject_test.go`
- [X] T062 [P] [US2] Instruction tests: only the four types exist (the generated oneof checked against the table in [contracts/agent-protocol.md](./contracts/agent-protocol.md)); clamping to local maximums; refusal codes AZ-1031 to AZ-1035; both types disabled by default and refused with AZ-1031 until enabled; duration and byte limits enforced with the fake clock while the collector is unreachable; live forward ends when the connection drops, in `internal/agent/instr/instr_test.go`
- [X] T063 [P] [US2] `FuzzProtocolFrame` over collector-to-agent frames in `internal/agent/transport/fuzz_test.go`; add the `//aztarn:parser` line to the package's `doc.go` in the same change
- [X] T064 [P] [US2] Privilege tests in a user namespace: kernel version check (AZ-1001 below 3.2), capability sets reduced to `CAP_NET_RAW`, `NO_NEW_PRIVS` set, user switch when started as root, in `internal/agent/privs/privs_linux_test.go` (build tag `integration`)
- [X] T065 [US2] Integration test: enroll against a test collector, run, check that `/proc/net/{tcp,tcp6,udp,udp6,raw}` show no listening socket owned by the agent's socket inodes, and run a TCP and UDP connect scan of the namespace addresses that finds no port answered by the agent (SC-003), in `internal/agent/integration_security_test.go` (build tag `integration`)

### Implementation for User Story 2

- [X] T066 [US2] Implement token decoding, key and CSR generation, pinned TLS with ALPN `aztarn-enroll/1`, and credential writes through temp file, fsync and rename (data-model.md Agent identity.node_id, Agent identity.display_name, Agent identity.certificate, Agent identity.ca_certificate, Agent identity.enrollment_state), in `internal/agent/enroll/enroll.go` and `internal/agent/enroll/files.go`
- [X] T067 [US2] Implement certificate renewal and the `rejected` state with backoff (data-model.md Agent identity.enrollment_state), in `internal/agent/enroll/renew.go` and `internal/agent/transport/session.go`
- [X] T068 [US2] Complete `aztarn agent enroll`, and enrollment during `run` when `enrollment.token` is set, in `internal/cli/agent.go` and `internal/agent/run.go`
- [X] T069 [US2] Implement the kernel check, capability reduction, `NO_NEW_PRIVS` and the user switch, run right after the sockets are opened, in `internal/agent/privs/privs_linux.go` and `internal/agent/run.go`
- [X] T070 [US2] Implement instruction handling: validation, clamping, the state machine, full-length entries for matched calls, `CaptureSink` with an in-memory implementation, live forward over `MediaChunk` with its 1 MiB buffer, and `InstructionResult` (data-model.md Instruction.id, Instruction.type, Instruction.target, Instruction.max_duration, Instruction.max_bytes, Instruction.effective_duration, Instruction.effective_bytes, Instruction.state, Instruction.started_at, Instruction.bytes_used, Instruction.packets; Agent identity.instructions_allowed). Files: `internal/agent/instr/instr.go`, `internal/agent/instr/sink.go`, `internal/agent/instr/live.go`
- [X] T071 [US2] Advertise `capabilities{capture, live}` in `Hello` from local configuration, and route instruction frames from the session to the pipeline, in `internal/agent/transport/session.go`

**Checkpoint**: Enrollment, zero inbound sockets, least privilege and the closed instruction set are verified on their own.

---

## Phase 5: User Story 3 – Survive collector outages without hurting the host (Priority: P1)

**Goal**: Bounded in-memory queueing, ordered resend after reconnection, drop-oldest with accurate drop reports, failover across collectors, and no disk writes.

**Independent Test**: Stop the stub collector for less, and then for more, than the queue holds. Data is delivered in the first case and dropped with an accurate counter in the second, and memory stays under the cap (quickstart section 5).

### Tests for User Story 3 (write first, see them fail)

- [X] T072 [P] [US3] Queue tests: the 8 MiB default, drop-oldest with per-kind counts, `queue_full` drop records in the next batch, shrinking on reload, resend from `resume_from_seq` in order, in `internal/agent/transport/queue_test.go`
- [X] T073 [P] [US3] Failover and backoff tests with the fake clock: ordered list, a single active connection, exponential backoff (1 s base, factor 2, 60 s cap, ±20 % jitter) after the whole list fails, probing the first address every 5 minutes and moving back at a batch boundary, in `internal/agent/transport/failover_test.go`
- [X] T074 [P] [US3] Protocol version tests: `Hello` offers the current and the previous version; the agent uses the version chosen in `HelloAck`; `Reject{AZ-1021}` leaves the agent idle with backoff and shows the offered versions in status (FR-020), in `internal/agent/transport/version_test.go`
- [X] T075 [US3] Integration outage tests: a 20 s outage with full ordered delivery; a 10 min outage with drop-oldest, an accurate drop count after reconnection and RSS under the cap; `/proc/<pid>/io` `write_bytes` unchanged (SC-004), in `internal/agent/integration_outage_test.go` (build tag `integration`)

### Implementation for User Story 3

- [X] T076 [US3] Implement the failover list, backoff with jitter, probing back to the first address and status of the active address (`collector.addresses`), in `internal/agent/transport/failover.go`
- [X] T077 [US3] Implement resend from `resume_from_seq` after `HelloAck`, drop accounting into drop records (data-model.md Queue entry.counts, Drop record.reason), and queue resizing on `SIGHUP`, in `internal/agent/transport/queue.go` and `internal/agent/transport/session.go`
- [X] T078 [US3] Implement version negotiation: the offered list from the versions compiled in, the selection from `HelloAck`, and the AZ-1021 idle state with backoff, in `internal/agent/transport/version.go` and `internal/agent/transport/session.go`

**Checkpoint**: Outages are survived within bounds. User Stories 1–3 (all P1) are complete.

---

## Phase 6: User Story 4 – Check the agent's health locally (Priority: P2)

**Goal**: `aztarn agent status`, in human and JSON form, over a permission-restricted Unix socket.

**Independent Test**: Run the status command as root, as a member of the service group and as an unprivileged user. The first two get the status and the third is refused (quickstart section 6).

### Tests for User Story 4 (write first, see them fail)

- [X] T079 [P] [US4] Status server tests: request parsing, one request per connection, 1 s timeout, 4 concurrent connections, the JSON schema of [contracts/cli.md](./contracts/cli.md) with `null` for unknown values and no secrets, in `internal/agent/status/server_test.go`
- [X] T080 [P] [US4] `FuzzStatusRequest` in `internal/agent/status/fuzz_test.go`
- [X] T081 [P] [US4] Diag bundle tests: `{"cmd":"diag"}` returns status, effective configuration, version, kernel and capability information and the last 100 log lines; no secret (enrollment token, HEP passwords, key material) appears in the output, in `internal/agent/status/diag_test.go`
- [X] T082 [P] [US4] Human view tests in English and Spanish (catalog keys, values with their caps, no judgment words) in `internal/agent/status/view_test.go`
- [X] T083 [US4] Integration test with three users: root, a group member, and another user who gets exit code 6 and AZ-1051, in `internal/agent/integration_status_test.go` (build tag `integration`)

### Implementation for User Story 4

- [X] T084 [US4] Implement the status snapshot taken from the pipeline, transport, clock, instructions, HEP outputs and metrics, in `internal/agent/status/snapshot.go`
- [X] T085 [US4] Implement the Unix socket server with mode 0660, group `status.group` and the `SO_PEERCRED` check, in `internal/agent/status/server_linux.go`
- [X] T086 [US4] Implement the client, the human view through the catalogs, `--json`, and exit codes 5 and 6, in `internal/agent/status/client.go`, `internal/agent/status/view.go` and `internal/cli/agent.go`
- [X] T087 [US4] Implement the `diag` request and `aztarn agent status --diag`: configuration with secrets removed, version, kernel and capability information, and the last 100 log lines from a bounded in-memory buffer fed by the rate-limited log handler, in `internal/agent/status/diag.go`, `internal/agent/ratelog/ring.go` and `internal/cli/agent.go`

**Checkpoint**: Local status works for the right users and is refused for everyone else.

---

## Phase 7: User Story 5 – Feed Homer during a migration (Priority: P3)

**Goal**: Optional HEP v3 outputs for SIP and RTCP, isolated from the primary connection.

**Independent Test**: Configure a second HEP destination to a HEP test receiver. SIP and RTCP arrive with correct chunks, and the primary collector still receives the native protocol (quickstart section 7).

### Tests for User Story 5 (write first, see them fail)

- [X] T088 [P] [US5] HEP output tests: chunks for SIP (type 1) and RTCP (type 5), node ID, password, correlation ID; UDP, TCP and TLS; queue drop-oldest; a down destination does not slow the pipeline, in `internal/agent/hepout/hepout_test.go`
- [X] T089 [P] [US5] `FuzzHEPEncodeDecode` round trip in `internal/agent/hepout/fuzz_test.go`
- [X] T090 [US5] Integration test with a HEP decoder stub, with the destination up and then down, while checking that the primary batches are unaffected, in `internal/agent/integration_hep_test.go` (build tag `integration`)

### Implementation for User Story 5

- [X] T091 [US5] Implement HEP destinations with one goroutine, queue and set of counters each, and reconnects for TCP and TLS (data-model.md HEP destination.name, HEP destination.address, HEP destination.transport, HEP destination.node_id, HEP destination.password, HEP destination.queue_bytes, HEP destination.counters), in `internal/agent/hepout/hepout.go`
- [X] T092 [US5] Have the pipeline offer SIP messages and RTCP reports to each destination without blocking, and apply `hep.destinations` changes on `SIGHUP`, in `internal/agent/pipeline/pipeline.go` and `internal/agent/run.go`

**Checkpoint**: All user stories work on their own.

---

## Phase 8: Polish & Cross-Cutting Concerns

**Purpose**: Reload, flood resilience, documentation, references and final gates.

- [X] T093 Tests for `SIGHUP` reload: `sighup` keys apply atomically, changes that affect the filter re-attach it, `restart` keys log AZ-1042, in `internal/agent/reload_test.go`
- [X] T094 Implement `SIGHUP` handling that passes new values to the pipeline between blocks, in `internal/agent/run.go` and `internal/agent/pipeline/reload.go`
- [X] T095 [P] Add the `sip-flood` profile (10,000 SIP requests/s from one source, a SIP responder, runs with and without the agent, p95 INVITE-to-provisional time compared within 5 %, agent CPU at most 2 % of a core) for SC-005, in `bench/profiles/sip-flood.yaml` and `tools/bench/agent_flood.go`
- [X] T096 [P] Add a `make check` rule that rejects `slog` calls in `internal/agent/pipeline`, `internal/rtp`, `internal/rtcp` and `internal/sip` (FR-030), in `tools/check/nolog.go`
- [X] T097 [P] Write `docs/en/overview/agent.md` and `docs/es/overview/agent.md` (the 13 sections of 012 FR-010 have no agent section), covering the pipeline from kernel to collector and including the bounded fingerprint exception
- [X] T098 [P] Write `docs/en/installation/agent.md` and `docs/es/installation/agent.md`
- [X] T099 [P] Write `docs/en/installation/agent-configuration.md` and `docs/es/installation/agent-configuration.md`, linking the generated configuration reference
- [X] T100 [P] Write `docs/en/operations/agent-limits.md` and `docs/es/operations/agent-limits.md` from the bounds summary in data-model.md: each bound, its default and what happens when it is reached
- [X] T101 [P] Write `docs/en/operations/agent-troubleshooting.md` and `docs/es/operations/agent-troubleshooting.md`: no data, drops by reason, clock warnings (AZ-1060, AZ-1061), kernel too old (AZ-1001)
- [X] T102 [P] Write `docs/en/security/agent-hardening.md` and `docs/es/security/agent-hardening.md`, and `docs/en/operations/agent-status.md` and `docs/es/operations/agent-status.md`
- [X] T103 Add the agent pages to `docs/map.yaml`, then run `make docs-gen` and commit the regenerated configuration, metrics and error-code references in `docs/en/reference/` and `docs/es/reference/`
- [ ] T104 Run `make check`, `make test`, `make fuzz` (release gate time for every touched parser) and `make bench` for the `reference` and `sip-flood` profiles; commit the bench report under `bench/reports/` and update `specs/001-capture-agent/quickstart.md` only if a command or an expected value changed
- [X] T105 Run every section of [quickstart.md](./quickstart.md) on a Linux test host and fix any command that does not work as written

---

## Phase 9: Messages after the end of a call (amendment of 2026-12-23)

**Purpose**: FR-032. The comparison of the golden corpus with an independent decoder showed 11 cases without the last messages of the call.

- [X] T106 Tests in `internal/agent/dialog/dialog_test.go`: a finished dialog is recognized until 5 s after its last message and at most 32 s, its close record is sent once and at once, a 2xx opens a rejected or cancelled dialog again, a new INVITE starts another dialog, 1,024 linger at most, and a full table frees them before it refuses or evicts (FR-032)
- [X] T107 Lingering dialogs in `internal/agent/dialog/table.go` and `internal/agent/pipeline/sip.go` (FR-032, R-09)
- [X] T108 Regenerate the 11 golden cases, compare every case with an independent decoder, and leave the review to a person
- [X] T109 [P] Update `docs/en/overview/agent.md` and `docs/en/operations/agent-limits.md` with their Spanish versions
- [ ] T110 Run the gates: all suites, the dialog and pipeline benchmarks without new allocations, and memory of the agent within SC-001. Measured on 2026-12-23 on a virtual machine, not on the reference hardware: all suites pass, and the cost per SIP message and the allocations did not change (967 ns against 989 ns before). Open: SC-001 and SC-005 were not met there, with or without this phase. At the reference load the agent used 5 to 7 % of a core and 30 to 31 MiB resident, of which 21 MiB are pages of the program file and under 10 MiB its own memory (it was about 22 MiB in total before specs 002 and 003 were added to the binary); in the flood it used 12 to 18 % of a core. Measure on the reference hardware and reduce the resident pages of the program file

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: Depends on the 012 foundation pass.
- **Foundational (Phase 2)**: Depends on Setup. Blocks every story.
- **US1 (Phase 3)**: Depends on Foundational. It is the MVP and supplies the session, pipeline and batch that the other stories extend.
- **US2 (Phase 4)**: Depends on Foundational. T067, T070 and T071 extend `transport/session.go` from T056, so finish T056 first.
- **US3 (Phase 5)**: Depends on T056 (session and queue).
- **US4 (Phase 6)**: Depends on Foundational. T084 reads snapshots from components of US1–US3 and US5, and shows only what exists.
- **US5 (Phase 7)**: Depends on T053 (pipeline) for the hook. The HEP encoder comes from 012.
- **Polish (Phase 8)**: After the stories it covers.

### User Story Dependencies

```text
Setup → Foundational → US1 ─┬─> US2 (session extensions)
                            ├─> US3 (queue, failover)
                            ├─> US5 (pipeline hook)
                            └─> US4 (status of everything present)
                                         └─> Polish
```

### Within Each User Story

- Tests first, and they must fail before the implementation.
- Parsers and tables before the pipeline, the pipeline before the batch, the batch before the session.
- Integration and benchmark tasks close each story.

### Parallel Opportunities

- Setup: T002, T003 and T005 together after T001.
- Foundational tests T006–T015 are all [P]. Implementations T017–T023 are [P] once their tests exist.
- US1: tests T025–T037 and T039–T041 are [P]. T043, T046, T047 and T052 are [P]. T048–T051 share the dialog and flow tables, so run them in order.
- After US1: US2, US3 and US5 can proceed in parallel, keeping the `transport/session.go` edits in US2 and US3 sequential.
- Docs T097–T102 are all [P].

---

## Parallel Example: User Story 1

```bash
# Tests first, all in different files:
Task: "Filter tests against the reference function in internal/capture/filter/filter_test.go"
Task: "RTP stream statistics tests in internal/rtp/stats_test.go"
Task: "TCP and WebSocket tests in internal/stream/tcp_test.go and websocket_test.go"
Task: "Dialog lifecycle tests in internal/agent/dialog/dialog_test.go"
Task: "Non-INVITE summary tests in internal/agent/summary/summary_test.go"

# Then independent implementations:
Task: "cBPF generator in internal/capture/filter/filter.go"
Task: "RTP statistics in internal/rtp/stats.go"
Task: "TCP reassembly and WebSocket in internal/stream/"
Task: "Non-INVITE summary table in internal/agent/summary/summary.go"
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Phase 1 Setup, then Phase 2 Foundational.
2. Phase 3 (US1) with a test certificate provisioned by the 012 test PKI.
3. **Stop and validate**: golden stages, zero-allocation benchmarks, the reference profile against the budgets (quickstart sections 1–3).

### Incremental Delivery

1. US1: data flows and budgets are met.
2. US2: enrollment, zero inbound sockets, least privilege, closed instructions. The agent is now deployable (011 can package it).
3. US3: outage behavior and failover.
4. US4: local status.
5. US5: HEP output for migrations.
6. Polish: reload, flood profile, documentation in both languages, references, gates.

---

## Notes

- [P] tasks touch different files and have no dependency on incomplete tasks.
- Each task's tests reference the FR IDs they verify (`// Requirements: 001/FR-xxx`), so `tools/reqcov` reports coverage.
- The quota-limited disk writer for on-demand capture, rotation and retrieval belong to 010. Here `CaptureSink` has only an in-memory implementation.
- The fingerprint and capture exceptions to RTP truncation, and the credential writes, follow constitution 1.0.1 (Principles II and III).
- Commit after each task or logical group, with Conventional Commits messages.
