# Quickstart: Validating the Test Strategy and Documentation Set

This guide shows that feature 012 works end to end. It is a validation guide, not implementation instructions. Command contracts are in [contracts/make-targets.md](./contracts/make-targets.md) and [contracts/cli.md](./contracts/cli.md). File formats are in [data-model.md](./data-model.md).

## Prerequisites

- Linux amd64 or arm64 (or WSL2 or a Linux VM on Windows and macOS), GNU make, git.
- The Go toolchain at the version pinned in `go.mod`, with the module cache already filled (`go mod download` once, online).
- One PostgreSQL option (R-04): `initdb`/`postgres` on `PATH`, `AZTARN_TEST_PG_DSN`, or `make pull-test-images` run once online.
- Chromium or Chrome on `PATH` (or `AZTARN_CHROME`).
- Unprivileged user namespaces enabled, or passwordless `sudo -n` for the integration suite.
- Hooks enabled: `git config core.hooksPath .githooks`.

```bash
make doctor          # expect: every prerequisite reported present, exit 0
```

## Scenario 1: one command proves the system works (User Story 1, SC-001)

```bash
# disconnect the network first (or run inside: unshare -rn make test)
time make test STRICT=1
```

Expected:
- Exit code 0. The summary table lists `unit`, `golden`, `storage`, `integration` and `e2e`, all `passed`, with zero skipped suites.
- It finishes in under 15 minutes on the reference machine.
- `build/test-report.json` exists and validates against the schema in [contracts/reports.md](./contracts/reports.md). Its `requirements` list includes the `012/FR-*` entries as `covered`.

**Readable golden failure (User Story 1, scenario 2)**: change one `t_us` or the order of two hops in a copy of a golden case's `expected/assembly.yaml`, then run:

```bash
make test-golden RUN='Golden/two-node-skew-40ms'
```

Expected: exit 1. The output shows an expected-versus-actual text ladder and a unified diff that points at the changed hop. Revert the change afterwards.

**Never silently skipped**: run with PostgreSQL unavailable (`AZTARN_PG_BIN=/nonexistent`, with Docker stopped):

```bash
make test SUITES=storage            # exit 0, summary shows "SKIPPED … no PostgreSQL (see …)"
make test SUITES=storage STRICT=1   # exit 2
```

## Scenario 2: golden captures from real traffic, safely (User Story 2, SC-005)

Use the synthetic fixture `testdata/anonymize/identifiers.pcapng`. Its known identifiers are listed in `testdata/anonymize/identifiers.txt`, and all of them are values from documentation ranges that stand in for "real" ones.

```bash
go run ./cmd/aztarn anonymize --identifiers testdata/anonymize/identifiers.txt \
  --report /tmp/anon-report.yaml \
  testdata/anonymize/identifiers.pcapng /tmp/anon.pcapng
```

Expected:
- Exit 0. `--verify` passed, so no listed identifier and no discovered identifier remains in `/tmp/anon.pcapng`.
- `/tmp/anon-report.yaml` shows counts per kind (ipv4, domain, user, number, token) and the number of TCP streams adjusted. It contains no original values.
- Running the golden stages on input and output gives the same call assembly and the same per-direction packet counts. This is covered by `make test-golden RUN=Anonymize`.
- The checksums are valid: `make test RUN=TestAnonymizeChecksums`. If an external decoder such as `tshark` is installed, it can be used to look at the result, but the test does not need one.

Add the result as a case:

```bash
mkdir -p testdata/golden/demo-case && cp /tmp/anon.pcapng testdata/golden/demo-case/capture.pcapng
# write testdata/golden/demo-case/case.yaml per contracts/golden-case.md (origin: field-anonymized)
make golden-add CASE=testdata/golden/demo-case
make test-golden            # expect: fails, listing demo-case as "unreviewed"
# review expected/*.yaml, set reviewed: true and reviewed_by
make test-golden            # expect: passes
```

**Refusals**:
- `--mapping ./mapping.yaml` inside the repository exits with code 5.
- A capture with more than 762 distinct IPv4 addresses exits with code 3.

## Scenario 3: performance and resource budgets enforced (User Story 3)

Run on the reference machine described in `bench/profiles/reference.yaml`:

```bash
make bench
cat build/bench/report.md
```

Expected:
- Every budget from the constitution appears with threshold, measured value and result.
- The exit code is 0 when all budgets pass, 1 when any budget fails, and 3 when there is only a regression.

Regression detection (scenario 2): run with an artificial baseline that is 20% better than the current results:

```bash
make bench-micro BENCH_BASELINE=testdata/bench/baseline-faster.json
```

Expected: exit 3. The report marks the affected benchmarks `regression (+N%)` even though they still pass their budgets.

Budget sync: `make test RUN=TestBudgetsMatchConstitution` fails if a budget is added to the constitution table without a matching entry in `bench/budgets.yaml`.

## Scenario 4: find the answer in the docs (User Story 4, SC-003, SC-004)

```bash
make docs
xdg-open build/docs/index.html      # or open the file in any browser
make check                          # docs, drift, emails, reqcov, golden sub-checks
```

Expected:
- All 13 sections of `docs/map.yaml` exist under both `build/docs/en/` and `build/docs/es/`, with a link from each page to the same page in the other language. The pages contain no JavaScript, and the diagrams are inline SVG.
- `make check` exits 0.

To see each check fail, apply the changes in a scratch branch and revert afterwards:

| Change | Expected `make check` failure |
|---|---|
| Delete one `docs/es/...` page | parity: page missing in `es` |
| Edit one sentence of an `en` page without updating `es` | translation hash mismatch for that page |
| Change a command inside a bash block in `es` only | code block differs between languages |
| Add a link to `#non-existent-anchor` | broken internal link |
| Add a configuration key without a `doc` catalog entry | undocumented configuration key; drift in `reference/configuration.md` |
| Add `user@` followed by a non-example domain to any file, including a capture | email scan hit with file and offset |
| Add `func TestX(t *testing.T){ time.Sleep(time.Second) }` | sleeps check |
| Add an `// Requirements: 012/FR-999` annotation | unknown requirement ID |

Quick start commands as written (SC-004):

```bash
make test-quickstart     # disposable container; local registry and download mirror
```

Expected: every `<!-- test: quickstart step=N -->` block runs successfully in order, and the UI health endpoint responds at the end.

## Scenario 5: fuzzing turns findings into regression tests (FR-004)

```bash
make fuzz FUZZTIME=30s
```

Expected: every `Fuzz` target is listed and run, and the command exits 0. To check the regression path, place a known crasher file in `internal/<parser>/testdata/fuzz/FuzzX/`. Plain `make test-unit` then replays it and fails until the fix is in place.

## Done when

- Scenarios 1 to 5 behave as described.
- `make check` and `make test STRICT=1` pass on a clean clone.
- The Testing section of the docs (section 11) describes all of the above in English and Spanish.
