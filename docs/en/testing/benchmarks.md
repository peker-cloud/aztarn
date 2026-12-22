---
title: Benchmarks and reference hardware
section: 11
status: complete
---

# Benchmarks and reference hardware

The resource budgets of the constitution are requirements. `make bench` measures them and compares every result with the budget and with the previous release.

```bash
make bench
make bench-micro
make bench-system
make bench-micro BENCH_REGRESSION=5 BENCH_BASELINE=bench/reports/v0.3.0.json
```

## Budgets

`bench/budgets.yaml` holds one entry per budget of the constitution, with the same value. A unit test fails when the constitution gains a budget without an entry.

| Budget | Threshold |
|---|---|
| `agent.cpu` | below 1% of one core, 100 concurrent calls |
| `agent.rss` | below 30 MiB resident memory |
| `agent.disk_writes` | 0 bytes |
| `agent.net_per_call` | at most 4096 bytes per second per active call |
| `collector.sustain_drops` | 0 drops at 5,000 concurrent calls and 50 new calls per second on 2 vCPU and 4 GB |
| `live.latency` | below 2000 ms from capture to browser |
| `call.open_p95` | below 200 ms at p95 |
| `search.1d_p95` | below 500 ms at p95 over one day of 2.4 million calls |
| `collector.idle_rss` | below 100 MiB when idle |
| `storage.bytes_per_call` | measured and documented, never failing |

## Micro and system benchmarks

- **Micro** benchmarks are Go `Benchmark` functions on hot paths (packet decoding, parsers). They run six times each, and the median is compared.
- **System** benchmarks start real processes at the profile's traffic rates and read CPU, peak memory and disk writes from `/proc` over a steady window. The collector runs inside a cgroup of 2 vCPU and 4 GB. Each feature adds the system benchmarks for its budgets; until then a budget is reported as not measured yet.

A profile can name its own system benchmarks. The collector has two, on Linux:

```bash
unshare -rn make bench-system BENCH_PROFILE=collector-sustain
unshare -rn make bench-system BENCH_PROFILE=collector-idle
```

- `collector-sustain` holds 5,000 concurrent calls at 50 new calls per second, sent by synthetic agents over the agent protocol, for ten minutes. `AZTARN_BENCH_COLLECTOR_WINDOW_S` changes the time measured. The run fails instead of reporting a result when the load was not reached. Until storage exists, closed calls go to memory with a simulated write latency.
- `collector-idle` reads the resident memory of the collector after 60 seconds without input.

Without a systemd user manager, the collector is pinned to 2 CPUs and its peak memory is checked against the limit.

## Regressions

The baseline is the newest `bench/reports/vX.Y.Z.json` measured with the same profile, or the report named in `BENCH_BASELINE` (`none` turns the comparison off). A result is a regression when it is more than `BENCH_REGRESSION` percent (default 10) above the baseline and the difference is statistically significant (Mann-Whitney U test, 0.05). A regression is reported even when the budget is met.

| Code | Meaning |
|---|---|
| `0` | Every budget met, no regression |
| `1` | A budget was not met |
| `3` | Budgets met, at least one regression |

## Reference hardware

Budgets are measured on the class described in `bench/profiles/reference.yaml`: x86-64, 4 physical cores of a 2020 or newer microarchitecture at 2.5 GHz base or more, 16 GB of memory, local NVMe storage, Linux kernel 6, CPU governor `performance`, no other load. Each report records a short fingerprint of the CPU model, so comparisons happen only between runs of the same machine class.
