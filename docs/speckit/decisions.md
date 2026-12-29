# Technical Decisions

Short records of the main decisions behind the constitution and specifications. Each one states the decision, why, and what would make it change.

## D1. Go for everything, no Rust

- **Decision**: All product code in Go, one static binary, CGO disabled.
- **Why**: The per-packet work is tiny (read a 12-byte RTP header and update counters); at 10,000 packets per second Go stays well under 1% of a core if the hot path does not allocate. Rust would save a few megabytes of runtime memory and garbage collection that is negligible with this design, at the cost of a second language and lower auditability. The big savings come from architecture: kernel filtering with truncation, counters instead of packets, compressed per-call blocks.
- **Revisit if**: Agent benchmarks miss the budgets after tier 1 optimizations and tier 2 (eBPF) is not possible.

## D2. Kernel filtering with per-type truncation (capture tier 1)

- **Decision**: AF_PACKET with a TPACKET_V3 ring and a classic BPF filter that returns full length for SIP and RTCP and only the header length for RTP, except for the bounded exceptions in D15.
- **Why**: Works on any kernel from 3.2, needs no libpcap or CGO, and keeps audio payload in the kernel.
- **Revisit if**: Benchmarks fail; then add tier 2 (eBPF counting in kernel, kernel 5.8 or newer) behind the same interface.

## D3. PostgreSQL only, no TimescaleDB, no ClickHouse (for now)

- **Decision**: Plain PostgreSQL 14+ with native daily partitions. SQLite for standalone.
- **Why**: Low idle memory, write-once insert-only data with partition drops gives minimal disk I/O, B-tree point lookups for Call-ID and numbers are predictable, and one engine halves testing. The collector computes aggregates itself, so TimescaleDB's continuous aggregates are unnecessary; its compression, continuous aggregates and retention policies are also under a source-available license that cannot be offered as a service.
- **Estimated headroom**: a few million calls per day (thousands of concurrent calls) on modest hardware, to be confirmed by load tests.
- **Revisit if**: A measured deployment reaches tens of millions of calls per day and needs long-range analysis on raw rows; then build a ClickHouse backend behind the storage interface, tuned from the start (daily MergeTree partitions with TTL, ordering key for common filters, LowCardinality columns, ZSTD codecs, bloom filter indexes, large batch inserts, strict query profiles).

## D4. One row plus one compressed block per call

- **Decision**: Searchable summary row per call; all detail (raw SIP, RTCP reports, RTP series) in one zstd block compressed with a SIP-trained dictionary.
- **Why**: Search never reads detail; opening a call is two point reads; RTCP and series stored as rows would outweigh SIP (a five-minute call with two legs produces about 240 RTCP reports).

## D5. Agents send counters, not packets; zero inbound

- **Decision**: Agents parse and summarize at the edge and only connect outbound with mutual TLS. The only remote instructions are bounded RTP capture and live audio forwarding, both disableable locally.
- **Why**: Minimal footprint on production hosts, and a compromised collector cannot reach into telephony hosts.

## D6. Server-Sent Events for live data

- **Decision**: SSE for live updates, WebSocket only for audio.
- **Why**: Live data only flows to the browser; SSE is simpler, lighter, reconnects automatically and works through standard HTTP infrastructure.

## D7. No CI in the public repository

- **Decision**: No workflow files. The maintainer builds releases with `make release` on a trusted machine; builds are reproducible and artifacts signed.
- **Why**: Automated workflows in public repositories are a common vector for injecting code and stealing secrets. Reproducibility lets anyone verify releases.

## D8. heplify as an external, first-class input

- **Decision**: Supported through HEP, installed by scripts from its official releases, never vendored.
- **Why**: Covers Windows hosts and migrations from Homer. heplify uses the same license as Aztarn (AGPL-3.0), so there is no licensing obstacle; installing from upstream releases avoids maintaining a fork.

## D9. Windows hosts observed from Linux neighbors

- **Decision**: No Windows agent. When media is anchored by Linux hosts (no direct media), both legs of a Windows-based media server are visible from them. heplify with Npcap remains an option (Npcap's free license covers five installations and forbids redistribution).

## D10. English first, Spanish first translation

- **Decision**: Everything in English; message catalogs with a complete Spanish translation; logs and API in English; stable error codes.

## D12. Measure, explain, never decide

- **Decision**: Diagnostics are findings from configurable, versioned rules with thresholds and evidence; a conservative default profile; optional suggestions; no automatic actions.
- **Why**: Professionals work in very different environments. A tool that draws conclusions on its own produces false positives that cannot be interpreted elsewhere and erodes trust.

## D13. Automatic versioning from commits

- **Decision**: Conventional Commits enforced by a hook; next version and changelog computed by `make version` and `make changelog`; signed tags created by `make release`.
- **Why**: No hand-typed versions, consistent release notes, and it works without CI.

## D14. GNU AGPL, version 3 or later

- **Decision**: Aztarn is licensed `AGPL-3.0-or-later`. There is no contributor license agreement: contributions are accepted under the same license (inbound equals outbound) and contributors keep their copyright.
- **Why**: A copyleft license, as with Linux, keeps every distributed version free. Aztarn is used through a browser, and the plain GPL does not cover software offered over a network: a modified version could run as a service without sharing its changes. The AGPL closes that gap. Homer and heplify use the same license, which keeps the ecosystem consistent. Running Aztarn inside an organization, modified or not, only requires the Source code link to point to the code that runs. "Or later" keeps the project compatible with future versions of the license.
- **Trade-off**: Some organizations do not allow AGPL code inside products they redistribute; they can still run Aztarn as a tool. Without a CLA, relicensing later requires the agreement of every contributor, which is accepted.

## D11. Neutral project

- **Decision**: No company, customer or private environment names anywhere. Authorship: Benjamín Peker, https://peker.cloud. License: see D14.

## D15. Bounded exceptions to RTP truncation and to "no disk writes" (constitution 1.0.1)

- **Decision**: RTP reaches user space whole only in two cases, both selected in the kernel filter and limited in count and time: packets of calls under an explicit on-demand capture or live listening, and the first packets of a new flow (default 20, or 3 seconds), which are hashed for the media fingerprint and never stored or forwarded. The agent may write its own credentials at enrollment and certificate renewal, in addition to the quota-limited files of on-demand capture.
- **Why**: Leg correlation through an anchoring B2BUA that drops every header needs payload hashes (spec 007), and the kernel filter cannot hash. On-demand capture and live listening already needed whole packets in user space to forward them, which the earlier wording forbade literally. Certificate renewal keeps the private key on the host. The earlier text contradicted these requirements; the amendment states them with their limits instead of leaving them as unwritten exceptions.
- **Specifications reviewed**: 001 (capture agent: plan, research and tasks aligned), 007 (fingerprints, unchanged), 010 (capture files, unchanged), 011 (agent unit given its state and runtime directories, and the installer asks about instructions).
- **Revisit if**: Tier 2 (eBPF) is built; the fingerprint can then be computed in the kernel and this exception removed.

## D16. Non-Go code that the constitution allows (constitution 1.0.2)

- **Decision**: Besides SQL migrations, install scripts, Ansible content and an approved eBPF program, Principle VII allows three more kinds of non-Go code: the git hooks in `.githooks/`, plain JavaScript and CSS for the web UI without a build step, and pinned third-party assets used only at build or test time that never ship in the binary or in the generated documentation site.
- **Why**: The earlier list contradicted the Technology Constraints, which already chose plain JavaScript for the web UI, and Principle XII, which relies on the shell git hooks. Spec 012 renders Mermaid diagrams to static SVG at `make docs` time with a vendored, version-pinned renderer, so the site ships no JavaScript and fits a strict CSP. Writing these cases down keeps the rule enforceable instead of leaving silent exceptions.
- **Specifications reviewed**: 012 (vendored Mermaid renderer, hooks), 005 (web UI JavaScript, unchanged), 011 (hooks and release tooling, unchanged).
- **Revisit if**: A pure Go Mermaid renderer becomes available; the vendored asset can then be removed.

## D17. SQLite files per day and data type (constitution 1.0.3)

- **Decision**: Standalone mode uses one SQLite file per day and data type, instead of one file per day for everything.
- **Why**: Retention differs per data type (detail 15 days, rows 30 days by default) and is applied by deleting whole files, never rows (Principle V). With a single file per day, detail could not expire before its row. The earlier wording contradicted both rules.
- **Trade-off**: SQLite does not commit several files atomically in WAL mode, so each batch goes through a journal (spec 003 R-13) and is written twice.
- **Specifications reviewed**: 003 (already one file per day per data family; plan updated), 011 and 012 (unchanged).
- **Revisit if**: SQLite commits several WAL files atomically.

## D18. Basic API tokens before users and roles

- **Decision**: Spec 004 is built before 008 and brings its own access control: API tokens created on the server with a command, each with permissions (the names of 008), optional node limits and an expiry. The access decision is made in one place. Spec 008 adds users, roles, SSO, sessions and the other scopes on top of it, and the tokens that exist then keep working.
- **Why**: The API is the first part of Aztarn that people reach over the network to read calls, and Principle IV requires authorization on the server on every endpoint. Building all of 008 first would delay search with nothing to protect yet. An API without identity, even only on the local host, would let every account on the server read every call.
- **Trade-off**: Until 008 there are no personal accounts: the audit names the token, so each person or script needs its own. Creating one needs access to the server.
- **Consequences for 008**: It must not add a second access check or a second kind of token. It extends the token with an owner, and gives an owner to the ones that already exist.
- **Specifications reviewed**: 004 (FR-012, FR-034 to FR-037), 008 (FR-011 and context), 005 (needed 008 for the login screen; changed by D19), the implementation order in `specs/README.md`.
- **Revisit if**: 008 is built before 004 is released.

## D19. Web UI before users and roles, signing in with a token

- **Decision**: The order is 005, 006, 007 and then 008. Until 008, a person signs in to the web UI with their own API token, which is exchanged for a browser session with the permissions, nodes and expiry of the token. Tokens can be renewed (new secret, same identity) from 005 on.
- **Why**: 008 needs sessions in any case, and its scopes by trunk need the trunks of 006. Built first, it would protect screens that do not exist. An access that depends on a command on the server cannot be lost while the server can be administered.
- **Trade-off**: The token takes the place of the user and of the role, so whoever has its text can sign in. It has an expiry, can be revoked, and the browser does not keep it. Until 008 there is no separation between customers on one installation, only limits by node.
- **Consequences for 008**: It adds users who sign in to the same sessions, gives an owner to each token, and passes to that user the saved searches and preferences of the token. Tokens stay, for scripts and integrations.
- **Specifications reviewed**: 004 (FR-034), 005 (FR-009, FR-032), 006, 007 (they need only permissions, unchanged), 008 (context, FR-011), the implementation order in `specs/README.md`.
- **Revisit if**: An installation has to serve several customers before 008 is built.

## D20. Rules and trunks are changed in the web interface (constitution 1.0.4)

- **Decision**: Analysis rules, profiles, thresholds, overrides, trunks, destination groups and number normalization are changed in the UI and the API, and not in the configuration file. Everything that the collector needs to start and to be reached (addresses, credentials, limits, retention) stays in the file.
- **Why**: A threshold is adjusted while looking at the calls that crossed it, by the engineer who knows the trunk, who often has no access to the server. The file cannot say who changed a value, and acknowledgements and suppressions need stored, audited records in any case.
- **Trade-off**: More screens and tests, and Principle IX needed an exception. What a file gives (review, version control, copying between installations) is kept by reading and writing the definitions as one document through the API.
- **Limits**: One home per setting. Definitions that cannot be read never stop the collector: it uses the defaults and records an event.
- **Specifications reviewed**: 005 (the UI still does not change the configuration file, unchanged), 006 (FR-027), 007 (its correlation settings stay in the file unless its own revision decides otherwise), 008 (permissions already named, unchanged), 009 (its alert rules are operational data by 003 FR-005; its revision applies this decision).
- **Revisit if**: Installations are managed only by automation and nobody uses the screens.

## D21. Conservative keeps weaker rules at Info (constitution 1.0.5)

- **Decision**: The Conservative profile gives a severity above Info only to rules backed by strong evidence. The other rules may stay enabled at Info.
- **Why**: Principle XIV said that only findings with strong evidence are enabled, and 006 FR-010 kept loss, jitter, estimated MOS and setup time at Info. A measured value above its documented threshold is information worth seeing, and Info asks nobody to act.
- **Trade-off**: More lines in the diagnostics panel. An administrator can disable each rule.
- **Specifications reviewed**: 006 (FR-010 already says this, unchanged), 009 (an alert chooses its severities, unchanged), 014 (its rules follow the same limit).
- **Revisit if**: People report that findings at Info distract them.

## D22. Fingerprints of flows in progress (constitution 1.0.6)

- **Decision**: When a new RTP flow starts, the agent also hashes, for a moment, the next packets of the flows already in progress through the same host. The limits in count and time of D15 stay: the kernel filter selects these packets, and they are never stored or forwarded.
- **Why**: A caller who listened to a menu or waited in a queue sent the first packets long before the second leg existed. With fingerprints of new flows only, those calls can never be matched, and they are the usual ones in a contact center.
- **Trade-off**: More whole packets reach user space for short periods, and the agent does more work on a busy host. The amount has a fixed limit; what exceeds it is not fingerprinted, and is counted. The cost is measured before the feature is accepted (007 FR-029).
- **Specifications reviewed**: 001 (FR-012 amended), 007 (FR-011), 010 (its captures have priority in the same limit, unchanged).
- **Revisit if**: The measured cost takes the agent out of its budgets; the agent then returns to the first packets of new flows.

## D23. Correlation settings in the web interface, external pairs through the API (constitution 1.0.6)

- **Decision**: Correlation methods, headers, limits, thresholds, margins and weights are changed in the UI and the API, as D20 does for rules and trunks. Addresses and credentials of platforms stay in the configuration file. Pairs of identifiers known by other platforms are sent by them to the API; Aztarn does not query their databases.
- **Why**: A threshold is adjusted while looking at the links it created. Receiving pairs works with any platform, without a driver for each database, a stored password or access to its network.
- **Trade-off**: Somebody writes a small script on the side of the platform.
- **Specifications reviewed**: 005 (FR-016, unchanged), 007 (FR-017, FR-023), 008 (FR-007 names the permission to send pairs).
- **Revisit if**: A platform cannot send anything and only allows queries.

## D24. Accounts replace tokens for people, and a call can belong to two tenants

- **Decision**: When the first administrator has their account ready, an API token opens only the monitoring screen of the web interface, unless an administrator allows more. Tokens go on unchanged in the API. A call between trunks of two tenants belongs to both, and each sees it whole.
- **Why**: A token has no second factor and does not say who the person is. Both tenants took part in such a call, and half a call can mislead (the same reason as for the node limits of 004).
- **Trade-off**: The team needs accounts from that moment on. Each tenant sees the numbers and addresses of the other in the calls between them. When a PBX makes two legs of the call, each tenant sees only its own.
- **Specifications reviewed**: 003 (its call row holds one tenant, and the plan of 008 extends it), 004 (FR-037, unchanged), 005 (FR-009, which left this choice to 008), 006 (FR-022, the same way of counting), 007 (FR-027, unchanged).
- **Revisit if**: Two tenants of one installation must not see each other's data even in the calls between them.

## D25. Who may do what is changed in the web interface, and tokens follow their owner (constitution 1.0.7)

- **Decision**: Accounts, roles, limits, tenants, API tokens and the mapping of provider groups are changed in the UI and the API, as D20 and D23 do for other definitions. Addresses and credentials of providers stay in the configuration file. The tokens of a person of a provider stop when nobody has confirmed the groups of that person for 30 days (configurable).
- **Why**: People and customers change every week, and editing a file on the server for each one is not practical. Without the second rule, the tokens of somebody who left the organization would work until they expire.
- **Trade-off**: With OIDC only a sign-in or an open session confirms the groups, so a person who only uses tokens has to sign in once a month. A program that must not depend on a person uses a token without an owner.
- **Specifications reviewed**: 003 (FR-005), 004 (FR-034, FR-037, unchanged), 008 (FR-011, FR-017, FR-018).
- **Revisit if**: Providers offer a standard way to say that an account was withdrawn that most of them support.

## D26. Alert rules in the web interface, destinations in the configuration file, no email yet (constitution 1.0.8)

- **Decision**: Alert rules and silences are changed in the UI and the API, as D20 does for analysis rules. The address and secret of each destination stay in the configuration file, as those of platforms and providers. Aztarn sends alerts to Alertmanager, Zabbix and webhooks, and not by email in this version. Operators can silence alerts.
- **Why**: A threshold is adjusted while looking at the calls. An address in the file cannot be changed by somebody who took over a session, to receive the alerts or to reach other services through the server. The other tools already send email and know about shifts. Whoever is on duty needs to silence planned work without waiting for an administrator.
- **Trade-off**: A new destination needs access to the server. An installation without any of those tools sees its alerts only on screen.
- **Specifications reviewed**: 003 (FR-005: rules, alerts and silences in the state directory, not in tables), 005 (FR-015, unchanged), 008 (FR-007 and FR-008: two more permissions, one of them for the built-in operator and listener, which FR-008 allows), 009 (FR-016 to FR-018, FR-023), 014 (its rules use this engine, unchanged).
- **Revisit if**: Small installations without other tools ask for email.
