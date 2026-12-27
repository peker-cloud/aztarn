# Contract: Makefile targets (quality and documentation)

Feature 012 creates the `Makefile`, and feature 011 later adds `version`, `changelog`, `build`, `image`, `package`, `sbom`, `assets`, `release`, `reproduce` and `dev`. Every target runs on Linux with GNU make. Each target delegates to a Go program under `tools/`, so its logic is tested Go code and not shell.

| Target | Runs | Network | Exit codes |
|---|---|---|---|
| `make doctor` | Checks the prerequisites (Go toolchain version, module cache, PostgreSQL option, Chromium, user namespaces, `sudo -n`) and prints how to fix each missing one | No | 0 all present; 1 something missing (list printed) |
| `make test` | `tools/testrun` runs the unit, golden, storage, integration and e2e suites, then prints the summary and requirement coverage | **No** | 0 pass; 1 failure; 2 a suite was skipped while `STRICT=1` |
| `make test-<suite>` | A single suite: `unit`, `golden`, `storage`, `integration`, `e2e`, `security` | No | Same as above |
| `make test-race` | Unit suite with `-race` (`CGO_ENABLED=1`, for tests only) | No | 0 / 1 |
| `make test-quickstart` | Runs the annotated quick start commands in a disposable container (R-15) | Local only (local registry and HTTP mirror) | 0 / 1 |
| `make check` | gofumpt, vet, staticcheck/golangci-lint, govulncheck, **translations** (catalog parity, keys used in code but missing from a catalog), **licenses** (every module in `go list -m all` on the accepted list), SPDX headers (011), **names** (authorship line, optional private denylist), OpenAPI sync (004), **docs** (parity, links, vocabulary, translation hashes), **drift** in generated references, **emails** (tree and history), **reqcov**, **golden** (unreviewed or malformed cases, capture size), **sleeps**, **parsers-fuzzed** | Only govulncheck (`GOVULNDB=file://…` makes it offline) | 0 pass; 1 any sub-check failed (each sub-check prints its own result) |
| `make fuzz` | `tools/fuzzall` runs every `Fuzz` target for `FUZZTIME` | No | 0 no findings; 1 new crasher written to `testdata/fuzz/` |
| `make bench` | Micro and system benchmarks, budget comparison, regression comparison, reports | No | 0 pass; 1 budget failed; 3 regression only |
| `make bench-micro` / `make bench-system` | One half of the above | No | Same as above |
| `make golden-add CASE=<dir> [STAGES=<a,b>]` | Validates the case directory, runs every registered stage, writes `expected/`, sets `reviewed: false`. With `STAGES`, only those, and the other expected files stay as they are | No | 0 written; 1 invalid case (missing `case.yaml`, capture over 2 MB, not anonymized) |
| `make docs` | Runs docgen, renders Mermaid to SVG, then builds the site into `build/docs/` (both languages) | No | 0 / 1 |
| `make docs-gen` | Regenerates `docs/{en,es}/reference/*` only | No | 0 / 1 |
| `make docs-translated PAGE=<path>` | Updates `source_sha256` in the `es` page after a translator has updated it | No | 0 / 1 |
| `make docs-links-external` | Checks external links in the docs | **Yes** | 0 / 1 |
| `make screenshots` | `tools/screenshots` regenerates `docs/{en,es}/images/*.png` from the e2e environment, with a second image `<name>-dark.png` for the dark theme. Directly, `go run ./tools/screenshots -docs <dir> -size 1920x1080 -only <name>,…` writes others for a review | No | 0 / 1 |
| `make pull-test-images` | Pulls the pinned PostgreSQL image used by the storage harness (the one online setup step) | **Yes** | 0 / 1 |

## Variables

| Variable | Default | Used by |
|---|---|---|
| `STRICT` | `0` | `test`: a skipped suite counts as a failure |
| `STRICT_REQ` | `0` | `check`: enforce requirement coverage for every specification (release mode) |
| `SUITES` | all offline | `test`: comma-separated subset |
| `RUN` | — | `test-*`: passed to `go test -run` |
| `FUZZTIME` | `60s` | `fuzz` |
| `FUZZ` | `.` | `fuzz`: regex selecting targets |
| `BENCH_PROFILE` | `reference` | `bench` |
| `BENCH_REGRESSION` | `10` (%) | `bench` |
| `BENCH_DENSITY` | `0.10` | `bench`: density of the other days in the search data set |
| `BENCH_BASELINE` | newest `bench/reports/*.json` with the same profile | `bench` |
| `AZTARN_TEST_PG_DSN`, `AZTARN_PG_BIN` | — | Storage harness (R-04) |
| `AZTARN_CHROME` | `PATH` lookup | e2e, screenshots, docs |
| `GOVULNDB` | official | `check` |

## Output locations

- `build/test-report.json`, `build/test/<suite>.jsonl`
- `build/bench/report.json`, `build/bench/report.md`
- `build/docs/{en,es}/…`
- `build/check/<subcheck>.txt`

The whole of `build/` is git-ignored.
