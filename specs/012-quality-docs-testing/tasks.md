---

description: "Task list for the test strategy and documentation set (012)"
---

# Tasks: Test Strategy and Documentation Set

**Input**: Design documents from `specs/012-quality-docs-testing/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI applies to this feature's own tools: tests are written first and fail before the implementation. Go tests sit next to the code with the suite build tags of R-01, and every test function carries `// Requirements: 012/FR-xxx` (R-02).

**Two passes** (plan Summary, `specs/README.md`):

- **Foundation pass** (Phases 1–6): built **before feature 001**. It delivers the repository layout, the Makefile, the test harness, the golden corpus format, `anonymize` and `replay`, fuzzing, the benchmark runner, and the documentation skeleton with its checks.
- **Completion pass** (Phase 7): built **at the end**, after the features it exercises (002–011). It delivers the end-to-end and security suites, system benchmarks for the collector, the full documentation, screenshots and the automated quick start test. Each task names the feature it waits for.

**Organization**: By user story within each pass.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: US1–US4 from spec.md
- Every new source file starts with `SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors` and `SPDX-License-Identifier: AGPL-3.0-or-later` in its comment syntax
- Every new user-facing string (CLI help, errors) gets English and Spanish entries in the message catalogs (T019)

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Module, binary entry point, Makefile skeleton, repository hygiene.

- [X] T001 Set `**Status**: Implementing` in `specs/012-quality-docs-testing/spec.md` (R-03) and record the three clarifications listed at the end of research.md: `git@github.com` in the FR-015 allowlist; FR-007 enforcement by specification status, strict for releases; the quick start test runs as `make test-quickstart`, outside the offline `make test`. Check that the `## Delivery Passes` section lists FR-001 (e2e part), FR-006 and FR-012 as completion-pass requirements
- [X] T002 Create `go.mod` with module path `github.com/peker-cloud/aztarn`, `go 1.27` and a `toolchain` line pinning the current stable patch release, and add the product dependencies from the plan's Technical Context (`go.yaml.in/yaml/v3`, `github.com/jackc/pgx/v5`, `modernc.org/sqlite`, `github.com/yuin/goldmark`, `github.com/chromedp/chromedp`, `golang.org/x/perf`, `golang.org/x/sys`) as they are first imported; record their licenses in `tools/check/licenses.yaml`
- [X] T003 [P] Create `tools/devtools/go.mod` (separate module) pinning govulncheck, staticcheck, golangci-lint and gofumpt, plus `tools/devtools/tools.go` with blank imports
- [X] T004 [P] Update `.gitignore` so the test fixtures can be committed: un-ignore `testdata/**/*.pcap` and `testdata/**/*.pcapng` (the anonymizer fixture lives in `testdata/anonymize/`), and ignore `testdata/**/fuzz/**/corpus-local/`. Keep the existing `*.key`/`*.crt`/`*.pem` rules, because the test PKI is generated at run time
- [X] T005 [P] Create `cmd/aztarn/main.go` and `internal/cli/root.go`: subcommand registry that features add to, common flags (`--help`, `--version`), errors printed as `AZ-NNNN` plus English text on stderr, and per-command exit codes
- [X] T006 Create the `Makefile` with every target and variable of [contracts/make-targets.md](./contracts/make-targets.md), each delegating to a Go program under `tools/` (targets whose tool does not exist yet print "not implemented" and exit 1), and with the output locations under `build/`
- [X] T007 [P] Move the email allowlist to `.githooks/allowed-emails` (regex lines: GitHub no-reply, `noreply@anthropic.com`, `@example.(com|org|net)`, `git@github.com`) and make `.githooks/pre-commit` and `.githooks/commit-msg` read it, so hooks and `make check` share one list (R-19). Do not change their behavior otherwise

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Shared libraries every story uses: clock, error codes, catalogs, canonical YAML, packet codecs, HEP, the check framework.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests (write first, see them fail)

- [X] T008 [P] Clock tests: the real clock, and the fake clock whose time moves only through `Advance(d)`, with timers, tickers and `AfterFunc` firing in order, in `internal/clock/clock_test.go`
- [X] T009 [P] Error code registry tests: unique `AZ-NNNN`, a message key and an explanation key for every code, codes inside their specification's block, in `internal/errcode/errcode_test.go`
- [X] T010 [P] Catalog tests: the `en` and `es` catalogs have the same key set; a missing key is a build-time test failure (Principle VIII), in `internal/i18n/i18n_test.go`
- [X] T011 [P] Canonical YAML tests: fixed key order, integer microseconds, 3-digit decimals, stable output so regeneration gives an empty diff, in `internal/golden/canon_test.go`
- [X] T012 [P] pcap/pcapng tests: pcap in µs and ns, pcapng SHB/IDB/EPB/SPB, several interfaces with per-interface timestamp resolution, comment options kept, streaming write (R-08), in `internal/pcapio/pcapio_test.go`; `FuzzPcapng` in `internal/pcapio/fuzz_test.go`
- [X] T013 [P] Packet codec tests: Ethernet, 802.1Q, SLL, SLL2, IPv4, IPv6, UDP, TCP decode and encode; checksums with IPv4 and IPv6 pseudo-headers; bounded IPv4 fragment reassembly, in `internal/netpkt/netpkt_test.go`; `FuzzDecode` in `internal/netpkt/fuzz_test.go`
- [X] T014 [P] HEP v2/v3 encode and decode tests with every chunk the collector (002) and agent (001) use, in `internal/hep/hep_test.go`; `FuzzHEPDecode` in `internal/hep/fuzz_test.go`
- [X] T015 [P] License check tests: every module from `go list -m all` (fixture output) must appear in `tools/check/licenses.yaml` with a license on the accepted list of constitution Principle XII; GPL-2.0-only, SSPL, BUSL, Elastic License and Commons Clause are rejected; the devtools module is out of scope, in `tools/check/licenses_test.go`
- [X] T016 [P] Translation check tests: catalog key sets equal in `en` and `es`, and every key referenced in Go code through the `internal/i18n` lookup exists in both catalogs, in `tools/check/translations_test.go`

### Implementation

- [X] T017 [P] Implement `Clock` (`Now`, `NewTimer`, `NewTicker`, `AfterFunc`) with real and fake implementations (R-20) in `internal/clock/clock.go` and `internal/clock/fake.go`
- [X] T018 [P] Implement the error code registry with a block per specification by the rule AZ-(900 + 100·NNN) to +99, so 001 gets AZ-1000–1099, 002 gets AZ-1100–1199 and 012 gets AZ-2100–2199, recorded in `internal/errcode/blocks.go` and checked by a test that rejects a code outside its spec's block, registering the 012 codes for `anonymize` and `replay` (contracts/cli.md exit causes), in `internal/errcode/errcode.go` and `internal/errcode/tools.go`
- [X] T019 [P] Implement the message catalogs: `internal/i18n/catalog/en.yaml` and `internal/i18n/catalog/es.yaml` embedded with `embed`, a lookup API with locale fallback, and the keys for every 012 CLI string, in `internal/i18n/i18n.go`. This location is not named in the plan; it is the location every later feature uses
- [X] T020 [P] Implement the canonical YAML writer in `internal/golden/canon.go`
- [X] T021 [P] Implement the streaming pcap/pcapng reader and pcapng writer in `internal/pcapio/reader.go` and `internal/pcapio/writer.go`; add the `//aztarn:parser` marker
- [X] T022 [P] Implement the packet decoder and encoder, checksums and fragment reassembly in `internal/netpkt/decode.go`, `internal/netpkt/encode.go`, `internal/netpkt/checksum.go`, `internal/netpkt/fragments.go`; add the `//aztarn:parser` marker
- [X] T023 [P] Implement the HEP v2/v3 encoder and decoder in `internal/hep/hep.go`; add the `//aztarn:parser` marker
- [X] T024 Implement the `tools/check` framework: a registry of sub-checks, each writing `build/check/<subcheck>.txt` and returning pass or fail, and a `make check` entry that runs gofumpt, `go vet`, staticcheck or golangci-lint and govulncheck (honoring `GOVULNDB`) through the devtools module, in `tools/check/main.go` and `tools/check/lint.go`
- [X] T025 [P] Implement the `licenses` sub-check (Principle XII) in `tools/check/licenses.go`; the SPDX header check stays with 011
- [X] T026 [P] Implement the `translations` sub-check (Principle VIII) in `tools/check/translations.go`

**Checkpoint**: Shared libraries are tested and ready.

---

## Phase 3: User Story 1 – One command proves the system works (Priority: P1) 🎯 MVP — foundation pass

**Goal**: `make test` runs every available suite offline, prints a summary with counts per suite and per requirement ID, never skips silently, and shows readable golden diffs.

**Independent Test**: On a clean checkout with the documented prerequisites, `make test` finishes and writes `build/test-report.json`; a deliberately broken golden case shows a text ladder and a unified diff (quickstart Scenario 1).

### Tests for User Story 1 (write first, see them fail)

- [X] T027 [P] [US1] Test runner tests over recorded `go test -json` streams: per-suite counts, skipped suites with reason, `STRICT=1` exit 2, seed printed, report written per [contracts/reports.md](./contracts/reports.md), in `tools/testrun/testrun_test.go`
- [X] T028 [P] [US1] Requirement coverage tests: catalog parsed from `- **FR-xxx**:` lines, `// Requirements:` and `# Requirements:` annotations parsed with `go/parser`, unknown IDs rejected, status per requirement (`covered`, `failing`, `uncovered`, `pending`) by specification status (R-03), and requirements listed under a spec's `## Delivery Passes` section reported as `pending` until the status is `Implemented`, in `tools/reqcov/reqcov_test.go`
- [X] T029 [P] [US1] Golden runner tests: stage registry, `pending` for expected files without a stage, failure on `reviewed: false`, per-profile stages, unified diff and text ladder output, in `internal/golden/runner_test.go` and `internal/golden/diff_test.go`
- [X] T030 [P] [US1] Golden case validation tests: every rule of the Golden case entity, 2 MB capture limit, case without `case.yaml` or without an expected file rejected, in `internal/golden/case_test.go`
- [X] T031 [P] [US1] Network namespace helper tests: re-exec in user and network namespaces, `lo` up, fallback to `sudo -n`, skip with the exact sysctl when neither works, in `internal/testkit/netns/netns_linux_test.go` (build tag `integration`)
- [X] T032 [P] [US1] Test PKI tests: CA, server and client certificates generated in memory, mutual TLS handshake over loopback, in `internal/testkit/pki/pki_test.go`
- [X] T033 [P] [US1] PostgreSQL and SQLite harness tests: the three PostgreSQL options of R-04 in order, a temporary database per package, and a clear skip message, in `internal/testkit/pg/pg_test.go` and `internal/testkit/sqlite/sqlite_test.go` (build tag `storage`)
- [X] T034 [P] [US1] Sleep check tests: `time.Sleep` in `_test.go` fails unless the line carries `//aztarn:allow-sleep <reason>`, in `tools/check/sleeps_test.go`
- [X] T035 [P] [US1] Fuzz orchestration tests: targets listed with `go test -list '^Fuzz'`, `FUZZ` and `FUZZTIME` applied, a crasher written to `testdata/fuzz/` gives exit 1; and the `parsers-fuzzed` check fails for a `//aztarn:parser` package without a `Fuzz` function, in `tools/fuzzall/fuzzall_test.go` and `tools/check/parsers_test.go`
- [X] T036 [P] [US1] Doctor tests with a fake environment: each prerequisite of [contracts/make-targets.md](./contracts/make-targets.md) reported present or missing with its fix, in `tools/doctor/doctor_test.go`

### Implementation for User Story 1

- [X] T037 [US1] Implement `tools/testrun`: run each suite by build tag with `go test -json -count=1 -shuffle=on`, save `build/test/<suite>.jsonl`, print the console summary, write `build/test-report.json` (data-model.md Test suite run and test report.suite, Test suite run and test report.status, Test suite run and test report.skip_reason, Test suite run and test report.counts, Test suite run and test report.duration_ms, Test suite run and test report.seed), in `tools/testrun/main.go` and `tools/testrun/report.go`
- [X] T038 [US1] Implement `tools/reqcov` and its `make check` sub-check (data-model.md Requirement and requirement annotation: Requirement.spec, Requirement.id, Requirement.text, Requirement.spec_status, Annotation.test, Annotation.requirements, Annotation.suite; derived `pending` status also from the `## Delivery Passes` section), and join its results into the test report, in `tools/reqcov/reqcov.go` and `tools/check/reqcov.go`
- [X] T039 [US1] Implement the golden case loader and validator (data-model.md Golden case.id, Golden case.description, Golden case.tags, Golden case.origin, Golden case.anonymized, Golden case.requirements, Golden case.profiles, Golden case.clock_skews, Golden case.reviewed, Golden case.reviewed_by) in `internal/golden/case.go`, and the case directory layout of [contracts/golden-case.md](./contracts/golden-case.md)
- [X] T040 [US1] Implement the stage registry and runner (data-model.md Golden stage.name, Golden stage.per_profile, Golden stage.run, Golden stage.render), the in-house Myers diff and the text ladder renderer, and the `golden` suite entry point `TestGolden`, in `internal/golden/registry.go`, `internal/golden/runner.go`, `internal/golden/diff.go`, `internal/golden/ladder.go` and `internal/golden/golden_test.go` (build tag `golden`)
- [X] T041 [US1] Implement the `golden` sub-check of `make check` (unreviewed or malformed cases, capture size) in `tools/check/golden.go`
- [X] T042 [P] [US1] Implement the network namespace helper (R-05) in `internal/testkit/netns/netns_linux.go`
- [X] T043 [P] [US1] Implement the test PKI in `internal/testkit/pki/pki.go`
- [X] T044 [P] [US1] Implement the PostgreSQL harness (R-04, image pinned by digest in `internal/testkit/pg/image.txt`) and the SQLite harness in `internal/testkit/pg/pg.go` and `internal/testkit/sqlite/sqlite.go`
- [X] T045 [P] [US1] Implement the `sleeps` sub-check in `tools/check/sleeps.go`
- [X] T046 [US1] Implement `tools/fuzzall` (data-model.md Fuzz target.package, Fuzz target.name, Fuzz target.corpus_dir, Fuzz target.seed_source) and the `parsers-fuzzed` sub-check, plus a seed helper that extracts SIP, SDP, RTCP and HEP payloads from golden captures into `testdata/fuzz/<name>/`, in `tools/fuzzall/main.go`, `tools/check/parsers.go` and `internal/golden/seeds.go`
- [X] T047 [P] [US1] Implement `tools/doctor` and `make pull-test-images` in `tools/doctor/main.go`
- [X] T048 [US1] Wire `make test`, `make test-<suite>`, `make test-race`, `make fuzz` and `make doctor` to the tools in the `Makefile`, and add a first synthetic golden case `testdata/golden/basic-call/` (`case.yaml` with `origin: synthetic`, and a `capture.pcapng` with one INVITE dialog built in a test helper with `internal/pcapio` and `internal/netpkt`) so the golden suite runs end to end; T061's generator replaces the hand-built capture later without changing the expected files

**Checkpoint**: `make test` runs unit, golden, storage and integration suites offline with a summary and requirement coverage. The e2e suite reports `skipped` until the completion pass (T090).

---

## Phase 4: User Story 2 – Golden captures from real traffic, safely (Priority: P1) — foundation pass

**Goal**: `aztarn anonymize` pseudonymizes captures consistently with zero surviving identifiers; `aztarn replay` sends captures to an interface or HEP; `make golden-add` turns a capture into a reviewable case; no personal email address enters the tree or history.

**Independent Test**: Anonymize the identifiers fixture; verify zero survivors, valid checksums, consistent mapping, and identical assembly and counters through the golden stages (quickstart Scenario 2).

### Tests for User Story 2 (write first, see them fail)

- [X] T049 [P] [US2] Build the fixture `testdata/anonymize/identifiers.pcapng` (SIP over UDP and TCP with fragments, SDP, RTCP with SDES, HEP v3) and its list `testdata/anonymize/identifiers.txt`, using only documentation-range values standing in for real ones, with a generator in `internal/anonymize/testdata_gen_test.go`
- [X] T050 [P] [US2] Anonymizer tests: every discovery field of R-09, mapping order of first appearance, one-to-one per kind, `--mapping-in` reuse, byte-identical reruns, Content-Length, IP/UDP/TCP checksums, TCP seq and ack shift, fragment rebuild, RTP payload modes, time shift, `--scrub-agents`, and zero survivors including encoded forms (SC-005), in `internal/anonymize/anonymize_test.go`
- [X] T051 [P] [US2] Anonymizer refusal tests: the 763rd IPv4 address exits 3, a mapping path inside a git working tree exits 5, surviving identifiers exit 4 and delete the output, in `internal/anonymize/refusal_test.go`
- [X] T052 [P] [US2] Anonymizer golden-equivalence test: input and output give the same assembly and the same per-direction packet counts through the registered stages (stages from 001 and 002 when present; packet counts per 5-tuple and direction otherwise), in `internal/anonymize/golden_test.go` (build tag `golden`)
- [X] T053 [P] [US2] Replay tests with the fake clock: pacing from capture timestamps, `--speed` factor and `max`, no reordering, `--loop` and `--rate-scale` rewriting Call-IDs, tags, branches, ports and SSRCs, bounded send queue with back-pressure, `--agent` exits 6 until 001 lands, in `internal/replay/replay_test.go`
- [X] T054 [P] [US2] Replay sink tests: HEP over UDP, TCP and TLS against a decoder stub; AF_PACKET send on `lo` inside the namespace helper, in `internal/replay/sinks_test.go` and `internal/replay/iface_linux_test.go` (build tag `integration`)
- [X] T055 [P] [US2] Synthetic generator tests: deterministic output for a fixed seed, call mix ratios, quality issue rates, non-INVITE noise, outputs `pcapng` and `hep`, in `internal/synth/synth_test.go`
- [X] T056 [P] [US2] `golden-add` tests: validation, stages run, expected files written canonically, `reviewed: false` set, exit 1 on invalid case, in `tools/goldenadd/goldenadd_test.go`
- [X] T057 [P] [US2] Email scan tests: hits in text and binary files (pcapng payloads), in commit metadata, trailers and added patch lines, allowlist from `.githooks/allowed-emails`, output limited to file and line or commit and line, in `tools/check/emails_test.go`

### Implementation for User Story 2

- [X] T058 [US2] Implement anonymizer discovery and mapping (data-model.md Anonymization mapping.kind, Anonymization mapping.original, Anonymization mapping.synthetic, Anonymization mapping.first_seen) in `internal/anonymize/discover.go` and `internal/anonymize/mapping.go`
- [X] T059 [US2] Implement the rewrite pass (structured fields, literal replacement, Content-Length, lengths and checksums, TCP seq/ack, fragments, RTP payload, time shift), verification and the summary report, in `internal/anonymize/rewrite.go`, `internal/anonymize/verify.go` and `internal/anonymize/report.go`
- [X] T060 [US2] Implement `aztarn anonymize` with the flags and exit codes of [contracts/cli.md](./contracts/cli.md) and the pcapng section comment, in `internal/cli/anonymize.go`
- [X] T061 [P] [US2] Implement the synthetic generator with `pcapng` and `hep` outputs (data-model.md Synthetic traffic profile.seed, Synthetic traffic profile.call_mix, Synthetic traffic profile.duration, Synthetic traffic profile.codecs, Synthetic traffic profile.quality, Synthetic traffic profile.topology, Synthetic traffic profile.noise; output modes `agent` and `rows` are added by 001 and by T093) and the profile `testdata/synth/profiles/typical.yaml`, in `internal/synth/synth.go`
- [X] T062 [US2] Implement replay pacing and the sink interface, the HEP sink, the AF_PACKET interface sink and the `--agent` placeholder (exit 6), in `internal/replay/replay.go`, `internal/replay/hep.go` and `internal/replay/iface_linux.go`
- [X] T063 [US2] Implement `aztarn replay` with the flags and exit codes of [contracts/cli.md](./contracts/cli.md), including `--synth` and `--stats`, in `internal/cli/replay.go`
- [X] T064 [US2] Implement `tools/goldenadd` and wire `make golden-add CASE=<dir>`, in `tools/goldenadd/main.go` and `Makefile`
- [X] T065 [US2] Implement the `emails` sub-check (R-19) in `tools/check/emails.go`
- [X] T066 [US2] Document the hooks (`git config core.hooksPath .githooks`, what each hook blocks, the shared allowlist) in `CONTRIBUTING.md` (FR-015)

**Checkpoint**: Captures can be anonymized, replayed and added as reviewed golden cases; the email scan guards the tree and history.

---

## Phase 5: User Story 3 – Performance and resource budgets are enforced (Priority: P1) — foundation pass

**Goal**: `make bench` runs micro benchmarks and a system benchmark framework, compares against constitution budgets and the previous report, and writes JSON and Markdown reports with distinct exit codes.

**Independent Test**: With an artificial faster baseline, `make bench-micro` exits 3 and marks the regression; `TestBudgetsMatchConstitution` fails if the constitution gains a budget without an entry (quickstart Scenario 3).

### Tests for User Story 3 (write first, see them fail)

- [X] T067 [P] [US3] Budget sync test `TestBudgetsMatchConstitution`: every row of the budget table in `docs/speckit/constitution.md` has an entry in `bench/budgets.yaml` with the same value, in `tools/bench/budgets_test.go`
- [X] T068 [P] [US3] Comparison tests: comparators, `informational` budgets never failing, regression by median with significance (`x/perf/benchmath`), `BENCH_REGRESSION`, exit codes 0, 1 and 3, in `tools/bench/compare_test.go`
- [X] T069 [P] [US3] Report tests: JSON and Markdown per [contracts/reports.md](./contracts/reports.md), baseline selection by profile, host fingerprint recorded, in `tools/bench/report_test.go`
- [X] T070 [P] [US3] Process measurement tests over fixture `/proc` files: CPU from `stat` over a window, RSS from `status` VmHWM, `io` write_bytes, in `tools/bench/proc_test.go`

### Implementation for User Story 3

- [X] T071 [P] [US3] Write `bench/budgets.yaml` with every constitution budget (data-model.md Budget.id, Budget.metric, Budget.comparator, Budget.value, Budget.unit, Budget.source, Budget.informational), including `agent.net_per_call` at 4096 B/s and `storage.bytes_per_call` as informational
- [X] T072 [P] [US3] Write `bench/profiles/reference.yaml` (data-model.md Benchmark profile.name, Benchmark profile.hardware, Benchmark profile.collector_limits, Benchmark profile.rates, Benchmark profile.dataset) describing the hardware class of R-17 without vendor or model names
- [X] T073 [US3] Implement micro benchmark runs (`go test -run '^$' -bench . -benchmem -count=6`), parsing with `x/perf/benchfmt` and comparison, in `tools/bench/micro.go` and `tools/bench/compare.go`
- [X] T074 [US3] Implement the system benchmark framework: a profile registry that features fill (001 adds the agent profile, the completion pass adds collector profiles), process start and steady-window measurement from `/proc`, and cgroup limits through `systemd-run --scope` or container flags, in `tools/bench/system.go` and `tools/bench/proc_linux.go`
- [X] T075 [US3] Implement the reports (data-model.md Benchmark report.version, Benchmark report.commit, Benchmark report.date, Benchmark report.profile, Benchmark report.results, Benchmark report.baseline) in `tools/bench/report.go`, and add the fixture `testdata/bench/baseline-faster.json`
- [X] T076 [US3] Wire `make bench`, `make bench-micro` and `make bench-system` with `BENCH_PROFILE`, `BENCH_REGRESSION` and `BENCH_BASELINE`, in `tools/bench/main.go` and `Makefile`

**Checkpoint**: Budgets and regressions are checked; features add their own profiles.

---

## Phase 6: User Story 4 – Find the answer in the docs (Priority: P1) — foundation pass

**Goal**: The documentation map with all 13 sections exists in English and Spanish (stubs where the feature is not built), references are generated from code, the static site builds without JavaScript, and `make check` enforces parity, links, vocabulary, translation hashes and drift.

**Independent Test**: `make docs` builds both languages; each failure row of quickstart Scenario 4 makes `make check` fail with the expected message.

### Tests for User Story 4 (write first, see them fail)

- [X] T077 [P] [US4] Docs check tests over fixture trees: map coverage, page outside the map, heading sequence, code block count and info strings, byte-identical shell/PowerShell/YAML blocks, image and diagram references, `source_sha256` mismatch, broken links and anchors (same slug function as the site), banned words with `<!-- vocab-ok -->`, stub reporting and `STRICT_REQ=1` failure, in `tools/check/docs_test.go`
- [X] T078 [P] [US4] Docgen tests: configuration reference from struct tags (`yaml`, `default`, `reload`, `doc`, env var name), metrics, error codes, glossary from `docs/speckit/terminology.md`, missing catalog key fails, generated header line, in `tools/docgen/docgen_test.go`
- [X] T079 [P] [US4] Drift check tests: regenerate into a temporary directory and fail on any difference, in `tools/check/drift_test.go`
- [X] T080 [P] [US4] Site builder tests: navigation from `docs/map.yaml`, GFM tables, heading IDs, cross-language links, no `<script>` in output, Mermaid blocks replaced by inline SVG (with a stub renderer), in `tools/docsite/docsite_test.go`
- [X] T081 [P] [US4] Names check tests (FR-014): the authorship line `Benjamín Peker — https://peker.cloud` is required on `overview/what-is-aztarn.md` in both languages; when `AZTARN_DENYLIST` points to a file outside the repository, every listed name found in tracked files fails with file and line only; a denylist path inside the working tree is refused, in `tools/check/names_test.go`

### Implementation for User Story 4

- [X] T082 [US4] Write `docs/map.yaml` with all 13 sections of spec FR-010 and their pages (data-model.md Documentation page.path, Documentation page.section), and create every page under `docs/en/` and `docs/es/` with front matter (data-model.md Documentation page.lang, Documentation page.title, Documentation page.generated, Documentation page.source_sha256) and `status: stub` where the feature is not built yet, per [contracts/docs-conventions.md](./contracts/docs-conventions.md)
- [X] T083 [US4] Implement the `docs` sub-check and `make docs-translated PAGE=<path>` (data-model.md Documentation page.quickstart_steps parsed for later use by T096), in `tools/check/docs.go` and `tools/check/translated.go`
- [X] T084 [US4] Implement `tools/docgen` with the configuration, metrics, error-code and glossary generators (the API generator waits for 004, T097) and wire `make docs-gen`, in `tools/docgen/main.go`, `tools/docgen/config.go`, `tools/docgen/metrics.go`, `tools/docgen/errors.go`, `tools/docgen/glossary.go`
- [X] T085 [US4] Implement the `drift` sub-check in `tools/check/drift.go`
- [X] T086 [US4] Implement the `names` sub-check in `tools/check/names.go`, and add the authorship line to the stub pages `docs/en/overview/what-is-aztarn.md` and `docs/es/overview/what-is-aztarn.md`
- [X] T087 [US4] Implement `tools/docsite` with goldmark and the Mermaid pre-rendering through a minimal headless browser launcher in `internal/testkit/browser/launch.go` (vendored, version-pinned `tools/docsite/vendor/mermaid.min.js`, MIT), producing `build/docs/` per the contract, and wire `make docs`, in `tools/docsite/main.go` and `tools/docsite/mermaid.go`
- [X] T088 [P] [US4] Write section 11 (Testing) completely in English and Spanish, because its tools exist after this pass: how to run each suite, prerequisites and `make doctor`, golden corpus and `golden-add`, anonymization, fuzzing, benchmarks and the reference hardware, reading the reports, in `docs/en/testing/*.md` and `docs/es/testing/*.md`
- [X] T089 [P] [US4] Write the parts of section 12 (Development and release) that exist after this pass, in both languages: repository layout, coding standards, Conventional Commits and hooks, the Spec Kit workflow, translations and catalogs, SPDX headers and accepted licenses, in `docs/en/development/*.md` and `docs/es/development/*.md`

**Checkpoint**: Foundation pass complete. Feature 001 can start: it adds its stages, profiles, catalogs, error codes and docs to what exists here.

---

## Phase 7: Completion pass (after features 002–011)

**Purpose**: Everything that needs the collector, storage, API, UI, access control or packaging. Run each task once the feature it names is implemented.

### User Story 1 – completion

- [ ] T090 [US1] Browser end-to-end harness: start the collector with its embedded UI against a SQLite or PostgreSQL harness filled with golden data and a fake clock, drive Chromium through chromedp in both locales, detect script execution through CDP dialogs, console markers and CSP reports (R-06). Waits for 005. In `internal/testkit/browser/harness.go` with tests in `internal/testkit/browser/harness_test.go` (build tag `e2e`)
- [X] T091 [US1] Security suites (FR-006) with corpora in `testdata/security/{xss,sqli,authz}/`: authorization matrix and scope isolation (waits for 008), XSS through SIP fields rendered in the UI (005), SQL injection through the search language (004), security headers and CSRF (005), login abuse (008). In `internal/securitytest/*_test.go` (build tag `security`); govulncheck already runs in `make check`. Completed by 008. Where each one is: the authorization matrix in `internal/api/matrix_test.go` and `internal/ui/access_test.go`, the isolation of scopes in `internal/securitytest/`, scripts in `internal/ui/security/xss_test.go` and `accounts_test.go` with `testdata/security/xss/`, SQL injection in `internal/query/sqlgen/sqlgen_test.go` with `testdata/query/injection.txt` for both dialects, headers in `internal/ui/`, and sign-in abuse and forms of other sites in `internal/ui/security/signin_test.go`
- [ ] T092 [US1] Run `make test STRICT=1` offline (`unshare -rn`) on the reference machine, check it finishes under 15 minutes with zero skipped suites (SC-001), and record the time in `docs/en/testing/running-tests.md` and `docs/es/testing/running-tests.md`

### User Story 3 – completion

- [ ] T093 [US3] Add the `rows` output to the synthetic generator and the 30-day search data set builder (R-18; data-model.md Benchmark profile.dataset) loading with `COPY` or batched inserts. Waits for 003. In `internal/synth/rows.go` and `tools/bench/dataset.go`
- [ ] T094 [US3] Add the collector system profiles: sustained load at 5,000 concurrent and 50 new calls/s under a 2 vCPU / 4 GB cgroup with zero drops (002, 003); live latency from capture timestamp to SSE receipt (005); open call p95 and 1-day search p95 on the data set (003, 004); idle collector RSS. In `tools/bench/collector.go`, `tools/bench/live.go` and `tools/bench/search.go`
- [ ] T095 [US3] Run `make bench` on the reference machine and commit the first release report pair under `bench/reports/`

### User Story 4 – completion

- [ ] T096 [US4] Implement `tools/quickstarttest` and `make test-quickstart`: extract `<!-- test: quickstart step=N -->` blocks in order and run them in a disposable Debian container with Docker-in-Docker, local registry and HTTP mirror through `AZTARN_REGISTRY` and `AZTARN_DOWNLOAD_BASE` (R-15). Waits for 011. In `tools/quickstarttest/main.go`
- [ ] T097 [US4] Add the API reference generator from the committed OpenAPI document. Waits for 004. In `tools/docgen/api.go`
- [ ] T098 [US4] Implement `tools/screenshots` and `make screenshots` on the e2e harness, writing `docs/{en,es}/images/*.png` in both locales. Waits for 005 and T090. In `tools/screenshots/main.go`
- [ ] T099 [P] [US4] Complete sections 1–3 (Overview with Mermaid architecture and data-flow diagrams and the authorship line, Concepts, Quick start with test markers) in both languages under `docs/en/` and `docs/es/`
- [ ] T100 [P] [US4] Complete sections 4–5 (Installation for server, agent, heplify and standalone; configuration reference pages) in both languages under `docs/en/` and `docs/es/`
- [ ] T101 [P] [US4] Complete sections 6–7 (User guide for every screen, search language, call detail, exports, capture and listening; Administration) in both languages under `docs/en/` and `docs/es/`
- [ ] T102 [P] [US4] Complete sections 8–9 (Operations, including troubleshooting by symptom and sizing with measured numbers; Security, including the threat model and the firewall guide) in both languages under `docs/en/` and `docs/es/`
- [ ] T103 [P] [US4] Complete sections 10, 12 and 13 (Integrations; the release, reproducibility, signing and licensing pages of section 12; Glossary and FAQ) in both languages under `docs/en/` and `docs/es/`
- [ ] T104 [US4] Remove every remaining `status: stub`, run `make check STRICT_REQ=1`, and fix any parity, link, vocabulary, drift or coverage failure (SC-002, SC-003)

---

## Phase 8: Polish & Cross-Cutting Concerns

- [ ] T105 [P] Write `docs/en/testing/prerequisites.md` and `docs/es/testing/prerequisites.md` (the page every skip message points to) with the exact commands for each PostgreSQL option, Chromium and user namespaces
- [ ] T106 Run quickstart Scenarios 1, 2, 3 (regression part), 4 (failure table, on a scratch branch) and 5 on a clean clone and fix any command that does not work as written, in `specs/012-quality-docs-testing/quickstart.md`
- [ ] T107 Run `make check` and `make test STRICT=1` on a clean clone after the foundation pass, and move the specification status to `Implemented` only after the completion pass, in `specs/012-quality-docs-testing/spec.md`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies.
- **Foundational (Phase 2)**: After Setup. Blocks every story.
- **US1, US2, US3, US4 foundation (Phases 3–6)**: After Foundational. They can run in parallel with these links:
  - T052 (anonymizer equivalence) uses the golden runner from T040 (US1).
  - T054 (replay on an interface) uses the namespace helper from T042 (US1).
  - T087 (Mermaid) uses its own minimal browser launcher; the full e2e harness is T090.
- **Feature 001 may start** when Phases 1–6 are complete.
- **Completion pass (Phase 7)**: Each task after the feature it names (002, 003, 004, 005, 008, 011).
- **Polish (Phase 8)**: T105 and T106 after the foundation pass; T107 as written.

### User Story Dependencies

```text
Setup → Foundational ─┬─> US1 (harness, golden, fuzz) ─┐
                      ├─> US2 (anonymize, replay)  ────┤ (T052→T040, T054→T042)
                      ├─> US3 (bench)                  ├─> foundation done → 001 … 011 → Phase 7 → Polish
                      └─> US4 (docs, checks)       ────┘
```

### Within Each User Story

- Tests first, failing before the implementation.
- Libraries before tools, tools before Makefile wiring.

### Parallel Opportunities

- Setup: T003, T004, T005 and T007 together; T006 after T005.
- Foundational: all tests T008–T014 and T015–T016 together; implementations T017–T023 and T025–T026 together.
- US1 tests T027–T036 together; T042–T045 and T047 together.
- US2 tests T049–T057 together.
- US3 tests T067–T070 together; T071 and T072 together.
- US4 tests T077–T080 and T081 together; T088 and T089 together.
- Completion docs T099–T103 together.

---

## Parallel Example: User Story 2

```bash
# Tests first:
Task: "Fixture identifiers.pcapng and identifiers.txt via internal/anonymize/testdata_gen_test.go"
Task: "Anonymizer tests in internal/anonymize/anonymize_test.go"
Task: "Replay tests in internal/replay/replay_test.go"
Task: "Synthetic generator tests in internal/synth/synth_test.go"
Task: "Email scan tests in tools/check/emails_test.go"

# Then independent implementations:
Task: "Synthetic generator in internal/synth/synth.go"
Task: "Email scan sub-check in tools/check/emails.go"
```

---

## Implementation Strategy

### MVP First (User Story 1)

1. Phases 1 and 2.
2. Phase 3 (US1): `make test` with summary, requirement coverage and golden runner.
3. **Stop and validate**: quickstart Scenario 1, except the e2e suite.

### Foundation pass (what 001 needs)

Phases 1–6 in order US1 → US2 → US3 → US4, or in parallel with the links above. Feature 001 needs, in particular: `internal/{clock,pcapio,netpkt,hep,golden,errcode,i18n,testkit}`, `tools/{testrun,reqcov,fuzzall,bench,check,docgen}`, `make golden-add`, `aztarn replay --iface` and the documentation map.

### Completion pass

Phase 7 task by task as features 002–011 land, then Phase 8.

---

## Notes

- [P] tasks touch different files and have no dependency on incomplete tasks.
- The message catalog location (`internal/i18n/catalog/{en,es}.yaml`, T019) is a decision taken here because the plan does not name one; later features, including 001, use it.
- `aztarn replay --agent` stays at exit code 6 until 001 replaces the placeholder.
- Commit after each task or logical group, with Conventional Commits messages.
