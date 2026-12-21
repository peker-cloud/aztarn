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
make bench BENCH='RTPPath|RTCPPath|SIPIndex|FilterVM'
```

Expected: `0 allocs/op` on every path (FR-014); ns/op recorded in the report.

## 3. See every call with almost no cost (User Story 1, SC-001, SC-006)

```sh
make bench PROFILE=reference TARGET=agent
```

The harness starts a collector stub and the agent in a network namespace, then replays the synthetic reference mix (100 concurrent calls, about 10,000 RTP packets/s) with `aztarn replay --iface`. Expected in the report: `agent.cpu < 1 %`, `agent.rss < 30 MiB`, `agent.disk_writes = 0`, `agent.net_per_call ≤ 4096 B/s`. Stub-side counters equal the replayed counters, and the p95 delay from capture to stub is at most 1.5 s.

## 4. No inbound surface and enrollment (User Story 2, SC-003)

```sh
make test SUITES=integration RUN='Agent(Enroll|NoListen|Revoked|TokenReuse)'
```

Expected: key and certificate files have mode 0600; the reused token gets AZ-1011; no socket of the agent appears in `/proc/net/{tcp,tcp6,udp,udp6,raw}` as listening; the revoked agent stays idle with backoff and logs AZ-1013.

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

Expected: root and group members get the view described in [contracts/cli.md](./contracts/cli.md); another user gets exit code 6 (AZ-1051).

## 7. HEP output (User Story 5)

```sh
make test SUITES=integration RUN='AgentHEP(Delivery|DestinationDown)'
```

Expected: the HEP decoder stub receives SIP and RTCP with correct chunks; with the destination down, `hep_dropped_total` grows and the primary connection's batches are unaffected.

## 8. SIP flood (SC-005)

```sh
make bench PROFILE=sip-flood TARGET=agent
```

Expected: agent CPU at most 2 % of one core; p95 INVITE-to-provisional time of test calls within 5 % of the run with the agent stopped; non-INVITE traffic appears as summary rows, and `drops`/`non_invite_overflow` are reported.

## 9. Configuration

```sh
aztarn agent --check-config --config testdata/agent/invalid.yaml   # exit 2, key paths listed
aztarn agent --check-config --config testdata/agent/valid.yaml     # exit 0
```

Then send `SIGHUP` with a changed `capture.sip.ports` and confirm in status that the filter was rebuilt; a changed `limits.dialogs` logs AZ-1042.
