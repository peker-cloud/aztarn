# Aztarn Constitution

Aztarn is an open-source tool for monitoring SIP calls, live and historically: call flows in the exact order they happened, per-direction RTP counters while the call is in progress, RTCP quality reports, fast search, alerts and evidence export. It is the successor in spirit to Homer and the web evolution of sngrep.

This constitution defines the non-negotiable principles, constraints and quality gates for every specification, plan, task and line of code in this repository. When a plan or implementation conflicts with this document, this document wins.

---

## Core Principles

### I. Trace Fidelity

The product exists to show what really happened on the wire. Every feature MUST preserve the truth of the trace.

- Call flows MUST be ordered causally first (a response after its request, matched by Via branch and CSeq; ACK after the 2xx it acknowledges; BYE after establishment) and by corrected timestamp second. Timestamps only break ties.
- Timestamps MUST come from the capture point (kernel capture time on agents, HEP timestamps otherwise), never from the time a message was processed.
- Any time correction (clock offset) MUST be visible in the UI and in exports, with its source (measured or estimated) and magnitude.
- Probabilistic results (for example, legs joined by similarity) MUST be labeled as probable, show a confidence value, and never be presented as certain.
- The system MUST NOT invent data. When something is unknown (missing RTCP, no media seen), it is shown as unknown, not as zero or as within threshold.
- Raw SIP is stored exactly as captured. Numbers and identifiers are never masked or altered.

### II. Edge Processing and Minimal Footprint

Heavy work happens where the packets are. The central components receive less, already-digested data.

- Agents parse SIP and SDP, follow only the RTP flows announced in SDP, count and measure RTP, parse RTCP and send compact batched summaries. Agents MUST NOT forward RTP payload except for explicit, bounded on-demand capture or live listening.
- Packet filtering MUST happen in the kernel. RTP MUST reach user space truncated to its headers, with two bounded exceptions: packets of calls under an explicit on-demand capture or live listening, and the packets needed to compute a payload fingerprint for leg correlation, which are hashed in place and never stored or forwarded: the first packets of a new flow, and, when a new flow starts, the next packets of flows already in progress through the same host. Both exceptions MUST be limited in count and time and selected in the kernel filter.
- The agent runs on production telephony hosts. Under any pressure (CPU, memory, network, collector outage) the agent MUST drop monitoring data and record the drop, and MUST NEVER degrade the host or the telephony service.
- Resource budgets in the "Performance and Resource Budgets" section are requirements, not aspirations. A phase that misses them is not done.

### III. Bounded Everything

Nothing in the system may grow without a limit.

- Every queue, buffer, cache, map of active calls, map of followed flows, message size, reassembly buffer, batch, export, search, deep search and API response MUST have a configured upper bound with a safe default.
- When a bound is reached, the system MUST degrade predictably (drop oldest, reject, truncate) and expose a counter for it.
- Every search MUST carry a time range, pagination and a server-side timeout. No query may scan unbounded data.
- Disk usage MUST be bounded by retention and quotas. The agent writes nothing to disk in normal operation, except its own credentials at enrollment and certificate renewal and the quota-limited files of an on-demand capture.

### IV. Secure by Design

Aztarn ingests hostile traffic and holds sensitive data. Security is a design constraint, not a feature.

- **Zero inbound on agents.** Agents MUST NOT listen on any network socket. They only open an outbound mutual-TLS connection to the collector. Local status is available only through a Unix socket restricted by file permissions.
- **Closed command set.** The only instructions an agent accepts are: start or stop a bounded on-demand RTP capture, and start or stop a bounded live audio forward. Both travel over the agent's own outbound connection, are typed, limited in time and size, and can be disabled entirely in the agent's local configuration. Agents MUST NOT execute commands, read arbitrary files, update themselves over the network or accept configuration pushes.
- **Untrusted input everywhere.** SIP, SDP, RTP, RTCP, HEP and every user input are hostile until parsed with strict limits. Parsers MUST be fuzzed.
- **Web safety.** All captured content MUST be rendered as escaped text (SIP display names and headers are a known XSS vector). Strict Content Security Policy without inline scripts. Parameterized SQL only; the search language compiles to parameters, never to concatenated SQL.
- **Least privilege.** Agents run with only the capture capability. The collector runs with no capabilities. Database roles are separated by function (insert-only writer, read-only reader, migration owner). Containers run as non-root with read-only filesystems.
- **Authorization on the server.** Every endpoint, live stream and export checks permission and data scope on the server.
- **Auditability.** Logins, searches, exports, listening, captures and configuration or permission changes are recorded in an append-only audit log.
- **Supply chain.** Minimal dependencies, pinned versions, vulnerability scanning on every build, SBOM and signed artifacts for every release.

### V. Write Once, Read Cheap

Storage is designed so that writing is sequential and searching never touches raw data unnecessarily.

- One searchable row per call plus one compressed detail block per call (raw SIP messages, RTCP reports, RTP series). Searches read rows; opening a call reads one row and one block.
- Data is insert-only. Calls are written once, when they close. Calls in progress live in memory only.
- Data is partitioned by day. Retention is applied by dropping whole partitions or files, never by row deletes.
- Long-range questions are answered from pre-aggregated per-minute statistics computed by the collector, not from raw rows.
- Writes are batched. Indexes are kept to the minimum that the search features need.

### VI. Test-First with Golden Captures

- Tests are written before or together with the code they verify, and MUST fail before the implementation makes them pass.
- A corpus of real, anonymized "golden" captures is the source of truth for call assembly, ordering, correlation, quality metrics and findings. Every bug found in the field becomes a golden case before it is fixed.
- Every parser exposed to network input has a fuzz target.
- Resource budgets are enforced by repeatable benchmarks. Search and ingest performance are enforced by load tests.
- `make check` and `make test` MUST pass before any change is merged.

### VII. One Language, One Binary

- All product code is Go, built as a single static binary without CGO, containing the agent, the collector, the standalone mode and the embedded web UI.
- The web UI uses server-rendered HTML with minimal JavaScript and no build step. No frontend framework that requires a bundler.
- The only non-Go code allowed is: SQL migrations, shell and PowerShell install scripts, Ansible content, the repository's git hooks in `.githooks/`, plain JavaScript and CSS for the web UI without a build step (see Technology Constraints), pinned third-party assets used only at build or test time that never ship in the binary or in the generated documentation site (for example a diagram renderer whose output is static SVG), and, only if approved under Principle XI, a small eBPF program in C.
- Rust, Python and other runtimes are not part of the product.

### VIII. English First, Localized Always

- Code, identifiers, comments, configuration keys, logs, API, error messages, UI and documentation are written in English.
- Every user-facing string is externalized to message catalogs. Spanish is the first complete translation. Missing keys fail the build.
- Logs and API responses stay in English. Every error has a stable code (for example `AZ-1043`) in addition to its translated text.
- Dates, times and numbers follow the user's locale. Technical tokens (SIP methods, headers, response codes, metric names) are never translated.

### IX. Configurable with Safe Defaults

- Every behavior that an operator may reasonably want to change (retention per data type, archive on/off and contents, capture interfaces and ports, limits, flush intervals, correlation methods, thresholds, alert rules, resources) is configurable.
- Configuration lives in one YAML file per binary, every key can be overridden by an environment variable, configuration is validated at startup (`--check-config`), and safe parameters reload on `SIGHUP`.
- One exception: definitions that people tune while they look at calls (analysis rules, profiles, thresholds and scope overrides, trunks, destination groups, number normalization, and the methods, headers, thresholds and weights of leg correlation), alert rules and silences, and who may do what (accounts, roles, limits, tenants, API tokens, the mapping of provider groups, and what a person can open with a token) are changed in the UI and the API. They require a permission, are validated, audited and backed up, and are readable and writable as one document through the API. A setting has one home: it is never in both places.
- Defaults are conservative, secure and documented. A fresh install works without editing configuration beyond what the installer generates.

### X. Documentation Is Part of Done

- A feature is not done until its user, operator and reference documentation exists in English and Spanish, and its configuration keys appear in the generated configuration reference.
- Installation, deployment, upgrade, backup, security hardening, firewall, troubleshooting and testing procedures MUST be documented step by step, with commands that work as written.

### XI. Simplicity and Deferred Options

- Build the simplest thing that meets the budgets. Do not build alternatives "just in case".
- PostgreSQL is the only server-side database until a real deployment exceeds it. An alternative backend (ClickHouse) may only be built when a measured deployment needs it, behind the existing storage interface.
- eBPF in-kernel counting (capture tier 2) may only be built when tier 1 benchmarks fail the resource budgets.
- Interfaces exist where a future option is plausible (storage backend, capture tier, correlation method, alert destination), so that deferring costs nothing.

### XII. Neutral and Independent

- The project never names companies, customers, providers or private environments. Examples use generic names, documentation IP ranges (RFC 5737) and example domains.
- Authorship appears in the About screen and documentation as: Benjamín Peker, https://peker.cloud.
- No personal email address, phone number or other personal contact data may appear anywhere in the repository or its git history: code, tests, fixtures, documentation, configuration, commit metadata, commit trailers, package metadata or release notes. Commits use the GitHub no-reply address. This is enforced by the repository's git hooks (`.githooks/`) and by `make check`.
- Aztarn is free software under the GNU Affero General Public License, version 3 or later (`AGPL-3.0-or-later`). Every source file starts with an SPDX header (`SPDX-License-Identifier: AGPL-3.0-or-later`).
- Every dependency MUST be compatible with AGPL-3.0: permissive licenses (MIT, BSD, ISC, Apache-2.0, zlib, 0BSD), MPL-2.0, LGPL-3.0, GPL-3.0 and AGPL-3.0 are accepted; GPL-2.0-only, source-available and non-commercial licenses (such as SSPL, BUSL, Elastic License, Commons Clause) are not. `make check` enforces the list.
- The web interface, the API and the CLI always offer the source code of the running version, as Section 13 of the license requires for modified versions used over a network.
- External tools such as heplify are installed from their official releases rather than vendored, so their fixes come from upstream without maintaining a fork.
- The public repository has no CI and no automated workflows. Builds and releases are produced by the maintainer on a trusted machine, are reproducible, and are signed.

### XIII. Observable Itself

- Every component exposes health and readiness endpoints (collector) or status (agent), self metrics (queues, drops, latencies, resource usage) and a `diag` bundle without secrets.
- Logs are structured, rate limited, and never written per packet or per SIP message.

### XIV. Measure, Explain, Never Decide

Aztarn is an observability tool and an assistant for professionals. It measures, shows evidence and may suggest; the operator decides.

- Analysis output is a set of **findings**: observations produced by versioned rules, each showing the rule, the measured value, the threshold it crossed, the evidence (messages, streams, reports, time ranges) and, where relevant, a confidence value. A finding is never presented as a root cause or a conclusion.
- Every analysis rule is individually enabled or disabled, with configurable thresholds, minimum duration or sample size, and severity, globally and per tenant, trunk or node.
- Analysis profiles (Conservative, Standard, Strict, Custom) preset rules and thresholds. The default profile is Conservative: only rules backed by strong evidence produce findings above Info, to keep false positives near zero. Its other rules may stay enabled at Info, the lowest severity.
- Users choose an assistance level (Off, Metrics only, Findings, Findings with suggestions). Suggestions (possible causes, next checks) come from a curated catalog, are clearly separated from measurements, and can be turned off.
- Stored calls can be re-evaluated with another profile on demand without altering stored data.
- Nothing acts automatically. Alerts, on-demand captures, exports to other systems and any feed to external controls (such as firewalls) are disabled by default and run only when explicitly configured by an authorized user. Every such configuration change is audited.

### XV. Professional Vocabulary

- Code identifiers, UI strings, documentation and catalogs use the terminology in `docs/speckit/terminology.md`, aligned with SIP, RTP/RTCP, RTCP-XR, RFC 6076, ITU-T E.411, G.107 and Q.850.
- Text reports measurements and observations, not judgments. Words such as "verdict", "where it broke", "bad", "healthy" or "problem" are not used; thresholds are always shown next to the measured values.

---

## Technology Constraints

| Area | Decision |
| --- | --- |
| Language | Go (current stable), static binaries, CGO disabled |
| Platforms | Linux amd64 and arm64. Linux kernel 3.2 or newer for the agent (Go minimum). Older nodes use HEP from Asterisk or heplify |
| Capture tier 1 | AF_PACKET with TPACKET_V3 ring, classic BPF filter returning per-type capture length (full SIP, RTP headers only, full RTCP) |
| Capture tier 2 (deferred) | eBPF program counting RTP in kernel; only under Principle XI |
| Inputs | Native agent protocol; HEP v2 and v3 over UDP, TCP and TLS |
| Agent to collector | Persistent TCP with mutual TLS, length-prefixed Protobuf messages in zstd-compressed batches |
| Server database | PostgreSQL 14 or newer, no extensions required, native daily partitions |
| Detail compression | zstd with a dictionary trained on SIP, pure Go implementation |
| Standalone database | SQLite in WAL mode with a pure Go driver, one database file per day and data type |
| Archive (optional) | S3-compatible object storage, daily Parquet files plus exported artifacts |
| Web | Server-rendered HTML, htmx-style progressive enhancement, plain JavaScript without a build step, Server-Sent Events for live data, WebSocket only for audio |
| Metrics | Prometheus exposition format, low-cardinality labels only |
| Server deployment | Docker Compose with signed images pinned by digest; installer script |
| Agent deployment | Native binary with hardened systemd unit; .deb, .rpm and offline tarball; Ansible role |
| Release | Manual `make release` on a trusted machine: reproducible builds, SBOM, checksums, signatures |
| License | GNU AGPL-3.0-or-later (see LICENSE) |

## Performance and Resource Budgets

These targets MUST be verified by benchmarks and load tests on the reference hardware described in the testing specification. A plan that cannot meet one MUST say so explicitly and propose the smallest change that would.

| Component | Budget |
| --- | --- |
| Agent, 100 concurrent calls (~10,000 RTP packets/s) | Below 1% of one CPU core on average; below 30 MB resident memory; hard memory cap configurable; zero disk writes outside on-demand capture and credential renewal |
| Agent network to collector | A few kilobytes per second per active call |
| Collector + PostgreSQL on 2 vCPU / 4 GB | Sustain 5,000 concurrent calls and 50 new calls per second without drops |
| Live latency | Under 2 seconds from packet capture to browser update |
| Open a call | Under 200 ms at p95 (row plus detail block) |
| Time-bounded search (1 day, 2.4 million calls) | Under 500 ms at p95 for indexed filters |
| Idle footprint | Collector under 100 MB resident memory when idle |
| Storage | Order of a few kilobytes per call including detail, to be measured and documented |

## Development Workflow and Quality Gates

1. Every feature starts from its specification in `specs/NNN-name/spec.md` and follows the Spec Kit flow: clarify if needed, plan, tasks, analyze, implement.
2. Plans MUST include a "Constitution Check" that lists each principle and how the plan complies. Violations require an explicit, justified exception recorded in the plan.
3. Tasks MUST put tests before implementation and include documentation and translation tasks.
4. Gates before a feature is considered complete:
   - `make check` passes (formatting, vet, linters, vulnerability scan, translation keys, license check).
   - `make test` passes, including golden captures relevant to the feature.
   - `make fuzz` has run for the parsers touched by the feature for the configured minimum time without findings.
   - `make bench` shows the relevant budgets are met.
   - English and Spanish documentation for the feature is complete.
   - The configuration reference and the API reference are regenerated and committed.
5. Commits are small and descriptive. Every requirement ID (FR-xxx) implemented is referenced in the corresponding tests.
6. Database migrations are forward-only, numbered and embedded in the binary.

## Release Process

- Commit messages follow Conventional Commits (`feat:`, `fix:`, `perf:`, `docs:`, `refactor:`, `test:`, `build:`, `chore:`, `revert:`, with `!` or a `BREAKING CHANGE:` footer for breaking changes), enforced by the `commit-msg` hook.
- The next version is computed automatically from the commits since the last tag (breaking change: major, `feat`: minor, `fix` or `perf`: patch; before 1.0.0 a breaking change bumps the minor version). The changelog is generated from the same commits. Versions are never typed by hand.
- Versioning follows Semantic Versioning. Agent and collector accept the adjacent protocol versions so they can be upgraded independently.
- `make release` produces binaries, container images, packages, SBOM, checksums and signatures from a clean tree. Builds are reproducible so anyone can rebuild a version and compare digests.
- Images are pinned by digest in the published Docker Compose file.
- Release notes list changes, migrations, configuration changes and any security fixes.

## Governance

- This constitution supersedes all other practices in the repository. Specifications, plans and tasks MUST comply.
- Amendments require a written rationale, an updated version number and a review of affected specifications. Versioning of this document: MAJOR for removed or redefined principles, MINOR for new principles or sections, PATCH for clarifications.
- Every plan's Constitution Check is the compliance review. Unjustified complexity is rejected.

**Version**: 1.0.8 | **Ratified**: 2026-12-19 | **Last Amended**: 2026-12-29
