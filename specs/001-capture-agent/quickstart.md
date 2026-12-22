# Quickstart: Validating the Capture Agent

**Feature**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md)

How to prove the agent works, scenario by scenario. Commands use the Makefile targets and tools from 012. Addresses are from RFC 5737.

## Prerequisites

- Linux amd64 or arm64, kernel 3.2+ (for the `integration` suite and benchmarks; unit, golden and fuzz suites run on any OS).
- Go toolchain as pinned in `go.mod`; `make doctor` passes.
- Root or user namespaces enabled, for the network-namespace harness (012 R-05).

## 1. Unit, golden and fuzz (any OS)

```sh
make test SUITES=unit,golden RUN='agent|sip|sdp|rtp|rtcp|stream|capture'
make fuzz FUZZ='SIP|SDP|RTPHeader|RTCP|TCPReassembly|WebSocket|HEPEncodeDecode|FilterVsReference|ProtocolFrame|StatusRequest|Token'
```

Expected: every golden case in the spec's Testing Requirements passes the `sip`, `counters`, `rtcp` and `dialogs` stages (SC-002), and no fuzz findings.

## 2. Packet path cost

```sh
BENCH_PKGS='./internal/agent/pipeline ./internal/capture/filter' make bench-micro
```

Expected: `0 allocs/op` for `BenchmarkRTPPath`, `BenchmarkRTCPPath`, `BenchmarkSIPIndex` and `BenchmarkFilterVM` (FR-014); ns/op recorded in the report.

## 3. See every call with almost no cost (User Story 1, SC-001, SC-006)

```sh
unshare -rn make bench-system
```

The harness starts a collector stub and the agent in a network namespace, then replays the synthetic reference mix (100 concurrent calls, about 10,000 RTP packets/s) with `aztarn replay --iface`. Expected in the report: `agent.cpu < 1 %`, `agent.rss < 30 MiB`, `agent.disk_writes = 0`, `agent.net_per_call ≤ 4096 B/s`. Stub-side counters equal the replayed counters, and the p95 delay from capture to stub is at most 1.5 s.

## 4. No inbound surface and enrollment (User Story 2, SC-003)

```sh
make test SUITES=unit,integration RUN='Enroll|NoInboundSockets|RejectedState'
```

Expected: key and certificate files have mode 0600; the reused token gets AZ-1011 (`TestEnrollRefusals`); no socket of the agent appears in `/proc/net/{tcp,tcp6,udp,udp6,raw}` as listening; the revoked agent stays idle with backoff and logs AZ-1013.

Manual check on a test host after enrollment:

```sh
sudo aztarn agent enroll --collector collector.example.com:9060 --token "$TOKEN"
sudo systemctl start aztarn-agent
ss -lntup | grep aztarn          # expected: no output
```

## 5. Collector outages (User Story 3, SC-004)

```sh
make test SUITES=integration RUN='AgentOutage(Short|Long|NoDisk)'
```

Expected: a 20 s outage at reference load delivers every batch in order after reconnection. A 10 min outage drops the oldest batches, the `queue_full` drop count reported after reconnection equals the batches not delivered, RSS stays under the cap, and `write_bytes` in `/proc/<pid>/io` does not change.

## 6. Local status (User Story 4)

```sh
make test SUITES=integration RUN='AgentStatus(Root|Group|Other)'
aztarn agent status
aztarn agent status --json | head -c 400
```

Expected: root and group members get the view described in [contracts/cli.md](./contracts/cli.md); another user gets exit code 6 (AZ-1051). The group member and other user tests switch user, so they need real root; inside `unshare -r` they are skipped with that reason.

## 7. HEP output (User Story 5)

```sh
make test SUITES=integration RUN='AgentHEP(Delivery|DestinationDown)'
```

Expected: the HEP decoder stub receives SIP and RTCP with correct chunks; with the destination down, `hep_dropped_total` grows and the primary connection's batches are unaffected.

## 8. SIP flood (SC-005)

```sh
unshare -rn make bench-system BENCH_PROFILE=sip-flood
```

Expected: the report in `build/bench/` shows `agent.flood_cpu` (agent CPU, at most 2 % of one core) and `agent.flood_latency` (increase of the p95 INVITE-to-100 Trying time over the run without the agent, at most 5 %). Both are measured on the reference hardware class; `AZTARN_BENCH_FLOOD_S` shortens each run for a smoke test. The flood requests appear at the collector as non-INVITE summary rows, not as forwarded messages.

## 9. Configuration

```sh
aztarn agent --check-config --config testdata/agent/invalid.yaml   # exit 2, key paths listed
aztarn agent --check-config --config testdata/agent/valid.yaml     # exit 0
```

Then send `SIGHUP` with a changed `capture.sip.ports`: the log line `configuration reloaded` has `filter_rebuilt` true. A changed `limits.dialogs` logs AZ-1042 with the key and keeps the running value (`aztarn agent status --diag` shows it).
