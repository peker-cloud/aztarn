---
title: Reading the reports
section: 11
status: complete
---

# Reading the reports

Every command writes its results under `build/`, which git ignores.

## Test report

`make test` prints a summary and writes `build/test-report.json`:

```text
SUITE         RESULT    PASS  FAIL  SKIP  TIME
unit          passed     812     0     0  41.2s
golden        passed      64     0     0   8.9s
storage       SKIPPED      -     -     -   no PostgreSQL (see docs/en/testing/prerequisites.md)

REQUIREMENTS  covered 58  failing 0  uncovered (enforced) 0  pending 187
GOLDEN        passed 64  failed 0  pending 12  unreviewed 0
seed 1734567890
```

- A **SKIPPED** suite was not run; its reason says what is missing.
- **covered**: a requirement with at least one test, all passing. **failing**: a test of it failed. **uncovered (enforced)**: a requirement of a specification under implementation without any test; `make check` fails on it. **pending**: a requirement of a specification not built yet.
- **pending** golden stages wait for a feature that is not built yet; **unreviewed** cases need a person to read their expected files.
- `seed` is the seed that shuffled the test order. Run `go run ./tools/testrun -seed 1734567890` to repeat that order.

The raw `go test -json` output of each suite is in `build/test/<suite>.jsonl`.

## Benchmark report

`make bench` writes `build/bench/report.json` and `build/bench/report.md`. The Markdown table reads:

```text
| Budget    | Threshold | Measured              | Result                  | Previous | Change |
| agent.cpu | < 1       | 0.62 percent_of_core  | pass regression (+12.7%) | 0.55     | +12.7% |
```

- **Result** is `pass` or `fail` against the budget, or `info` for informational budgets and micro benchmarks.
- **Previous** and **Change** compare with the baseline; `regression` marks a significant change above `BENCH_REGRESSION`.
- Budgets that no benchmark measures yet are listed as not measured yet.

Release copies of the benchmark report are kept in `bench/reports/` and are the baselines of later runs.

## Check reports

`make check` prints one line per sub-check and writes the details of each to `build/check/<sub-check>.txt`.
