# Implementation Plan: Test Strategy and Documentation Set

**Branch**: `012-quality-docs-testing` | **Date**: 2026-12-19 | **Spec**: [spec.md](./spec.md)

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

Feature 012 sets up the shared quality and documentation layer that every other feature plugs into. It is built in two passes (see `specs/README.md`): first a **foundation pass**, before feature 001, then a **completion pass** at the end.

The foundation pass delivers:

- The Go repository layout and a `Makefile` with `test`, `check`, `fuzz`, `bench`, `docs` and `golden-add`. Feature 011 later adds the release targets to the same Makefile.
- A suite orchestrator that runs `go test -json` per suite. Suites are separated by build tags. It writes one summary with counts per suite and per requirement ID.
- The golden corpus format, plus a runner that compares results through stages. Each stage is registered by the feature that implements it.
- `aztarn anonymize` and `aztarn replay`. Both are pure Go with a small in-house pcap/pcapng and IP/UDP/TCP codec, and are part of the single binary.
- Native Go fuzzing driven by a small orchestrator.
- A benchmark runner that checks constitution budgets from `bench/budgets.yaml` and compares against the previous release's report.
- The documentation skeleton under `docs/en` and `docs/es`, driven by one documentation map (`docs/map.yaml`). It includes generators for the configuration, metrics, error-code and API references, and a static site builder (goldmark, with Mermaid diagrams rendered at build time).
- `make check` sub-checks: language parity, links, drift in generated files, email scan of tree and history, requirement coverage, unreviewed golden cases, and a ban on sleeps in tests.

The completion pass fills in the full documentation map, the security test corpora, system benchmarks, the automated quick start test and the screenshots.

## Technical Context

**Language/Version**: Go 1.27 (current stable at planning time), pinned through the `toolchain` line in `go.mod`. `CGO_ENABLED=0` for every product build. CGO is allowed only for the optional `make test-race` (the race detector needs it). Shell scripts (POSIX `sh`) appear only where the constitution allows them.

**Primary Dependencies** (product module; every license is on the accepted list):
- `go.yaml.in/yaml/v3` (MIT/Apache-2.0): canonical YAML for golden expected files, budgets and the documentation map. The configuration format uses it too.
- `github.com/jackc/pgx/v5` (MIT): PostgreSQL storage contract tests (shared with 003).
- `modernc.org/sqlite` (BSD-3-Clause): SQLite contract tests (shared with 003).
- `github.com/yuin/goldmark` (MIT): Markdown to HTML for `make docs`, and Markdown parsing for the parity and link checks.
- `github.com/chromedp/chromedp` (MIT): headless browser end-to-end tests, screenshots, and rendering Mermaid to SVG at build time. Test-only and tools-only, so it never ends up in the binary.
- `golang.org/x/perf` (BSD-3-Clause): parsing benchmark output and statistics.
- Third-party developer tools (govulncheck, staticcheck, golangci-lint, gofumpt) are pinned in a separate module, `tools/devtools/go.mod`, so they stay out of the product dependency tree, SBOM and license scope.

**Storage**: Files only for this feature: `testdata/golden/`, `bench/reports/`, `build/` (ignored). The contract test harnesses start disposable PostgreSQL 14+ clusters and SQLite files.

**Testing**: `go test` with suite build tags (`golden`, `storage`, `integration`, `e2e`, `security`). Native Go fuzzing (`FuzzXxx`) and Go benchmarks (`BenchmarkXxx`). Tests carry `// Requirements:` annotations, which `tools/reqcov` reads.

**Target Platform**: Linux amd64/arm64 for running every suite, because AF_PACKET and network namespaces are Linux-only. On Windows and macOS, the docs, unit and golden suites run natively; the full suite runs in WSL2 or a Linux VM. This is documented in the Testing section of the docs.

**Project Type**: A single Go module that builds one CLI binary (`cmd/aztarn`), plus repository tooling under `tools/` and the documentation under `docs/`.

**Performance Goals**: `make test` finishes in under 15 minutes on the reference machine (SC-001). `make check` finishes in under 3 minutes (excluding the vulnerability DB refresh). The anonymizer handles at least 50 MB of capture per minute. Benchmark runs are repeatable: the variation between runs of system benchmarks stays at or below 5% on the reference machine, which makes a 10% regression threshold meaningful.

**Constraints**:
- `make test` runs offline. Its prerequisites (Go toolchain, module cache, PostgreSQL binaries or a pre-pulled pinned image, Chromium) are documented and checked up front by `make doctor`.
- No `time.Sleep` for synchronization in tests; a fake clock is used instead.
- A suite that is skipped because of missing privileges says so loudly in the summary and never skips silently.
- No CI files. No external services. Golden captures are stored uncompressed (so the email scan can read them), with a limit of 2 MB per case.

**Scale/Scope**: Requirement coverage over 14 specifications (246 FR IDs today). Golden corpus starts with around 10 cases in the foundation pass and grows with each feature. Documentation covers 13 sections in 2 languages (about 70 pages per language at completion). The search benchmark data set has 30 daily partitions; the queried day holds 2.4 million call rows.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | Golden expected files hold causal order, corrections with their source and magnitude, and probable links with confidence values. The anonymizer keeps relative timing exactly; any global time shift applies to every packet equally, so clock offsets between nodes are preserved. It never invents packets. | Pass |
| II | Edge Processing / Minimal Footprint | `make bench` enforces the agent budgets (CPU, RSS, zero disk writes, network per call) by measuring the real process at defined rates. The anonymizer zeroes RTP payload by default, so audio never enters the corpus. | Pass |
| III | Bounded Everything | The anonymizer, replay and generator have explicit limits: 2 MB per golden capture, an IPv4 pool limit that fails clearly when exceeded, and a bounded reassembly buffer. The benchmark checks the drop counters exposed under load. | Pass |
| IV | Secure by Design | FR-006 security suites: authorization matrix, scope isolation, XSS through SIP fields, SQL injection through the search language, headers, CSRF, login abuse, govulncheck. Every network parser gets a fuzz target, and `make check` fails if a parser package has none. | Pass |
| V | Write Once, Read Cheap | The search and open-call benchmarks run against a generated data set with daily partitions and verify the access paths stated in the constitution. This feature adds no storage design of its own. | Pass |
| VI | Test-First with Golden Captures | This feature implements the principle itself: the golden corpus, `golden-add` with a review gate, fuzz findings turned into committed corpus entries, benchmark budgets, and requirement coverage. Its own tools (anonymizer, checks, reqcov) are developed test-first. | Pass |
| VII | One Language, One Binary | Everything is Go: tools, docs site generator, browser tests through chromedp. No Node, Python or Rust. Mermaid's JavaScript runs only inside the headless browser at build time and never in the product or in the generated site; constitution 1.0.2 lists such pinned build-time assets as allowed non-Go code. `anonymize` and `replay` are subcommands of the single binary. | Pass |
| VIII | English First, Localized Always | Docs are written in English with complete Spanish counterparts, and parity is enforced by checks. Generated references take their Spanish text from the message catalogs. Error codes are documented in both languages. | Pass |
| IX | Configurable with Safe Defaults | Thresholds have defaults in versioned files: `bench/budgets.yaml`, the regression threshold (`BENCH_REGRESSION=10%`), `FUZZTIME`. The configuration reference is generated from code, including default and reload behavior for every key. | Pass |
| X | Documentation Is Part of Done | The documentation map, parity, links, generated-reference drift and the automated quick start test turn this principle into checks that can fail. | Pass |
| XI | Simplicity and Deferred Options | No docs framework, no test framework, no gopacket: small in-house codecs and orchestrators instead. Golden stages and benchmark profiles are interfaces that each feature fills in. The quick start test and system benchmarks are separate targets, not part of `make test`. | Pass |
| XII | Neutral and Independent | Email scan of the tree, including binary captures, and of branch history (FR-015). Anonymized values come only from RFC 5737, 2001:db8::/32, example domains and fictitious numbers. The reference hardware is described by class, without vendor names. SPDX headers go on every new file. An optional private denylist is kept outside the repository. | Pass |
| XIII | Observable Itself | System benchmarks read the self metrics (queues, drops, latencies) from the components and include them in the report. The metrics reference is generated, and `make check` verifies that every metric is documented. | Pass |
| XIV | Measure, Explain, Never Decide | Golden expected findings are stored per analysis profile, including Conservative, so false positives can be tested (006 SC-001). Benchmark and test reports state measured value, threshold and result, without judging. | Pass |
| XV | Professional Vocabulary | The glossary is generated from `docs/speckit/terminology.md`. A docs lint flags banned words ("verdict", "bad", "healthy", "problem", …) in `docs/`. | Pass |

**Gate result (pre-research)**: PASS. Two points needed a decision and were resolved in research.md (R-13 and R-17). Neither is a violation:
1. FR-015's allowlist does not include `git@github.com`, which the existing pre-commit hook accepts. Decision: one shared allowlist file used by both the hooks and `make check`, keeping `git@github.com` because it is an SSH remote, not a personal address. This is recorded as a clarification to add to the spec.
2. FR-007 says "make check MUST report requirements without tests", but the constitution also requires `make check` to pass before merge, and most specifications are not implemented yet. Decision: enforcement follows each specification's `Status` field, and strict mode is used for releases.

**Gate result (post-design)**: PASS. The design adds no new runtime, no CI and no non-Go product code. Every new dependency is on the accepted license list, and the tooling modules are kept separate from the product module.

## Project Structure

### Documentation (this feature)

```text
specs/012-quality-docs-testing/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-20
├── data-model.md        # Phase 1: entities and file schemas
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── cli.md               # aztarn anonymize / aztarn replay
│   ├── make-targets.md      # Makefile targets, variables, exit codes
│   ├── golden-case.md       # testdata/golden/<case>/ layout and schemas
│   ├── reports.md           # test report, bench report, budgets, reference profile
│   └── docs-conventions.md  # docs/map.yaml, front matter, annotations, generated files
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
cmd/aztarn/                 # single binary entry point (subcommands registered by features)
internal/
├── cli/                    # subcommand wiring; anonymize and replay commands
├── i18n/                   # message catalogs catalog/{en,es}.yaml (embedded), lookup with fallback
├── clock/                  # Clock interface, real and fake (manual advance) implementations
├── pcapio/                 # pcap + pcapng reader/writer (pure Go, streaming)
├── netpkt/                 # Ethernet/VLAN/IPv4/IPv6/UDP/TCP decode+encode, checksums, IPv4 reassembly
├── hep/                    # HEP v2/v3 encode/decode (decode reused by 002)
├── anonymize/              # identifier discovery, mapping, SIP/SDP/RTCP/HEP rewriting, verifier
├── replay/                 # pacing (speed, max), sinks: interface (AF_PACKET), HEP, agent (from 001)
├── synth/                  # synthetic traffic generator (call mix profiles, deterministic seed)
├── golden/                 # case loader, canonical YAML, stage registry, ladder renderer, diff
├── errcode/                # AZ-NNNN registry (catalog keys); blocks per spec: AZ-(900+100·NNN) to +99
├── securitytest/           # completion pass: authz, scope, XSS, SQLi, headers, CSRF, login abuse suites
└── testkit/                # pg + sqlite harnesses, netns re-exec helper, test PKI, browser harness
tools/                      # repository tooling (main module; never linked into the binary)
├── testrun/                # suite orchestration, go test -json aggregation, summary + JSON report
├── reqcov/                 # requirement catalog from specs/*/spec.md + test annotations
├── check/                  # make check sub-checks (emails, docs, links, drift, golden, sleeps, parsers-fuzzed, licenses, translations, names)
├── doctor/                 # make doctor: prerequisite checks with fixes
├── goldenadd/              # make golden-add: run stages, write expected files, mark unreviewed
├── docgen/                 # config/metrics/error-code/API/glossary reference generators
├── docsite/                # static site builder (goldmark, nav from docs/map.yaml, Mermaid→SVG)
├── fuzzall/                # enumerate and run all Fuzz targets for FUZZTIME each
├── bench/                  # micro + system benchmark runner, budget compare, reports
├── screenshots/            # chromedp screenshots from the e2e environment, en + es
├── quickstarttest/         # extracts and runs annotated quick start commands in a disposable env
└── devtools/go.mod         # separate module pinning third-party dev tools
testdata/
├── golden/<case>/          # capture.pcapng, case.yaml, expected/*.yaml
├── security/{xss,sqli,authz}/
└── synth/profiles/
bench/
├── budgets.yaml            # constitution budgets, machine-readable
├── profiles/reference.yaml # reference hardware class + rates
└── reports/                # committed release reports (vX.Y.Z.json + .md)
docs/
├── map.yaml                # documentation map (single source for FR-010 sections and nav)
├── en/  es/                # identical structure; reference/ subtree is generated
├── speckit/  design/       # existing internal docs (excluded from parity)
.githooks/allowed-emails    # shared allowlist for hooks and make check
Makefile
```

**Structure Decision**: A single Go module with product code under `internal/` and one `cmd/aztarn`. Repository tools live in `tools/` inside the same module, so `docgen` can import the configuration, metrics and error-code registries without exposing developer commands in the shipped binary. Third-party developer tools are in their own module (`tools/devtools`) so the product's SBOM and license check cover only shipped code. Tests sit next to the code they verify (Go convention), with suite membership expressed through build tags, not directories.

## Complexity Tracking

No constitution violations. Nothing to justify.
