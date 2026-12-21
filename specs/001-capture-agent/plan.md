# Implementation Plan: Capture Agent

**Branch**: `001-capture-agent` | **Date**: 2026-12-21 | **Spec**: [spec.md](./spec.md)

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

The capture agent is the `agent` mode of the single `aztarn` binary. It reads packets from a `TPACKET_V3` ring on one `AF_PACKET` socket per interface. A classic BPF filter, generated in Go, keeps SIP and RTCP whole and cuts RTP to its header in the kernel. A single pipeline goroutine parses SIP and SDP, follows only the media announced in SDP and measures each RTP stream per direction with the RFC 3550 algorithms. It also parses RTCP and summarizes non-INVITE traffic.

Every second the pipeline builds a Protobuf batch compressed with zstd. Batches go into one 8 MiB in-memory queue and leave over a single outbound mutual-TLS connection to an ordered failover list of collectors. They stay queued until the collector acknowledges them, and the oldest are dropped, and counted, when the queue is full.

Everything has a bound and a drop counter. The agent keeps only `CAP_NET_RAW`, listens on no network socket and accepts four typed instructions: start and stop an on-demand capture, start and stop a live audio forward. Local status is served on a Unix socket. Optional HEP v3 outputs run in isolation from the main connection. Research decisions are in [research.md](./research.md) (R-01 to R-20).

## Technical Context

**Language/Version**: Go 1.27 (current stable, pinned through `toolchain` in `go.mod`, as in 012), `CGO_ENABLED=0`. Linux-only code behind `//go:build linux`; parsers, filter generator, pipeline and golden stages build and test on every OS.

**Primary Dependencies**: `golang.org/x/sys` (AF_PACKET, mmap, poll, adjtimex, capabilities), `golang.org/x/net/bpf` (cBPF assembler and test VM), `google.golang.org/protobuf` (agent protocol), `github.com/klauspost/compress/zstd` (batch compression), `go.yaml.in/yaml/v3` (configuration). Shared in-repo packages from 012: `internal/netpkt`, `internal/pcapio`, `internal/hep`, `internal/clock`, `internal/golden`, `internal/errcode`, `internal/testkit`. All licenses are BSD-3-Clause, MIT or Apache-2.0 (R-19).

**Storage**: None at runtime. Memory only (Principle III). Credential files under `/var/lib/aztarn/agent/` are written at enrollment and renewal only (R-12). The on-demand capture disk writer belongs to 010.

**Testing**: `go test` with the suite tags from 012 (`golden`, `integration`, `security`), native Go fuzzing, Go benchmarks with zero-allocation checks, and `make bench` system profiles in a network namespace (R-20). Tests carry `// Requirements: 001/FR-xxx` annotations.

**Target Platform**: Linux amd64 and arm64, kernel 3.2 or newer, systemd hosts (Asterisk, Kamailio with rtpengine, SBCs, media servers).

**Project Type**: Subcommand (`aztarn agent ...`) of the single CLI binary; long-running daemon under systemd.

**Performance Goals**: 100 concurrent calls (about 10,000 RTP packets/s) at below 1 % of one core on average and below 30 MB resident memory (SC-001). Live counters at the collector within 1.5 s of capture at p95 (SC-006). Packet path at 0 allocations per packet in steady state (FR-014). Under a flood of 10,000 SIP requests/s, the agent stays at or below 2 % of one core (SC-005). Network at or below 4 KiB/s per active call (012 budget `agent.net_per_call`).

**Constraints**: No listening network socket; outbound mutual TLS only. Only `CAP_NET_RAW` after start. No disk writes in normal operation other than credentials at enrollment and renewal (Principle III as amended in 1.0.1). Hard memory limit (Go soft limit 20 MiB plus the unit's `MemoryMax`). `GOMAXPROCS=1` by default. Fixed ring of 4 MiB per interface. Every table, queue and buffer bounded with a counter (FR-010, FR-019; [data-model.md](./data-model.md) lists every bound).

**Scale/Scope**: Defaults of 5,000 active dialogs, 20,000 followed flows, 1,024 flow candidates, 1,024 TCP streams, 4,096 non-INVITE summary rows per batch, 512 full-length endpoints, 8 MiB queue. 31 functional requirements, 5 user stories, 17 golden case families, 11 fuzz targets.

No item is left as NEEDS CLARIFICATION. The three items deferred by the clarification session are settled in research: the candidate buffer bound (R-09), the clock offset interval (R-11) and the fingerprint algorithm (R-03).

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | Each packet keeps its kernel capture timestamp (R-01). Raw SIP is forwarded unchanged (R-05). The agent never corrects timestamps; it reports host clock status and the measured offset to the collector (R-11). Values that are not known (jitter without a clock rate, missing RTCP) are sent as unknown, never as zero (R-06). | Pass |
| II | Edge Processing / Minimal Footprint | The kernel filters packets and cuts RTP to its header (R-02). Only announced flows are followed, and the agent sends counters, never packets. Under pressure it drops and counts: kernel ring drops, queue drop-oldest, table caps. Budgets are enforced by `make bench`. Whole RTP reaches user space only within the two bounded exceptions of constitution 1.0.1: calls under capture or live listening, and the first N packets of a new flow for the 007 fingerprint, hashed in place (R-03). | Pass |
| III | Bounded Everything | Every table, buffer, queue, message size and instruction has a configured cap with a safe default and a counter (data-model.md "Bounds"). The only disk writes are the credential files at enrollment and renewal, which constitution 1.0.1 allows. | Pass |
| IV | Secure by Design | No listening socket (SC-003 test). Outbound TLS 1.3 with mutual authentication. The key is generated locally and the CA is pinned at enrollment (R-12). A closed set of four instructions, with local maximums and local enable switches, both off by default (R-14). Only `CAP_NET_RAW` and `NO_NEW_PRIVS` after start (R-13). Every network parser, and the collector-to-agent frame decoder, has a fuzz target. The status socket is checked by file mode and `SO_PEERCRED` (R-17). | Pass |
| V | Write Once, Read Cheap | Not directly applicable. Batches carry cumulative per-flow snapshots and dialog close records, so the collector can write each call once at close (002). | Pass |
| VI | Test-First with Golden Captures | Golden stages `sip`, `counters`, `rtcp` and `dialogs`. Filter checked against an independent reference in a BPF VM. 11 fuzz targets. Zero-allocation benchmarks. Namespace integration tests (R-20). Tasks will put tests first. | Pass |
| VII | One Language, One Binary | Pure Go, no CGO. `aztarn agent` is a subcommand of the single binary. The cBPF program is generated by Go code, not written in C. Protobuf code is generated with Go developer tools and committed. | Pass |
| VIII | English First, Localized Always | Logs and protocol are in English. Every error has a stable code in the agent block (AZ-1001 to AZ-1099, [contracts/cli.md](./contracts/cli.md)). The `status` output and CLI help go through en and es catalogs. | Pass |
| IX | Configurable with Safe Defaults | One YAML file with an environment override for every key, `--check-config`, and `SIGHUP` reload for keys marked `sighup` (R-16, [contracts/configuration.md](./contracts/configuration.md)). Conservative defaults. The installer (011) detects and generates interfaces and SIP ports (FR-005). | Pass |
| X | Documentation Is Part of Done | Docs pages listed under Project Structure, in en and es. Configuration, metrics and error-code references are generated from code (012 R-13). | Pass |
| XI | Simplicity and Deferred Options | Tier 1 only. eBPF and AF_XDP are not built. A `PacketSource` interface (ring or pcapng) is the seam where tier 2 can plug in later. No gRPC, no gopacket, no tcpdump expression compiler. | Pass |
| XII | Neutral and Independent | Dependencies are BSD-3-Clause, MIT or Apache-2.0 (R-19). Test data uses RFC 5737 addresses and example domains through the 012 anonymizer and generator. SPDX headers on every new file. | Pass |
| XIII | Observable Itself | `aztarn agent status`, self metrics every 60 s ([contracts/metrics.md](./contracts/metrics.md)), structured and rate-limited logs with none on the packet path (R-18). `aztarn agent status --diag` produces the agent's `diag` bundle without secrets ([contracts/cli.md](./contracts/cli.md)). | Pass |
| XIV | Measure, Explain, Never Decide | The agent measures and reports; it produces no findings. Instructions are disabled by default on the agent, run only when enabled locally and sent by the collector on behalf of an authorized user (010). | Pass |
| XV | Professional Vocabulary | Counters, flags and status fields use glossary terms (stream, one-way media, silence period, SDP address mismatch, interarrival jitter). The status view reports values and thresholds, with no judgment words. | Pass |

**Gate result (pre-research)**: PASS. The first draft needed an exception to Principle II for the fingerprint payload. It was resolved by the constitution PATCH 1.0.1 (2026-12-21), which defines the two bounded exceptions and allows credential writes at enrollment and renewal.

**Gate result (post-design)**: PASS. The design adds no new runtime, no listening socket and no disk path. Every bound in the data model has a default and a counter. The Principle II exceptions are limited as 1.0.1 requires: by the full-length set capacity (512 endpoints, 128 for fingerprints), by lifetime (20 packets or 3 s per fingerprint endpoint; instruction limits otherwise), and by selection in the kernel filter.

## Project Structure

### Documentation (this feature)

```text
specs/001-capture-agent/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-20
├── data-model.md        # Phase 1: entities, states, bounds
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── agent-protocol.md    # framing, enrollment, session, batch, instructions (agent ↔ collector)
│   ├── configuration.md     # agent.yaml keys, defaults, reload class, env overrides
│   ├── cli.md               # aztarn agent subcommands, status JSON, exit and error codes
│   └── metrics.md           # self metrics names, types, labels
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
cmd/aztarn/                         # single binary; registers the agent subcommands
internal/
├── cli/agent.go                    # aztarn agent run | enroll | status | --check-config
├── proto/agent/v1/                 # agent.proto + generated Go (shared with 002)
├── capture/
│   ├── source.go                   # PacketSource interface (ring, pcapng); tier 2 seam
│   ├── afpacket/                   # TPACKET_V3 ring, poll, stats, promisc membership (linux)
│   └── filter/                     # cBPF generator, full-length set trees, reference snaplen function
├── sip/                            # zero-copy SIP parser and header index (shared with 002)
├── sdp/                            # SDP parser, media sections, direction attributes
├── stream/                         # TCP reassembly, WebSocket deframing
├── rtp/                            # RTP header parse, per-direction stream statistics (RFC 3550 A.1, 6.4.1)
├── rtcp/                           # SR, RR, SDES CNAME, BYE, XR VoIP metrics
└── agent/
    ├── run.go                      # wiring, startup order, signal handling, shutdown
    ├── config/                     # config structs with yaml/default/reload/doc tags, env overrides, validation
    ├── pipeline/                   # single-owner loop: decode → SIP/SDP → dialogs/flows → RTP/RTCP
    ├── dialog/                     # dialog table, timer wheel, close reasons, expected media
    ├── flow/                       # flow slab, candidates, fingerprints, SSRC history
    ├── summary/                    # non-INVITE summary table
    ├── batch/                      # batch builder, arena, zstd encoder
    ├── transport/                  # TLS session, failover list, queue, acks, backoff
    ├── enroll/                     # key + CSR, pinned TLS enrollment, renewal, credential files
    ├── clocksync/                  # adjtimex status, offset probes, step detection
    ├── instr/                      # instruction validation, limits, CaptureSink, live forward
    ├── hepout/                     # HEP v3 destinations, isolated queues
    ├── status/                     # Unix socket server and client, SO_PEERCRED check
    ├── privs/                      # kernel check, capability drop, user switch (linux)
    ├── metrics/                    # fixed counter and gauge registry
    └── ratelog/                    # rate-limited slog handler
testdata/golden/<case>/expected/{sip,counters,rtcp,dialogs}.yaml   # stages registered by 001
docs/{en,es}/agent/
├── how-it-works.md                 # pipeline from kernel to collector
├── install-and-enroll.md
├── configuration.md                # links to generated reference
├── limits.md                       # each bound, its default and what happens when it is reached
├── troubleshooting.md              # no data, drops, clock warnings, kernel too old
├── hardening.md
└── status-command.md
```

**Structure Decision**: Follows the single-module layout set by 012. Packages that parse network input (`sip`, `sdp`, `stream`, `rtp`, `rtcp`, `capture/filter`) sit directly under `internal/` because the collector (002) and the replayer reuse them; they carry the `//aztarn:parser` marker so `make check` requires a fuzz target. Agent-only behavior is under `internal/agent/`. Linux-specific code is limited to `capture/afpacket`, `agent/privs`, the adjtimex call in `agent/clocksync` and `SO_PEERCRED` in `agent/status`, so everything else is tested on any development OS.

## Complexity Tracking

No constitution violations. The fingerprint exception to Principle II recorded in the first draft of this plan was turned into constitution PATCH 1.0.1 (2026-12-21), which defines it, together with capture and live listening, as a bounded exception selected in the kernel filter. It also allows the credential writes at enrollment and renewal. Nothing remains to justify.
