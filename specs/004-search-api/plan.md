# Implementation Plan: Search and API

**Branch**: `004-search-api` | **Date**: 2026-12-23 | **Spec**: [spec.md](./spec.md)

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

Calls can be searched, opened, counted and followed live through a versioned HTTP API with tokens.

- **Language.** One parser and one field catalog. The same query becomes SQL for PostgreSQL, SQL for SQLite, or a test on a live call.
- **Search.** The range is read in time steps from newest to oldest. A search never outlives its timeout, and a partial answer says exactly what was covered and continues from there.
- **API.** One table declares every endpoint. Router, access check, OpenAPI document and authorization tests come from it. It listens on the local host unless the operator provides encryption.
- **Access.** Tokens created on the server, one access decision, and an access record apart from the audit.
- **Deep search.** One background worker that uses at most its share of the processor and pauses when ingest needs the server.
- **Live calls and saved searches** use the same language.

Decisions are in [research.md](./research.md) (R-01 to R-24).

## Technical Context

**Language/Version**: Go 1.27 (pinned through `toolchain` in `go.mod`), `CGO_ENABLED=0`.

**Primary Dependencies**: No new module (R-23). In use: `pgx/v5`, `modernc.org/sqlite`, `klauspost/compress`, `protobuf`. HTTP, TLS, JSON, regular expressions and time zones from the standard library.

**Storage**: No migration and no new index (R-06). Tokens, saved searches, jobs and access records are files in the state directory.

**Testing**: `make test` suites `unit`, `golden`, `storage`, `integration`; fuzz targets for query, cursor and time range; benchmark profiles `search`, `deep-search`, `api-open`, `live-api` (R-22).

**Target Platform**: Linux amd64 and arm64, server and standalone modes. The unit tests also run on Windows.

**Project Type**: Part of the single binary: packages of the collector and commands.

**Performance Goals**: Indexed search of a day under 500 ms at p95; opening a call under 200 ms at p95; live events in under 2 s with 100 subscribers; deep search within half a processor core.

**Constraints**: Collector and PostgreSQL share 2 vCPU and 4 GB; the idle collector stays under 100 MB; searches must not affect ingest. The agent imports none of the new packages.

**Scale/Scope**: 2.4 million calls per day; 30 days of calls; 200 tokens; 3 searches, 128 streams and 2 deep searches at a time by default.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | Messages in causal order with captured and corrected times, and every correction with source and size. Raw SIP unaltered, base64 when it is not valid text. Absent values are `null`, never match, and `not_measured` is stated (R-02). | Pass |
| II | Edge Processing / Minimal Footprint | Nothing changes on agents; a test keeps the new packages out of them. | Pass |
| III | Bounded Everything | Every search has range, page and timeout. Queries, searches, streams, connections, jobs, tokens, files and rates have limits ([data-model.md](./data-model.md#bounds)). | Pass |
| IV | Secure by Design | Parameters only (R-01). One access decision; reading without a scope does not compile (R-19). Local by default, encryption required beyond (R-20). Hashed secrets. Append-only access record (R-21). Parser fuzzed. | Pass |
| V | Write Once, Read Cheap | Searches read rows; blocks only when a call is opened or in a deep search. Counts from aggregates. No new index. | Pass |
| VI | Test-First with Golden Captures | Expected results come from an independent reference over the golden set, written before the backends. Budgets have benchmarks. | Pass |
| VII | One Language, One Binary | Go only, standard library. | Pass |
| VIII | English First, Localized Always | API and logs in English; command output and code catalog in en and es (AZ-1300 to AZ-1399). | Pass |
| IX | Configurable with Safe Defaults | Same rules as 002; a fresh install needs no key ([contracts/configuration.md](./contracts/configuration.md)). | Pass |
| X | Documentation Is Part of Done | Pages below, in en and es; field table and API reference generated. | Pass |
| XI | Simplicity and Deferred Options | No framework, no search engine, no SQL console, sort by time only. | Pass |
| XII | Neutral and Independent | No new dependency. The version endpoint offers the source code without a token. | Pass |
| XIII | Observable Itself | Metrics, status and events for searches, API, jobs, certificate and access record ([contracts/metrics.md](./contracts/metrics.md)). | Pass |
| XIV | Measure, Explain, Never Decide | Only what somebody asks for runs. Interrupted jobs do not restart by themselves. | Pass |
| XV | Professional Vocabulary | States such as `partial`, `stopped`, `interrupted`; no judgment words. | Pass |

**Gate result (pre-research)**: PASS. No exception needed.

**Gate result (post-design)**: PASS. Three notes are recorded under Complexity Tracking; none breaks a principle.

**Gate result (after `/speckit-analyze`, 2026-12-23)**: PASS after corrections. Two gaps against Principle IV were closed: cursors are signed, so that no search starts without its record (R-08), and matches of deep searches and queries of live calls are recorded (R-21). A restore over an installation keeps the access record and the known revocations (R-18, R-21).

## Project Structure

### Documentation (this feature)

```text
specs/004-search-api/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-24
├── data-model.md        # Phase 1: entities, states, bounds
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── query-language.md     # grammar, fields, errors
│   ├── rest-api.md           # endpoints, permissions, answers, live events
│   ├── configuration.md      # api.*, search.*, deep_search.*, access_log.*; error codes
│   ├── cli.md                # api-token commands
│   ├── storage-reading.md    # new reads and the rules of both backends
│   └── metrics.md
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
internal/
├── query/                       # parser, catalog, three-valued evaluator, time ranges
│   └── sqlgen/                  # statements for PostgreSQL and SQLite
├── access/                      # identity, scope, the access decision, API tokens
├── accesslog/                   # access record: files, deletion, summaries of failures
├── chain/                       # hash chain of lines that audit and access record share
├── search/                      # steps, cursor, limits, counts per minute
│   ├── deep/                    # jobs, worker, matching, pause
│   └── saved/                   # saved searches
├── api/                         # endpoint table, server, TLS, rates, handlers, event stream
│   └── openapi.json             # generated, embedded
├── storage/
│   ├── storage.go               # new reads
│   ├── contracttest/            # search rules and the independent reference
│   └── postgres/, sqlite/       # their implementation; index choice in SQLite (R-07)
├── cli/collector_api_token.go
└── collector/
    ├── live/                    # filter by query, previous row in events
    ├── assembly/                # copy of a live call
    ├── writeq/                  # find a call that waits
    ├── admin/                   # token actions
    ├── config/                  # new keys
    └── run.go, reload.go, status.go
tools/
├── docgen/                      # docgen:api, field table
└── bench/                       # search, deep-search, api-open, live-api
docs/{en,es}/
├── user-guide/search.md, deep-search.md
├── reference/api.md             # generated
├── integrations/api-guide.md
├── administration/sso-and-tokens.md      # the tokens part; the rest belongs to 008
├── installation/collector-configuration.md, security/hardening.md, firewall.md   # exposing the API
├── security/audit-log.md, threat-model.md                                        # access record
├── operations/backup-and-restore.md, capacity.md, monitoring.md, troubleshooting.md
└── testing/benchmarks.md
```

**Structure Decision**: `query`, `access` and `search` are apart from `internal/collector` and from `api`, because the web UI (005), alerts (009) and exports (010) use them without going through HTTP. Only `api` knows HTTP, and only `sqlgen` knows SQL.

## Delivery order

1. Query language with its reference results and fuzzing.
2. Search in both backends; opening a call wherever it is (User Stories 1 and 2).
3. Tokens, access decision and access record, then the API with its table and document (User Story 3). Nothing listens before the access check exists.
4. Live calls (User Story 5).
5. Deep search (User Story 4).
6. Saved searches (User Story 6).
7. Benchmarks, and the documentation that was not written with its part.

Live calls come before deep search, although both have priority P2, because they are smaller and 005 waits for them.

## Changes to other specifications

- **004 spec**: three clarifications found while planning. The catalog says where each field works, because a stored call has no `method` (R-24). Deep search limits its read rate instead of an I/O priority that no reader can set (R-12). Counts by node follow the node that observed a call first (R-11). The analysis added: signed cursors, records of matches and live queries, deep search only together with view raw SIP, and what a restore keeps.
- **008** FR-007: the dependency between these permissions.
- **002** `contracts/live-events.md`: filter and event change (R-15). Nothing outside the collector uses them yet.
- **003** `contracts/storage-interface.md` and `backup-format.md`: new reads; what the backup includes and leaves out, and what a restore keeps.

## Complexity Tracking

No constitution violations. Three notes, recorded so the gates are honest:

| Item | Why | Simpler alternative rejected because |
|---|---|---|
| Access records are forced to disk once per second, not per record | A synchronous write per search would cost more than the search | A power failure can lose the last second; administrative actions keep the immediate write (R-21) |
| Broad filters without matches do not finish 7 days within the timeout | About 2.6 s per day of 2.4 million calls, measured for User-Agent | Another index would cost every write for a rare search (R-06); the answer is partial and continues |
| SC-001 to SC-003 with 30 days are not measured on the development machine | Its disk has no room for them | One full day is measured here and its size stated; the rest stays open until the reference hardware runs it (R-22) |
