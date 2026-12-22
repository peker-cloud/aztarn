# Implementation Plan: Collector Ingest and Call Assembly

**Branch**: `002-collector-ingest` | **Date**: 2026-12-22 | **Spec**: [spec.md](./spec.md)

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

The collector is the `collector` mode of the single `aztarn` binary. It has two kinds of input:

- **Agents.** They connect to one TLS 1.3 port that serves both ALPNs of the 001 contract: enrollment (`aztarn-enroll/1`) and sessions (`aztarn-agent/1`).
- **HEP sources.** They send HEP v2 or v3 over UDP, TCP or TLS. Each source is checked against an allowlist and a per-source key, and a source without a key is allowed only when the operator marks it that way.

Every input item is routed by a hash of its Call-ID to one of a fixed number of assembly shards. Each shard is owned by one goroutine, so there are no locks on the call path. The shard key is also the ownership seam kept for a later multi-collector deployment (FR-020).

A shard keeps its active calls: dialogs, forks, hops with their observations per node, flows, RTCP reports and timers. It also:

- merges the same message seen on several nodes into one hop;
- orders hops causally, using timestamps corrected to the collector's clock only to break ties;
- publishes coalesced live events and maintains a live index.

Agent offsets are measured by the agent against the collector. HEP offsets are estimated from messages a HEP source shares with already corrected agent nodes.

When a call closes, the closer builds one summary row and one compressed detail block. 006 and 007 hook into the close step through interfaces that do nothing until those features exist. The records go into a bounded write queue in front of a `CallSink` interface. 002 ships an in-memory sink and a slow-sink simulator; the PostgreSQL and SQLite writers belong to 003.

Per-minute aggregates are kept in memory and flushed once a minute. Enrollment tokens, the internal CA, nodes and revocations are kept in a small file-based state store under `/var/lib/aztarn/collector`.

Until the web UI (005) and permissions (008) exist, a local admin socket serves `aztarn collector status`, `token create` and `agent revoke`.

Self metrics are served in Prometheus text format, with `/healthz`, `/readyz` and a diag bundle on a separate local HTTP address. Research decisions are in [research.md](./research.md) (R-01 to R-20).

## Technical Context

**Language/Version**: Go 1.27 (pinned through `toolchain` in `go.mod`), `CGO_ENABLED=0`. Only the admin socket's `SO_PEERCRED` check is Linux-specific; everything else builds and tests on every OS.

**Primary Dependencies**: no new module.

- Modules already in `go.mod`: `google.golang.org/protobuf` (agent protocol and detail block), `github.com/klauspost/compress/zstd` (batches and detail blocks), `go.yaml.in/yaml/v3` (configuration), `golang.org/x/sys` (peer credentials).
- Standard library for the rest: `crypto/tls`, `crypto/x509`, `crypto/ecdsa`, `net/http`.
- In-repo packages reused:
  - from 001: `internal/proto/agent/v1`, `internal/sip`, `internal/sdp`, `internal/rtcp`, `internal/agent/enroll` (token format);
  - from 012: `internal/hep`, `internal/clock`, `internal/errcode`, `internal/golden`, `internal/replay`, `internal/synth`, `internal/testkit/{pki,netns}`.
- Licenses are unchanged from 001 (R-19).

**Storage**:

- Calls in progress live in memory only (Principle V).
- Closed calls go through the `CallSink` interface; the database writers are 003.
- The state store is files under `state.dir` (default `/var/lib/aztarn/collector`, mode 0700): the CA key and certificate, the collector server certificate, nodes, token hashes and revocations. Each is written atomically (R-05).

**Testing**:

- Kinds of tests: `go test` with the 012 suite tags, a new `assembly` golden stage, property tests for causal ordering, native fuzzing and Go benchmarks.
- System benchmarks: `collector-sustain` and `collector-idle` profiles.
- Integration: tests in a network namespace with the real 001 agent and with `aztarn replay` as an agent or HEP source (R-18).
- Tests carry `// Requirements: 002/FR-xxx`.

**Target Platform**: Linux amd64 and arm64, in a container (011 Docker Compose) or as a native service. The collector needs no capability (Principle IV): its ports are above 1024 by default.

**Project Type**: Subcommands (`aztarn collector run | token | agent | status | --check-config`) of the single CLI binary; a long-running service.

**Performance Goals**:

- **Throughput:** 5,000 concurrent calls and 50 new calls/s for one hour with zero drops on 2 vCPU and 4 GB (SC-001; the full run needs the 003 writer, see Complexity Tracking).
- **Live latency:** live events within 2 s of capture at p95 (SC-004).
- **Memory:** idle under 100 MiB RSS (SC-007). Memory back within 10 % of the pre-burst level within 1 min of the last close after a burst of 10,000 calls (SC-003).
- **Microbenchmarks:**
  - assembly at most 20 µs of CPU per SIP message;
  - zero allocations per item in the shard router;
  - ordering of a 1,000-hop call under 2 ms.

**Constraints**:

- Every map, queue and buffer is bounded with a counter ([data-model.md](./data-model.md#bounds)).
- Logs are rate limited and never written per message.
- Timestamps come from the capture point only.
- No listener is open by default except the agent port and the local observability and admin endpoints. HEP listeners open only when sources are configured.
- The collector runs without capabilities as a dedicated user.
- Shutdown is graceful within 30 s.

**Scale/Scope**:

- Default caps: 20,000 active calls (4× SC-001), 1,000 hops per call, 1 MiB raw SIP per call, 32 flows per call, 256 MiB write queue, 65,536 queued HEP packets, 256 live subscribers, 200,000 recently closed calls indexed for late messages, 100,000 aggregate keys per minute.
- Spec size: 31 functional requirements, 5 user stories, 8 success criteria.
- Shards: 4 by default (`assembly.shards`, at most the number of CPUs).

No item is left as NEEDS CLARIFICATION. The four items settled in the clarification sessions are:

- single collector, R-01;
- HEP key policy, R-07;
- reference clock, R-10;
- evicted dialogs, R-08.

The two open points of the plan draft are settled as proposed:

- the database writer stays in 003 (R-13);
- a local admin CLI covers tokens and revocation until 005 and 008 exist (R-16).

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | Hops keep the capture timestamp from the agent (kernel time) or the HEP header; a HEP packet without one is dropped and counted (FR-027). Ordering is causal first and by corrected time second (R-09). Every corrected hop records its offset and source (measured or estimated, with confidence); uncorrected hops are marked (R-10). Raw SIP is stored byte for byte in the detail block. Unknown values are absent, never 0 (R-13). Calls started before observation are marked partially observed (R-08). | Pass |
| II | Edge Processing / Minimal Footprint | The collector receives the agents' digested batches; it never asks an agent for packets. HEP sources send SIP and RTCP only. | Pass |
| III | Bounded Everything | Every map, queue and window has a cap, an eviction policy and a counter ([data-model.md](./data-model.md#bounds)). Floods evict early dialogs first and count them (R-08). The write queue drops oldest with a counter (FR-015). Live subscribers have bounded rings with gap markers (R-12). | Pass |
| IV | Secure by Design | TLS 1.3 with mutual authentication for agents. Internal CA with an ECDSA P-256 key at mode 0600. One-time tokens stored only as hashes and compared in constant time. Revocation applies at the handshake and within 60 s to open sessions (R-04, R-05). HEP: allowlist always applies, key required by default and compared in constant time; listeners closed until configured (R-07). Every decoder of network input is fuzzed (R-18). The collector runs without capabilities as a dedicated user. The admin socket is checked by `SO_PEERCRED`: status for root and the service group, token and revocation for root only. These actions are written to an append-only, hash-chained audit file in the state store through an `AuditSink`. When the bounded audit storage is full, admin actions are refused rather than deleting records; 008 imports the files later (R-16). Observability endpoints bind to localhost by default (R-15). | Pass |
| V | Write Once, Read Cheap | Calls live in memory until close and are written once: one summary row and one detail block. Late messages are a separate insert-only addition (R-14). Per-minute aggregates are flushed once a minute, with insert-only correction rows for late minutes (R-14). Writes are batched (R-13). | Pass |
| VI | Test-First with Golden Captures | New golden stage `assembly` (012 golden-case contract `expected/assembly.yaml`), multi-node cases with skew, drift and steps. Property tests for ordering. Contract tests against the real 001 agent. Fuzz targets for every new decoder. Benchmarks and system profiles for the budgets (R-18). Tasks will put tests first. | Pass |
| VII | One Language, One Binary | Pure Go, no CGO; `aztarn collector` is a subcommand of the single binary. The detail block schema is Protobuf generated with the existing developer tools. | Pass |
| VIII | English First, Localized Always | Logs, metrics and protocol in English. Errors in the 002 block AZ-1100 to AZ-1199 ([contracts/cli.md](./contracts/cli.md)). CLI output and help go through the en and es catalogs. | Pass |
| IX | Configurable with Safe Defaults | One YAML file with environment overrides, `--check-config` listing every error by key path, `SIGHUP` reload of keys marked `sighup` ([contracts/configuration.md](./contracts/configuration.md)). The configuration machinery of 001 is moved to a shared package so both modes behave the same (R-17). | Pass |
| X | Documentation Is Part of Done | Pages listed under Project Structure in en and es. Configuration, metrics and error references are generated. | Pass |
| XI | Simplicity and Deferred Options | One collector; scale-out deferred behind the shard ownership interface (R-01). File state store instead of a new database dependency (R-05). No new module. Storage writers stay in 003 behind `CallSink`. Correlation (007) and analysis (006) plug in through interfaces with no-op defaults. | Pass |
| XII | Neutral and Independent | No new dependency. Test data uses RFC 5737 addresses and example domains. The HEP sender roles are described generically in docs, except heplify, which the constitution names. SPDX headers on every new file. | Pass |
| XIII | Observable Itself | `/healthz`, `/readyz`, `/metrics` ([contracts/metrics.md](./contracts/metrics.md)), `aztarn collector status [--json] [--diag]`, structured rate-limited logs (reusing the 001 `ratelog` handler), collector events (R-15). | Pass |
| XIV | Measure, Explain, Never Decide | The collector records collector events and metrics; it notifies no one (FR-010, FR-015). Findings are 006's, computed through the close hook. HEP "no key" sources are an explicit operator choice, shown in node status. | Pass |
| XV | Professional Vocabulary | Close reasons, drop reasons, event types and status fields use glossary terms (clock offset correction, retransmission, release cause). No judgment words. | Pass |

**Gate result (pre-research)**: PASS. No exception needed.

**Gate result (post-design)**: PASS. The design adds no runtime, no dependency and no listener beyond those the spec requires. Every bound in the data model has a default and a counter. The only disk writes are the state store (credentials and tokens, the collector's equivalent of the agent's credential files), and the database writes go through 003.

## Project Structure

### Documentation (this feature)

```text
specs/002-collector-ingest/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-20
├── data-model.md        # Phase 1: entities, states, bounds
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── collector-session.md # collector side of the 001 agent protocol: enrollment, sessions, acks, clock, revocation
│   ├── hep-input.md         # HEP listeners, source mapping, key policy, RTCP forms, drop reasons
│   ├── call-sink.md         # CallSink interface, summary row, detail block schema, late additions, aggregates
│   ├── live-events.md       # live event types, coalescing, subscription bounds, live index fields
│   ├── configuration.md     # collector.yaml keys, defaults, reload class, env overrides
│   ├── cli.md               # aztarn collector subcommands, status JSON, exit and error codes
│   └── metrics.md           # self metrics, health and readiness, collector events
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
cmd/aztarn/                          # registers the collector subcommands
internal/
├── cli/collector.go                 # aztarn collector run | token | agent | status | --check-config
├── conf/                            # shared config machinery moved from internal/agent/config (tags, env, validation, reload diff)
├── proto/call/v1/                   # detail.proto + generated Go (detail block schema, shared with 003)
└── collector/
    ├── run.go                       # wiring, startup order, signals, reload, graceful stop
    ├── config/                      # collector config structs (tags for docgen), validation
    ├── state/                       # file state store: CA, server cert, nodes, token hashes, revocations
    ├── pki/                         # internal CA, issuing, renewal, revocation checks
    ├── agentsrv/                    # TLS listener, ALPN routing, enrollment, sessions, acks, clock replies
    ├── hepsrv/                      # HEP UDP/TCP/TLS listeners, source mapping, key check, RTCP JSON
    ├── ingest/                      # normalized input items, Call-ID router to shards, re-extraction of truncated fields
    ├── assembly/                    # shard loop, calls, dialogs, forks, hops, dedup, timers, close rules
    ├── order/                       # causal partial order and tie-break by corrected time
    ├── clockcorr/                   # per-node offsets: measured, estimated (min transit), events
    ├── live/                        # coalescing, hub with bounded subscriber rings, live index
    ├── closer/                      # summary row, detail block, Analyzer/Correlator hooks, late index
    ├── writeq/                      # bounded write queue, batching, CallSink, in-memory and slow sinks
    ├── aggregate/                   # per-minute aggregates and correction rows
    ├── nodes/                       # node registry and status
    ├── admin/                       # Unix admin socket (status, token, revoke), SO_PEERCRED, AuditSink
    ├── observe/                     # /healthz, /readyz, /metrics, diag bundle, collector events
    └── metrics/                     # fixed counter and gauge registry, Prometheus text writer
internal/collector/assembly/goldenstage/   # registers the "assembly" golden stage
testdata/golden/<case>/expected/assembly.yaml
tools/bench/                         # collector-sustain and collector-idle profiles
docs/{en,es}/
├── overview/collector.md            # how assembly, ordering, deduplication and clock correction work
├── installation/collector-configuration.md
├── installation/hep-sources.md      # heplify, PBX HEP modules, SIP proxy trace modules
├── operations/collector-agents.md   # tokens, enrollment, revocation, node status
├── operations/collector-limits.md   # caps, timeouts, windows and what happens when reached
└── operations/collector-troubleshooting.md  # misordered or missing messages, offsets, drops
```

**Structure Decision**: This follows the single-module layout of 012 and 001. Collector-only code is under `internal/collector/`, one package per responsibility, so each can be tested alone.

The configuration machinery that 001 wrote for the agent is moved to `internal/conf`, and the agent and collector configs both build on it. Docgen then generates one reference page per mode without duplicated code.

The detail block schema is a Protobuf in `internal/proto/call/v1` because 003 stores the bytes and 004 reads them. The parsers that 002 reuses (`sip`, `sdp`, `rtcp`, `hep`) are already fuzzed. The new decoders (HEP stream framing, HEP RTCP JSON, collector-side agent frames, admin requests) get fuzz targets and the `//aztarn:parser` marker.

## Complexity Tracking

No constitution violations. One sequencing note, recorded so the gates are honest:

| Item | Why | Smallest change that closes it |
|---|---|---|
| SC-001 and SC-005 measured against the real database only after 003 | The database writers belong to 003 (spec 002 Out of Scope). Until then, `make bench` runs `collector-sustain` against the in-memory sink and a slow-sink simulator that injects the write latency measured by 003's benchmarks, and SC-005 is verified with a sink that records every write. | When 003's PostgreSQL writer lands, the same profile runs with `BENCH_SINK=postgres`; no 002 code changes. The 002 tasks mark the full SC-001 run as blocked on 003, not as done. |
