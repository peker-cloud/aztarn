# Research: Test Strategy and Documentation Set

Phase 0 decisions for [plan.md](./plan.md). Each entry gives the decision, the reason for it, and the alternatives that were rejected. Every item that needed clarification in the Technical Context is settled here.

---

## R-01. Suite separation and orchestration

- **Decision**: Suites are separated by Go build tags. Plain `go test` runs the unit tests, and the other suites use the tags `golden`, `storage`, `integration`, `e2e` and `security`. `tools/testrun` runs each suite with `go test -json -count=1 -shuffle=on`, saves the raw stream to `build/test/<suite>.jsonl`, and prints one summary table: suite, passed, failed, skipped with the reason, and duration. It also writes `build/test-report.json` (see [contracts/reports.md](./contracts/reports.md)). It prints the shuffle seed so a failing order can be reproduced. Exit codes: 0 when every suite passed, 1 on any failure, 2 when a suite was skipped and `STRICT=1` is set.
- **Rationale**: Build tags keep the slow suites out of an IDE's default `go test ./...` while leaving tests next to their code. `go test -json` is a stable, documented format, so no test framework is needed.
- **Alternatives**: `-short` (only splits tests in two); separate test directories (moves tests away from the code they test); gotestsum (another dependency, and its output does not show requirements).

## R-02. Requirement annotations and coverage (FR-007, SC-002)

- **Decision**: Requirement IDs are qualified by specification: `012/FR-003`, `011/FR-004a`. Tests declare them in the doc comment of the `Test`, `Fuzz` or `Benchmark` function:
  ```go
  // Requirements: 012/FR-003, 001/FR-012
  func TestAnonymizeRecomputesChecksums(t *testing.T) { ... }
  ```
  Non-Go test assets (for example installer test scripts) use `# Requirements: ...` in their header. `tools/reqcov` builds the requirement catalog by parsing `- **FR-xxx**:` lines in `specs/*/spec.md`. It parses Go test files with `go/parser`, joins the annotations with `go test -json` results to report pass and fail per requirement, and flags annotations that point to unknown IDs (typos).
- **Rationale**: FR IDs repeat across specifications, so a bare `FR-003` is ambiguous. An AST-based parser is exact and cannot be fooled by text in string literals.
- **Alternatives**: Encoding the ID in the test name (unreadable, and limited to one requirement per test); a separate mapping file (drifts away from the tests).

## R-03. Enforcing requirement coverage while features are unbuilt

- **Decision**: `make check` lists requirements without tests for every specification. It **fails** only for specifications whose `**Status**:` line says `Implementing` or `Implemented`. Specifications still in `Draft` or `Planned` appear as "pending". `make check STRICT_REQ=1` enforces coverage for all specifications, and `make release` (011) runs it in strict mode for every specification included in the release. A feature branch moves its specification to `Implementing` as its first task. A specification built in passes lists the requirements of its later pass under a `## Delivery Passes` section (012 does); `tools/reqcov` reports those as `pending` until the status is `Implemented`, so a partly built feature does not block every merge.
- **Rationale**: The constitution requires `make check` to pass before merge. With 13 specifications not implemented yet, enforcing everything would block all merges. Basing it on the status keeps the 100% target (SC-002) for whatever has been built.
- **Alternatives**: Reporting only, never failing (a gate that cannot fail is not a gate); a baseline exclusion file (easy to grow without anyone noticing).

## R-04. Disposable PostgreSQL without internet

- **Decision**: `testkit/pg` picks the first available option, in this order:
  1. `AZTARN_TEST_PG_DSN`, an existing server, where a temporary database is created per test package.
  2. `initdb` and `postgres` on `PATH` (or `AZTARN_PG_BIN`): a temporary cluster in `t.TempDir()` on a Unix socket with `fsync=off`.
  3. `docker` or `podman` running a PostgreSQL image pinned by digest in `testkit/pg/image.txt`, only if that image is **already present locally**.

  If none is available, the storage suite reports `skipped: no PostgreSQL (see docs/en/testing/prerequisites.md)`, and `STRICT=1` turns that into a failure. `make doctor` checks all three options and prints how to make one work, for example `make pull-test-images`, the single documented online step.
- **Rationale**: This meets "offline" (FR-001) and "never silently" (edge cases), and it works on hosts without Docker.
- **Alternatives**: Testcontainers (brings in the Docker SDK and many dependencies, and expects network access); embedded-postgres downloaders (go online at test time).

## R-05. Integration tests over real TLS in a network namespace

- **Decision**: `testkit/netns` re-runs the test binary inside new user and network namespaces (`CLONE_NEWUSER|CLONE_NEWNET`, mapping the current uid to root), using pure Go `SysProcAttr`. Inside, the namespace's loopback interface is brought up, `aztarn replay --iface lo` writes packets, and the agent captures them on `lo` with AF_PACKET, which is allowed by the capabilities granted inside the user namespace. The agent connects to the collector over loopback with mutual TLS, using certificates from `testkit/pki`. If unprivileged user namespaces are disabled (`kernel.unprivileged_userns_clone=0` or an AppArmor restriction), the helper falls back to running the binary through `sudo -n`. If that is not possible either, the suite is skipped with the exact sysctl to change.
- **Rationale**: Real AF_PACKET and real TLS without root, extra tools or a veth setup. It keeps the test host isolated.
- **Alternatives**: veth pairs created over netlink (needs root and more code); Docker networks (heavier, and fails offline without images).

## R-06. Headless browser end-to-end tests

- **Decision**: chromedp drives a locally installed Chromium or Chrome (found through `AZTARN_CHROME` or `PATH`). `testkit/browser` starts the collector with its embedded UI against a SQLite or PostgreSQL harness filled with golden data and a fake clock, then runs the tests in both locales. A script that runs is detected through CDP events: `Page.javascriptDialogOpening`, console messages from injected markers, and CSP violation reports. The same harness serves `tools/screenshots` (FR-012) and the Mermaid pre-rendering (R-12).
- **Rationale**: Stays in Go (Principle VII), works offline, and needs a single browser binary as a prerequisite.
- **Alternatives**: Playwright or Puppeteer (need Node and download browsers); plain HTTP assertions only (cannot catch XSS execution or check the SSE behavior).

## R-07. Golden corpus format and runner (FR-002)

- **Decision**: Each case is one directory: `testdata/golden/<case-id>/` with `capture.pcapng`, `case.yaml` (metadata, review state, profiles, requirement IDs) and `expected/*.yaml`. Expected files are canonical YAML: fixed key order, one item per line where useful, durations in µs as integers. That makes diffs line-oriented and reviewable. `internal/golden` keeps a **stage registry**. A feature registers a stage (`assembly`, `counters`, `measurements`, `findings`, `correlation`, `registration`, `export`, …) with a function that turns a capture into a canonical result. The golden suite runs every registered stage on every case that has the matching expected file. An expected file without a registered stage is reported as `pending (stage not implemented)` and never passes silently. On a mismatch, the failure shows a unified diff of the canonical YAML, and for `assembly` a side-by-side **text ladder** (time, source → destination, method or status, correction marker) for expected and actual (User Story 1, scenario 2). The diff is a small in-house Myers implementation.
- **Review gate**: `make golden-add CASE=<dir>` runs all stages, writes `expected/`, and sets `reviewed: false` in `case.yaml`. The golden suite **fails** on unreviewed cases, and `make check` lists them. A reviewer sets `reviewed: true` together with `reviewed_by` (a role or handle, never an email address).
- **Rationale**: Text formats that humans review (FR-002). Stages let the corpus come before the features without breaking the build. The review gate stops machine output from being accepted as truth without a person reading it.
- **Alternatives**: JSON (harder to review with long call flows); one combined expected file (noisy diffs); comparing against binary pcaps (cannot be reviewed).

## R-08. pcap/pcapng and packet codec

- **Decision**: In-house packages. `internal/pcapio` reads and writes pcap and pcapng in streaming mode. On read it supports SHB, IDB and EPB/SPB (with multiple interfaces and per-interface timestamp resolution) and keeps comment options. It writes pcapng. `internal/netpkt` decodes and encodes Ethernet, 802.1Q, Linux cooked (SLL, SLL2), IPv4, IPv6 and UDP/TCP, recomputes IPv4, UDP and TCP checksums (pseudo-headers for IPv4 and IPv6), and reassembles IPv4 fragments with a bounded buffer.
- **Rationale**: The formats are small and stable (a few hundred lines). gopacket is large, and its live capture needs CGO. The agent (001) and export (010) need the same codecs, so the code gets reused.
- **Alternatives**: gopacket/pcapgo (heavy dependency tree, and a maintainer handover in its history); calling tshark or editcap (external runtime, not Go).

## R-09. Anonymization method (FR-003, SC-005, Principle XII)

- **Decision**: Two passes over the capture.
  1. **Discovery**. A tolerant SIP/SDP tokenizer extracts identifiers from the Request-URI, From, To, Contact, P-Asserted-Identity, P-Preferred-Identity, Remote-Party-ID, Diversion, History-Info, Referred-By, Refer-To, Via (hosts and received/rport), Route and Record-Route, Call-ID, From and To tags, Via branch, Authorization and Proxy-Authorization (username, realm, nonce, response), SDP `o=`/`c=`/`a=rtcp`, and RTCP SDES items (CNAME, NAME, EMAIL, PHONE). It also collects IP addresses from the network layer and from HEP v2/v3 chunks.
  2. **Rewrite**. The structured fields are rewritten first. Then every discovered original string is replaced literally anywhere in the payload, which also covers unknown or custom headers. After that, Content-Length is fixed, IP and UDP lengths and checksums are recomputed, TCP sequence and ack numbers are shifted per stream by the accumulated length change, and reassembled IPv4 fragments are split again at their original fragment size.

  **Mapping** follows order of first appearance, so the output is deterministic for the same input:
  - IPv4 to 192.0.2.0/24, 198.51.100.0/24 and 203.0.113.0/24 (762 host addresses). If a capture has more, the tool stops with a stable error code ("too many distinct IPv4 addresses for documentation ranges"), because golden cases are meant to be small.
  - IPv6 to 2001:db8::/32.
  - Domains and hosts to `hN.example.com`. SIP domains go to `example.org`, and tel or other names to `example.net`.
  - User names to `userN`.
  - Phone numbers keep a leading `+` and their digit count and become fictitious numbers (prefix `555` followed by a zero-padded counter).
  - Tags, Call-IDs and nonces become random hex of the same length, from a seed stored in the mapping. Via branches keep the `z9hG4bK` magic cookie.

  **Defaults chosen for privacy**: RTP payload is zeroed with its length kept (`--rtp-payload=zero|drop|keep`). Timestamps get one global shift so the capture starts at 2000-01-01T00:00:00Z, which keeps all relative timing and offsets between nodes (`--time-shift=epoch|none`). User-Agent and Server are kept by default because they help reproduce interoperability issues, and can be replaced with `--scrub-agents`. The `--mapping out.yaml` option writes the original-to-synthetic table so several captures of one incident get the same mapping (`--mapping-in`). This file contains original data, so the tool refuses to write it inside the repository working tree.
  **Verification**: `--verify` (on by default) scans the output bytes for every original identifier, in plain form and in common encodings (decimal IPs in text, `%40` and `@` escaping). It fails if any one survives. The anonymization tests feed known identifiers and assert zero survivors (SC-005).
- **Rationale**: Structured rewriting keeps SIP valid; the literal replacement pass catches identifiers in places the tokenizer does not know. Allocating from documentation ranges matches Principle XII.
- **Alternatives**: Keyed hashing such as HMAC into the ranges (the IPv4 ranges are too small and collisions break call assembly); masking with `XXX` (breaks parsing and lengths); external anonymizers (not Go, and they do not understand SIP).

## R-10. Replay (FR-003)

- **Decision**: `aztarn replay` reads pcap or pcapng and paces packets with `internal/clock` at `--speed` (a factor, or `max`). It has three sinks:
  - `--iface <name>`: AF_PACKET raw send, normally inside a network namespace (R-05).
  - `--hep udp|tcp|tls://host:port`: wraps each SIP and RTCP packet in HEP v3 with the capture timestamps and a node ID.
  - `--agent <collector>`: runs the agent's processing pipeline on the capture instead of a live socket and sends over the agent protocol with an enrolled identity. This sink becomes available when 001 lands. Until then the command fails with a clear "not available in this build" error code.

  Pacing uses capture timestamps, not wall-clock sleeps between packets. With the fake clock in tests the replay is exact. `--loop N` and `--rate-scale` multiply calls for load tests by rewriting Call-IDs, tags and ports per iteration.
- **Rationale**: One tool covers integration tests, bench load and field reproduction. The HEP sink tests the collector without an agent.
- **Alternatives**: tcpreplay (external, not Go, and cannot speak HEP or the agent protocol).

## R-11. Fuzzing (FR-004)

- **Decision**: Native Go fuzzing. `tools/fuzzall` lists targets with `go test -list '^Fuzz' ./...` and runs each one with `-fuzz=^Name$ -fuzztime=$(FUZZTIME)` (default 60s, release gate 10m per parser that was touched; `FUZZ=pattern` selects targets). New crashers go automatically to `testdata/fuzz/FuzzXxx/` next to the package and are committed. Plain `go test` then replays them on every run (FR-004, "findings become regression tests"). `make check` fails when a package marked `//aztarn:parser` (network-input parsers) has no `Fuzz` function. Seed corpora come from golden captures, through a helper that pulls individual SIP, SDP, RTCP and HEP payloads.
- **Rationale**: No external fuzzer, and the corpus format works offline.
- **Alternatives**: go-fuzz (abandoned); OSS-Fuzz (an external service, which conflicts with having no CI).

## R-12. Documentation site, diagrams and embedding (FR-009, FR-012)

- **Decision**: `tools/docsite` turns `docs/<lang>/**/*.md` into static HTML with goldmark (GFM tables, heading IDs, footnotes). Navigation and section order come from `docs/map.yaml`. Mermaid blocks stay as text in the Markdown (GitHub renders them). At `make docs` they are pre-rendered to SVG through the headless browser harness (R-06) with a vendored, version-pinned `mermaid.min.js` (MIT) under `tools/docsite/vendor/`, so the generated site has **no JavaScript** and fits a strict CSP. The output is `build/docs/` plus the release artifact `aztarn-docs-<version>.tar.gz`, which 011 includes in the offline tarball. The site is **not** embedded in the binary.
- **Rationale**: Any web server or `file://` can serve it, and the binary stays small (agent packages). Rendering Mermaid at build time avoids `unsafe-inline` styles at runtime.
- **Alternatives**: Hugo (external binary, theme dependency); MkDocs or mdBook (Python or Rust, against Principle VII); client-side Mermaid (needs JavaScript and relaxes the CSP); embedding the docs in the binary (adds several MB from screenshots in two languages, for little gain).

## R-13. Generated references (FR-011, FR-013)

- **Decision**: `tools/docgen` imports the registries and writes the following files, each starting with `<!-- Code generated by tools/docgen; DO NOT EDIT. -->`:
  - Configuration: the root configuration struct is read through reflection, using the tags `yaml`, `default`, `reload:"sighup|restart"` and `doc:"<catalog key>"`, plus the environment variable name derived from the key path.
  - Metrics: the metric registry with name, type, labels and a help catalog key.
  - Error codes: the `internal/errcode` registry, with `AZ-NNNN`, a message key and an explanation key.
  - API: the committed OpenAPI document from 004.
  - Glossary: `docs/speckit/terminology.md`.

  The output goes to `docs/{en,es}/reference/*.md`. English text comes from the `en` catalog and Spanish text from the `es` catalog, so the Spanish reference cannot fall behind. A missing key fails generation. `make check` regenerates into a temporary directory and fails on any difference ("drift"). It also fails when a key, metric or code has no catalog entry.
- **Rationale**: Every reference comes from one source, both languages are guaranteed, and drift is caught by a check that can fail.
- **Alternatives**: Hand-written references (they drift); a hidden `aztarn docs` command (ships developer code in the binary).

## R-14. Documentation parity and link checks (FR-013, SC-003)

- **Decision**: `tools/check docs` enforces the following.
  1. Every page in `docs/map.yaml` exists in both `en` and `es`, and no page exists outside the map. `docs/speckit` and `docs/design` are excluded.
  2. Each page pair has the same sequence of heading levels, the same number of fenced code blocks with the same info strings, and **identical code block contents for shell, PowerShell, YAML and config languages**, so the commands in both languages cannot differ. It also needs the same image and diagram references.
  3. Each `es` page has front matter `source_sha256` matching the current `en` page content. If the English page changes, the check fails until the Spanish page is updated and its hash refreshed with `make docs-translated PAGE=…`.
  4. Internal links and anchors resolve, using the same slug algorithm as the site generator.
  5. A banned-words lint (Principle XV) runs, with an inline escape `<!-- vocab-ok -->` for quoting.

  External links are checked only on demand (`make docs-links-external`), because that needs the network.
- **Rationale**: This makes "identical structure" checkable by a machine, and keeps commands identical across languages, which is what operators copy.
- **Alternatives**: Checking the file set only (misses missing sections); comparing translations by hand alone (does not scale).

## R-15. Automated quick start test (SC-004)

- **Decision**: Code blocks in the quick start meant for execution carry a preceding marker `<!-- test: quickstart step=N -->`. `tools/quickstarttest` extracts them in order and runs them in a disposable Debian container with Docker-in-Docker (`make test-quickstart`). Release artifacts are served from a local HTTP server and images from a local registry built from the working tree. The download host in the documented URLs is switched only through `AZTARN_DOWNLOAD_BASE` and `AZTARN_REGISTRY`, which the installer honors and documents; the commands themselves are not rewritten. The target is not part of the offline `make test`. It is a release gate in 011 and runs before any change to the quick start.
- **Rationale**: Tests the commands exactly as written, apart from a documented mirror override.
- **Alternatives**: Copying the commands into a separate test script (drifts); requiring internet access (not reproducible, and unsuitable before publication).

## R-16. Benchmarks, budgets and regression detection (FR-005, User Story 3)

- **Decision**:
  - **Micro**: `go test -run '^$' -bench . -benchmem -count=6` over packages with `Benchmark` functions (packet path, parsers, zstd with dictionary, causal ordering). Parsed with `golang.org/x/perf/benchfmt`; compared by median, with a significance check from `x/perf/benchmath`.
  - **System**: `tools/bench` starts real processes. The **agent** gets synthetic traffic at the profile rate (100 concurrent calls, about 10,000 RTP packets/s) inside a network namespace through `replay --iface`. CPU comes from `/proc/<pid>/stat` utime+stime over a 120 s steady window, RSS from `/proc/<pid>/status` VmHWM, disk writes from `/proc/<pid>/io` write_bytes (must be 0), and network bytes per call from the agent's metrics. The **collector + PostgreSQL** run under cgroup limits of 2 vCPU and 4 GB (`systemd-run --scope -p CPUQuota=200% -p MemoryMax=4G`, or the container `--cpus 2 --memory 4g`) and get 5,000 concurrent and 50 new calls/s through the HEP or agent sinks for 10 minutes, with drop counters required to stay at 0. **Live latency** is measured from capture timestamp to SSE event receipt in a client. **Open a call** and **search** use the generated data set (R-18). **Idle collector** RSS is sampled after 5 minutes without traffic.
  - **Budgets** live in `bench/budgets.yaml` (budget ID, metric, comparator, value, unit, source "constitution"). Each benchmark result references a budget ID. A test checks that `budgets.yaml` matches the constitution table.
  - **Regression**: compared with the newest `bench/reports/vX.Y.Z.json` that has the same reference profile. A difference worse than `BENCH_REGRESSION` (default 10%) that is statistically significant is flagged as `regression` even when the budget passes. `make bench` exits 1 on a budget fail and 3 on a regression only, so the maintainer can tell them apart.
  - **Reports**: `build/bench/report.json` (machine-readable) and `report.md` (human-readable table: budget, threshold, measured value, result, previous value, change). `make release` copies them to `bench/reports/`.
- **Rationale**: Measures the real processes against the constitution's numbers. Separate exit codes keep "budget missed" (blocking) apart from "regression" (for the maintainer to decide).
- **Alternatives**: Measuring through `getrusage` in the same process (does not show the separate process's resident memory); container-only metrics (agents run natively).

## R-17. Reference hardware

- **Decision**: `bench/profiles/reference.yaml` describes a **class**, with no vendor or model names (Principle XII): x86-64, 4 physical cores with 2020-or-newer microarchitecture and a base clock of 2.5 GHz or more, 16 GB RAM, local NVMe SSD, Linux with kernel 6.x, CPU governor `performance`, SMT on, and no other load. The collector budget runs inside a 2 vCPU / 4 GB cgroup on that machine. Each report records the actual CPU flags, core count, kernel, Go version and a short host fingerprint (a hash of the CPU model string), so regressions are compared only between runs of the same machine class. The maintainer confirms the exact machine in their own environment and keeps its fingerprint as the reference.
- **Rationale**: Fills in the spec assumption with something testable while keeping the repository neutral.
- **Alternatives**: Naming a specific CPU or cloud instance (names companies); no profile at all (results cannot be compared).

## R-18. Synthetic traffic and data set generators (FR-008)

- **Decision**: `internal/synth` generates calls from a YAML profile (`testdata/synth/profiles/typical.yaml`). The profile covers answer ratio, final response distribution (486, 404, 503, 487 CANCEL, …), duration as lognormal with a cap, codecs, quality issues (loss, burst loss, jitter, one-way media, no media, missing RTCP), forked and multi-leg calls, clock skew between nodes, and non-INVITE noise (OPTIONS, REGISTER with 401 challenges, scanner bursts). The seed is fixed. It can output (a) pcapng packets for replay, (b) HEP or agent-protocol messages straight to a sink, or (c) storage rows for the search data set. The search data set has **30 daily partitions**: the measured day holds the full 2.4 million calls, and the other 29 days have density `BENCH_DENSITY` (default 10%), because time-bounded searches only touch the partitions in range. Detail blocks are generated for a sample of 100,000 calls used by the open-call benchmark. Rows are loaded with `COPY` (PostgreSQL) or batched inserts (SQLite).
- **Rationale**: Realistic mixes, reproducible runs, and a data set that can be built on one machine in minutes instead of hours.
- **Alternatives**: Full-density 30-day data (about 72 million rows, impractical for repeated runs and no different for 1-day queries); real traffic (privacy, and not reproducible).

## R-19. Email scanning of tree and history (FR-015)

- **Decision**: `tools/check emails` scans every tracked and untracked-but-not-ignored file **as bytes**, including pcapng captures and binary fixtures. It also scans the current branch's history: author and committer addresses, messages and trailers (`git log --format`), plus all added lines in patches (`git log -p --no-ext-diff --text`), so an address that was added and later removed is still found. The allowlist is in **one file**, `.githooks/allowed-emails` (regex lines), read by both the hooks and the check: GitHub no-reply, `noreply@anthropic.com`, `@example.(com|org|net)`, and `git@github.com`. That last one is an SSH remote, not a personal address. The pre-commit hook already allows it, and the spec should be clarified to list it (spec FR-015 does not mention it today). The check prints file and line, or commit and line, for each hit, never anything more.
- **Rationale**: One allowlist cannot drift between the two enforcement points. Scanning bytes covers captures.
- **Alternatives**: Text files only (misses addresses inside pcap payloads, for example SDES EMAIL or From headers).

## R-20. Deterministic time and no sleeps

- **Decision**: `internal/clock` provides a `Clock` interface (`Now`, `NewTimer`, `NewTicker`, `AfterFunc`) with a real implementation and a fake one whose time moves only through `Advance(d)`. Product code takes a `Clock`. `tools/check sleeps` fails on `time.Sleep` in `_test.go` files, with an explicit escape comment `//aztarn:allow-sleep <reason>` for the rare real-time measurement in benchmarks.
- **Rationale**: Prevents flaky timing (edge cases) and makes replay at a controlled speed exact.
- **Alternatives**: Third-party clock libraries (a small dependency for about 100 lines of code).

---

## Spec clarifications to record

1. **FR-015 allowlist**: add `git@github.com`, which is an SSH remote and not an email address, to match the existing hook (R-19).
2. **FR-007 enforcement**: coverage is enforced per specification `Status` (`Implementing`/`Implemented`), and strict for releases (R-03).
3. **Quick start test scope**: runs as `make test-quickstart` (a release gate), not as part of the offline `make test`. FR-001 does not list it among the offline suites (R-15).
