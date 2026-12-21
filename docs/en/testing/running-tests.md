---
title: Running the tests
section: 11
status: complete
---

# Running the tests

Every test runs offline on one machine. There is no CI: the maintainer and contributors run the same commands before a change is merged.

## Suites

The tests are split into suites by Go build tags. `make test` runs every offline suite and prints one summary.

| Suite | What it covers | Needs |
|---|---|---|
| `unit` | Pure logic, parsers, generators | Go only |
| `golden` | The golden corpus through every registered stage | Go only |
| `storage` | Queries and migrations on SQLite and PostgreSQL | PostgreSQL for half of it |
| `integration` | Real processes and sockets inside a network namespace | Linux user namespaces |
| `e2e` | The web interface in a headless browser | Chromium |
| `security` | Hostile input, permissions and headers | Same as `integration` |

See [Prerequisites](prerequisites.md) for how to provide PostgreSQL, Chromium and namespaces, and `make doctor` to see what this machine has.

## Commands

```bash
make test
make test-unit
make test-golden RUN=TestGolden/basic-call
make test-race
SUITES=unit,golden make test
STRICT=1 make test
```

- `make test-<suite>` runs one suite; `RUN` is passed to `go test -run`.
- `SUITES` selects a comma-separated subset.
- `make test-race` runs the unit suite with the race detector.
- A suite whose prerequisite is missing is reported as **SKIPPED** with the reason, never as passed. With `STRICT=1` a skipped suite, or a skipped test inside a suite, makes the run exit with code 2. Releases use `STRICT=1`.

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Every selected suite passed |
| `1` | A test failed |
| `2` | A suite or a test was skipped while `STRICT=1` |

## Requirement annotations

Each test names the requirements it verifies in its doc comment:

```go
// Requirements: 012/FR-003
func TestZeroSurvivorsOnFixture(t *testing.T) {
```

`make test` counts tests per requirement, and `make check` (sub-check `reqcov`) fails when a requirement of a specification under implementation has no test. See [Reading the reports](reports.md).

## Time in tests

Tests never sleep. Code takes a clock from `internal/clock`, and tests use its fake clock and move time with `Advance`. `make check` (sub-check `sleeps`) fails on `time.Sleep` in a test file unless the line carries `//aztarn:allow-sleep <reason>`.
