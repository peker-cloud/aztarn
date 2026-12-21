# Feature Specification: Test Strategy and Documentation Set

**Feature Branch**: `012-quality-docs-testing`
**Created**: 2026-12-19
**Status**: Implementing
**Input**: A complete, repeatable test strategy (golden captures, fuzzing, integration, end-to-end, load, resource benchmarks, security tests) and a complete documentation set in English and Spanish covering how Aztarn works, how to deploy, operate, secure, test and release it.

## Context

Constitution Principles VI (Test-First with Golden Captures) and X (Documentation Is Part of Done) apply to every feature. This specification defines the shared test infrastructure and the documentation structure that other specifications contribute to. It is implemented first in skeleton form and grows with each feature.

Related specifications: all.

## Clarifications

### Session 2026-12-21

- Q: Is `git@github.com` allowed by the email scan? → A: Yes. It is an SSH remote, not a personal address; the hooks already allow it (FR-015).
- Q: When does missing requirement coverage fail `make check`? → A: Only for specifications whose status is `Implementing` or `Implemented`; `STRICT_REQ=1` (used for releases) enforces it for every specification (FR-007).
- Q: Is the automated quick start test part of the offline `make test`? → A: No. It runs as `make test-quickstart`, a release gate that needs a local registry and mirror (SC-004).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - One command proves the system works (Priority: P1)

A contributor clones the repository and runs `make test`. Unit, golden-capture, integration (with disposable PostgreSQL) and end-to-end tests run and report clearly what passed and failed, without external services or internet.

**Why this priority**: Without a reliable test harness, nothing else can be trusted.

**Independent Test**: Run `make test` on a clean machine with only the documented prerequisites; verify completion and a summary report.

**Acceptance Scenarios**:

1. **Given** a clean checkout and the documented prerequisites, **When** `make test` runs, **Then** all suites execute offline and produce a summary with counts per suite and per requirement ID.
2. **Given** a failing golden case, **When** tests run, **Then** the failure shows the expected versus actual call flow and counters in a readable diff.

---

### User Story 2 - Golden captures from real traffic, safely (Priority: P1)

An engineer captures a real call under investigation, runs `aztarn anonymize` on the pcap, which replaces numbers, IPs, hostnames, user names and other identifiers consistently while keeping structure and timing, reviews it, and adds it to the golden corpus with its expected results.

**Why this priority**: Real-world cases are the source of truth (Principle VI), and they must not leak private data (Principle XII).

**Independent Test**: Anonymize a capture containing known identifiers; verify none survive, structure and call assembly results are unchanged, and the mapping is consistent across packets.

**Acceptance Scenarios**:

1. **Given** a capture with phone numbers, IPs, domains and SIP user names, **When** anonymized, **Then** all are replaced with consistent synthetic values from documentation ranges, and SIP lengths and checksums are recomputed so the capture remains valid.
2. **Given** an anonymized capture, **When** the engineer runs `make golden-add`, **Then** expected results are generated for review and stored next to the capture.

---

### User Story 3 - Performance and resource budgets are enforced (Priority: P1)

Before a release, the maintainer runs `make bench`. It replays captures at configured rates against the agent and collector, measures CPU, memory, latency and throughput, and fails if any budget in the constitution is missed.

**Why this priority**: Budgets are requirements (Principle II).

**Independent Test**: Run benchmarks on the documented reference hardware; verify measured values are reported and compared to budgets.

**Acceptance Scenarios**:

1. **Given** the reference hardware profile, **When** `make bench` runs, **Then** a report lists each budget, its measured value and pass or fail.
2. **Given** a regression above a threshold relative to the previous release's report, **When** benchmarks run, **Then** the regression is flagged even if the absolute budget still passes.

---

### User Story 4 - Find the answer in the docs (Priority: P1)

An operator wants to know how to add a heplify node on Windows, why a call shows "+4 ms", how to restrict the UI to a VPN, or how to restore a backup. Each answer is in the documentation, in English and Spanish, with working commands.

**Why this priority**: Principle X; the maintainer does not plan to provide personal support.

**Independent Test**: A documentation review checklist per section, a link checker, and an automated test that executes the commands in the installation quick start in a disposable environment.

**Acceptance Scenarios**:

1. **Given** the documentation site generated by `make docs`, **When** an operator navigates it, **Then** every topic in the documentation map below exists in English and Spanish.
2. **Given** the quick start, **When** its commands are executed in a clean test environment, **Then** they succeed as written.

### Edge Cases

- Tests needing privileges (packet capture): run in an isolated network namespace or container with the capability; skipped with a clear message when unavailable, never silently.
- Flaky timing tests: deterministic clocks and replay at controlled speeds; no sleeps for synchronization.
- Documentation drift: configuration and API references are generated from code and checked by `make check`.

## Requirements *(mandatory)*

### Functional Requirements

**Test infrastructure**

- **FR-001**: `make test` MUST run offline: unit tests, golden-capture tests, storage contract tests (PostgreSQL in a disposable container or local binary, and SQLite), integration tests (agent to collector over real TLS in a network namespace), and browser end-to-end tests (headless).
- **FR-002**: The golden corpus MUST live in `testdata/golden/`, one directory per case with the capture, expected call assembly (ordered hops, merged duplicates, corrections), expected counters, expected measurements and findings per analysis profile, expected correlation, and a short description. Expected files MUST be reviewed text formats.
- **FR-003**: The binary MUST include `aztarn anonymize` (consistent pseudonymization of numbers, IPs, domains, user names, tags and Call-IDs with valid recomputed lengths and checksums) and `aztarn replay` (replay a capture at a chosen speed into a network namespace or directly to a collector as an agent or HEP source).
- **FR-004**: `make fuzz` MUST run every fuzz target for a configurable duration; findings MUST become regression tests.
- **FR-005**: `make bench` MUST run micro-benchmarks (packet path, parsers, compression, ordering) and system benchmarks (agent resource usage at defined rates, collector sustained load, search latency on a generated 30-day data set), compare against constitution budgets and the previous report, and write a machine-readable and a human-readable report.
- **FR-006**: Security tests MUST include: authorization matrix, scope isolation, XSS corpus through SIP fields, SQL injection corpus for the search language, security header checks, CSRF checks, login abuse tests, and dependency vulnerability scanning.
- **FR-007**: Every functional requirement (FR-xxx in any specification) MUST be referenced by at least one test; `make check` MUST report requirements without tests, and MUST fail for specifications whose status is `Implementing` or `Implemented` (for every specification in release mode).
- **FR-008**: Load-test data generators MUST produce realistic synthetic traffic (call mix, durations, failures, quality issues, non-INVITE noise) at configurable scale.

**Documentation set**

- **FR-009**: Documentation MUST be written in Markdown under `docs/en/` and `docs/es/` with identical structure, plus `README.md` (English) and `README.es.md` (Spanish) at the root; `make docs` MUST build a static documentation site embedded or published with releases.
- **FR-010**: The documentation map MUST include at least:
  1. Overview: what Aztarn is, architecture with diagrams, how data flows from the wire to the screen.
  2. Concepts: calls, legs, hops, capture points, clock correction, causal ordering, quality sources and standard metrics, analysis rules, profiles, findings and assistance levels, correlation methods, aggregates.
  3. Quick start: server with Docker Compose, first login, first agent, first heplify node.
  4. Installation: server (Compose, external database, offline), agent (script, packages, Ansible), heplify (Linux, Windows), standalone mode.
  5. Configuration reference: generated from code, every key with type, default, description and reload behavior.
  6. User guide: each screen, search language, deep search, call detail and ladder reading, exports and evidence packages, on-demand capture and live audio monitoring.
  7. Administration: users, roles, scopes and tenants, SSO, tokens, nodes and enrollment, trunks and normalization, correlation settings, retention and archive, alerts and destinations.
  8. Operations: monitoring Aztarn itself, metrics reference, Grafana dashboards, capacity planning and sizing with measured numbers, database tuning for small hosts, backup and restore, upgrade and rollback, troubleshooting by symptom (no data, drops, misordered messages, clock warnings, missing RTCP, slow search, disk full).
  9. Security: threat model, architecture without inbound on agents, hardening guide, firewall guide with nftables and iptables examples and verification commands, maximum reduction mode, audit log, reporting vulnerabilities.
  10. Integrations: HEP sources (heplify, Asterisk, Kamailio, rtpengine), Homer coexistence and migration, Prometheus and Grafana, Alertmanager, Zabbix, webhooks, external correlation sources, API guide and OpenAPI reference.
  11. Testing: how to run each suite, golden corpus and how to add cases, anonymization, fuzzing, benchmarks and the reference hardware, interpreting reports.
  12. Development and release: repository layout, coding standards, Conventional Commits, automatic versioning and changelog, Spec Kit workflow used in the repository, translations, manual release process, reproducible builds, signing keys, and licensing (what AGPL-3.0 asks of operators and forks, `server.source_url`, SPDX headers, accepted dependency licenses).
  13. Glossary based on `docs/speckit/terminology.md`, and FAQ (only for genuinely frequent questions).
- **FR-011**: Configuration and API references MUST be generated from code; error codes MUST have a generated catalog with explanations in both languages.
- **FR-012**: Diagrams MUST be text-based (for example Mermaid) and committed with the docs; screenshots MUST be regenerated by an automated script from the end-to-end test environment in both languages.
- **FR-013**: `make check` MUST verify: identical structure between `docs/en` and `docs/es`, no broken internal links, every configuration key documented, every error code documented, every metric documented.
- **FR-014**: The documentation MUST credit the author as Benjamín Peker, https://peker.cloud, and MUST NOT name companies, customers or private environments.
- **FR-015**: `make check` MUST scan the whole tree (including golden captures and fixtures) and the commit history of the current branch for email addresses other than GitHub no-reply addresses, `noreply@anthropic.com`, `example.com`, `example.org` or `example.net` addresses and the SSH remote form `git@github.com`, and fail if any is found. The git hooks in `.githooks/` MUST stay in place and be documented in the contributing guide.

### Key Entities

- **Golden case**, **Fuzz target**, **Benchmark profile** (reference hardware, rates, budgets), **Benchmark report**, **Documentation page** (language, section, source of generated content).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: `make test` completes offline on the reference machine in under 15 minutes, with zero skipped suites when prerequisites are met.
- **SC-002**: 100% of functional requirements across specifications are referenced by at least one test.
- **SC-003**: Documentation structure parity between English and Spanish is 100%; zero broken links; zero undocumented configuration keys, error codes or metrics.
- **SC-004**: The quick start commands succeed as written in a clean environment (automated).
- **SC-005**: Anonymized golden captures contain zero original identifiers (verified by a scanner with the original identifiers as input during the anonymization test).

## Testing Requirements

- This specification is itself verified by the `make check` documentation and requirement-coverage checks and by running every suite in a clean environment.

## Documentation Requirements

- As defined in FR-009 to FR-014.

## Delivery Passes

This feature is built in two passes (see `specs/README.md`). The requirements below can only be tested once later features exist, so they belong to the **completion pass**. Until this specification's status is `Implemented`, requirement coverage reports them as `pending` instead of `uncovered`:

- FR-001: the browser end-to-end suite (needs 005); the other suites belong to the foundation pass.
- FR-006: security tests (need 004, 005 and 008); dependency vulnerability scanning belongs to the foundation pass.
- FR-012: screenshots (need 005); text diagrams belong to the foundation pass.

## Assumptions

- The reference hardware for benchmarks is documented (CPU model class, cores, memory, disk type) and used consistently across releases.

## Out of Scope

- Hosting a public documentation website (the generated site ships with releases; hosting is optional).
