# Contract: Test report, benchmark report, budgets and reference profile

Each file has a top-level `schema` field with an integer version. Consumers reject unknown major versions.

---

## Test report: `build/test-report.json`

```json
{
  "schema": 1,
  "commit": "29b80c0",
  "go": "go1.27.x",
  "os": "linux/amd64",
  "kernel": "6.8.0",
  "seed": 1734567890,
  "suites": [
    {"suite": "unit", "status": "passed", "passed": 812, "failed": 0, "skipped": 0, "duration_ms": 41230},
    {"suite": "storage", "status": "skipped", "passed": 0, "failed": 0, "skipped": 0, "duration_ms": 12,
     "skip_reason": "no PostgreSQL: set AZTARN_TEST_PG_DSN, install initdb/postgres, or run make pull-test-images (docs/en/testing/prerequisites.md)"}
  ],
  "golden": [
    {"case": "two-node-skew-40ms", "stage": "assembly", "result": "passed"},
    {"case": "two-node-skew-40ms", "stage": "findings.conservative", "result": "pending"}
  ],
  "requirements": [
    {"id": "012/FR-003", "spec_status": "Implementing", "tests": 9, "passed": 9, "failed": 0, "status": "covered"},
    {"id": "001/FR-004", "spec_status": "Draft", "tests": 0, "passed": 0, "failed": 0, "status": "pending"}
  ],
  "totals": {"passed": 1203, "failed": 0, "skipped_suites": 1, "uncovered_enforced": 0, "pending": 187}
}
```

`golden[].result` ∈ {`passed`, `failed`, `pending`, `unreviewed`}. `requirements[].status` ∈ {`covered`, `failing`, `uncovered`, `pending`}.

**Console summary** (printed at the end of `make test`):

```text
SUITE         RESULT    PASS  FAIL  SKIP  TIME
unit          passed     812     0     0  41.2s
golden        passed      64     0     0   8.9s
storage       SKIPPED      -     -     -   no PostgreSQL (see docs/en/testing/prerequisites.md)
integration   passed      37     0     0  52.0s
e2e           passed      21     0     0  95.4s

REQUIREMENTS  covered 58  failing 0  uncovered (enforced) 0  pending 187
GOLDEN        passed 64  failed 0  pending 12  unreviewed 0
seed 1734567890
```

---

## Budgets: `bench/budgets.yaml`

```yaml
schema: 1
budgets:
  - {id: agent.cpu,               metric: agent_cpu_avg,          comparator: lt, value: 1,      unit: percent_of_core, source: constitution}
  - {id: agent.rss,               metric: agent_rss_max,          comparator: lt, value: 30,     unit: MiB,             source: constitution}
  - {id: agent.disk_writes,       metric: agent_write_bytes,      comparator: eq, value: 0,      unit: bytes,           source: constitution}
  - {id: agent.net_per_call,      metric: agent_tx_bytes_per_call_s, comparator: le, value: 4096, unit: bytes_per_s,    source: constitution}
  - {id: collector.sustain_drops, metric: collector_drops_total,  comparator: eq, value: 0,      unit: count,           source: constitution}
  - {id: live.latency,            metric: live_latency_p99,       comparator: lt, value: 2000,   unit: ms,              source: constitution}
  - {id: call.open_p95,           metric: call_open_p95,          comparator: lt, value: 200,    unit: ms,              source: constitution}
  - {id: search.1d_p95,           metric: search_1d_p95,          comparator: lt, value: 500,    unit: ms,              source: constitution}
  - {id: collector.idle_rss,      metric: collector_idle_rss,     comparator: lt, value: 100,    unit: MiB,             source: constitution}
  - {id: storage.bytes_per_call,  metric: storage_bytes_per_call, comparator: le, value: 8192,   unit: bytes,           source: constitution, informational: true}
```

The constitution says "a few kilobytes per second per active call" for agent network use. The plan sets this to ≤ 4096 B/s as the testable value, and the operations docs show the number that is actually measured. A unit test reads the budgets table in `docs/speckit/constitution.md` and fails if a budget there has no entry in this file.

## Reference profile: `bench/profiles/reference.yaml`

```yaml
schema: 1
name: reference
hardware: {arch: amd64, cores_physical: 4, min_base_ghz: 2.5, microarch_min_year: 2020, memory_gb: 16, disk: nvme, kernel_major: 6}
collector_limits: {cpus: 2, memory_gb: 4}
rates: {agent_concurrent_calls: 100, agent_rtp_pps: 10000, collector_concurrent_calls: 5000, collector_new_cps: 50, steady_window_s: 120, duration_s: 600}
dataset: {days: 30, calls_target_day: 2400000, density_other_days: 0.10, detail_sample: 100000}
```

---

## Benchmark report: `build/bench/report.json` (release copy: `bench/reports/vX.Y.Z.json`)

```json
{
  "schema": 1,
  "version": "0.4.0",
  "commit": "abc1234",
  "date": "2026-12-19T10:00:00Z",
  "profile": "reference",
  "host": {"fingerprint": "sha256:5e1f…", "cores": 4, "kernel": "6.8.0", "go": "go1.27.x"},
  "baseline": "bench/reports/v0.3.0.json",
  "results": [
    {"budget_id": "agent.cpu", "measured": 0.62, "unit": "percent_of_core", "samples": 120,
     "threshold": "< 1", "result": "pass", "previous": 0.55, "delta_pct": 12.7, "regression": true},
    {"micro": "BenchmarkRTPHeaderPath", "measured": 38.1, "unit": "ns/op", "allocs": 0,
     "result": "info", "previous": 37.9, "delta_pct": 0.5, "regression": false}
  ],
  "summary": {"budgets_pass": 9, "budgets_fail": 0, "informational": 1, "regressions": 1}
}
```

**`report.md`** has one table with the columns: Budget | Threshold | Measured | Result | Previous | Change. Regressions are shown as `regression (+12.7%)` next to the result. The wording sticks to measurements (Principle XV).

The exit code of `make bench` comes from `summary`: `budgets_fail > 0` gives 1; otherwise `regressions > 0` gives 3; otherwise 0.
