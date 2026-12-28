# Quickstart: Validating the Collector

**Feature**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md)

How to prove the collector works, scenario by scenario. Commands use the Makefile targets and tools from 012 and 001. Addresses are from RFC 5737; names use example domains.

## Prerequisites

- Linux amd64 or arm64 for the `integration` suite and system benchmarks. Unit, golden and fuzz suites run on any OS.
- Go toolchain as pinned in `go.mod`; `make doctor` passes.
- Root or user namespaces enabled, for the network-namespace harness (012 R-05).

## 1. Unit, golden and fuzz (any OS)

```sh
make test SUITES=unit,golden
make fuzz FUZZ='HEPStream|HEPRTCPJSON|CollectorFrame|EnrollRequest|AdminRequest'
```

Expected:

- Every multi-node golden case passes the `assembly` stage: hops, merged duplicates, corrections (SC-002).
- The ordering property test passes for every case.
- The fuzz run reports no findings.

## 2. Assembly cost

```sh
BENCH_PKGS='./internal/collector/ingest ./internal/collector/assembly ./internal/collector/order' make bench-micro
```

Expected:

- `0 allocs/op` for `BenchmarkRoute`;
- at most 20 µs/op for `BenchmarkAssembleMessage`;
- under 2 ms/op for `BenchmarkOrder1000`.

## 3. Calls live and in order (User Story 1, SC-002, SC-004)

```sh
make test SUITES=unit RUN='CollectorLive|CollectorMultiNode'   # any OS, golden cases on a fake clock
unshare -rn make test SUITES=integration RUN='RealAgents'       # two real agents
```

Expected:

- A call replayed by two agents and one HEP source shows one hop per message, with both observations attached.
- Corrections are shown as measured for the agents and as estimated, with a confidence, for the HEP source.
- `call_started` reaches a test subscriber within 1 s of the INVITE batch.
- p95 capture-to-subscriber delay is under 2 s.

## 4. HEP sources (User Story 2, SC-008)

```sh
unshare -rn make test SUITES=integration RUN='CollectorHEP'
```

Expected:

- Packets with the correct key over UDP, TCP and TLS join calls.
- A wrong key, an unknown source, and HEP v2 from a keyed source are refused and counted by reason.
- A `no_key` HEP v2 source is accepted and shown as unauthenticated.
- With no source configured, `ss -lntu` shows no HEP port.

## 5. Close, persistence and memory (User Story 3, SC-003, SC-005)

```sh
unshare -rn make test SUITES=integration RUN='CollectorClose|CollectorSinkDown|CollectorBurst|CollectorStop'
```

Expected:

- Each closed call is written once (the recording sink sees each UUID once), including across sink failures with retries and a graceful stop.
- With the sink down, `/readyz` returns 503, the write queue fills, the oldest records are dropped with `write_queue_full`, and the live view keeps working.
- After 10,000 calls, the live heap is back within 10 % of its pre-burst level within one minute of the last close, without what correlation keeps for its window (research R-18, memory after a burst).

## 6. Floods (User Story 4, SC-006)

```sh
unshare -rn make test SUITES=integration RUN='CollectorFlood'
```

Expected:

- With an INVITE flood 10× above `limits.active_calls`, memory stays under the limit and established calls are kept.
- Evicted early dialogs appear only in the per-minute aggregates with outcome `evicted`.
- `collector_evicted_total{stored="false"}` grows (`collector_drops_total{reason="active_calls_cap"}` only when every active call is established), an AZ-1162 event is recorded, and live events keep arriving within 2 s.

## 7. Agents enroll and stay trusted (User Story 5)

```sh
make test SUITES=unit RUN='Enroll|Hello|Batches|SecondSession|RenewalAndRevocation|Overload'
unshare -rn make test SUITES=integration RUN='RealAgents'
```

Manual check on a test host:

```sh
sudo aztarn collector token create --node edge-1
sudo -u aztarn aztarn agent enroll --collector collector.example.com:9060 --token "$TOKEN"
sudo aztarn collector agent list
sudo aztarn collector agent revoke edge-1
```

Expected:

- The agent enrolls and connects.
- Reusing the token gets AZ-1011.
- After the revocation, the agent's session closes within 60 s and its next connection is refused with AZ-1013.
- A forced reconnection resends unacknowledged batches without duplicates.

## 8. Sustained load and idle footprint (SC-001, SC-007)

```sh
unshare -rn make bench-system BENCH_PROFILE=collector-sustain
unshare -rn make bench-system BENCH_PROFILE=collector-idle
```

Expected:

- `collector.sustain_drops` = 0 at 5,000 concurrent calls and 50 new calls/s, and `live.latency` under 2 s.
- `collector.idle_rss` under 100 MiB.
- The sustain profile uses the in-memory sink with simulated write latency until 003 provides the database writer (plan, Complexity Tracking); `BENCH_SINK=postgres` runs it against the real database once available.

## 9. Configuration and observability

```sh
aztarn collector --check-config --config testdata/collector/invalid.yaml   # exit 2, key paths listed
aztarn collector --check-config --config testdata/collector/valid.yaml     # exit 0
curl -s 127.0.0.1:9062/readyz; curl -s 127.0.0.1:9062/metrics | head
sudo aztarn collector status --diag > collector-diag.json
```

Expected:

- `SIGHUP` with a changed `limits.active_calls` applies without dropping calls.
- A changed `agents.listen` logs AZ-1142 and keeps the running value.
- The diag bundle contains no token, key or password.
