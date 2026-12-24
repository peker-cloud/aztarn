---

description: "Task list for search and API (004)"
---

# Tasks: Search and API

**Input**: Design documents from `specs/004-search-api/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI and the spec's Testing Requirements make tests mandatory, and they are written before the code they verify. Go tests sit next to the code (`*_test.go`) with the 012 suite build tags; everything that needs a database carries the `storage` tag. Every test function carries `// Requirements: 004/FR-xxx`; success criteria are named in the comment text, not in that line.

**Organization**: One phase per user story, in the plan's delivery order: US1, US2, US3, US5, US4, US6. Live calls (US5) come before deep search (US4), although both are P2, because they are smaller and 005 waits for them.

**Upstream dependencies**: 002 (live hub, shards, write queue, admin socket, configuration, events), 003 (both storage backends, contract tests, backup) and 012 (test kits, golden runner, bench harness, docgen) are in place.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: User story the task belongs to (US1–US6)
- Every new source file starts with the SPDX header
- Every new user-facing string gets an English and a Spanish catalog entry
- Field constraints are cited as `data-model.md` `Entity.field`; the data model is canonical

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Packages, codes, configuration and metrics that every story uses.

- [X] T001 [P] Create package skeletons with SPDX headers and package docs: `internal/query`, `internal/query/sqlgen`, `internal/access`, `internal/accesslog`, `internal/search`, `internal/search/deep`, `internal/search/saved`, `internal/api`; add the `//aztarn:parser` marker only when a package gets its fuzz target
- [X] T002 [P] Register the codes AZ-1300 to AZ-1351 of [contracts/configuration.md](./contracts/configuration.md#error-codes-added) in `internal/errcode/search.go`, with en and es message keys in `internal/i18n/catalog/` (FR-013)
- [X] T003 [P] Configuration tests in `internal/collector/config/api_test.go`: every default, range and reload class of [contracts/configuration.md](./contracts/configuration.md); refused: another address than the local host without certificate or proxy (AZ-1310), fewer than 2 reader connections with the API enabled, more than 3 searches in standalone mode, only one of `cert_file` and `key_file`, a key file readable by others, proxies `0.0.0.0/0` and `::/0`, `search.max_concurrent` not below `storage.postgres.reader_connections`, a default range above the maximum (FR-027, FR-032)
- [X] T004 Add the `api.*`, `search.*`, `deep_search.*`, `saved_searches.*`, `access_log.*` and `server.source_url` structs with `doc` tags and validation in `internal/collector/config/api.go`; update `testdata/collector/valid.yaml` and `invalid.yaml` (FR-032) (depends on T002, T003)
- [X] T005 [P] Register the metrics of [contracts/metrics.md](./contracts/metrics.md) in `internal/collector/metrics/metrics.go`, with tests in `internal/collector/metrics/metrics_test.go` that the label values are fixed sets (FR-031)
- [X] T006 [P] Test in `internal/agent/imports_test.go` that the import graph of the agent's own packages does not reach `internal/query`, `internal/access`, `internal/accesslog`, `internal/search` or `internal/api`, apart from the existing path through `internal/cli`, which the test names (R-23, 001 T110). Record the size of the binary before this feature in research.md R-23

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: The query language, the scope that every read requires, and the reading interface with its contract tests.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for the foundation (write first, see them fail)

- [X] T007 [P] Parser tests in `internal/query/parse_test.go`: the grammar and every example of [contracts/query-language.md](./contracts/query-language.md); precedence of `OR`; quotes and escapes; wildcards at both ends and inside a word; text without a field; for each mistake its code, position, length and accepted values; the limits of length, levels and conditions at their exact values (FR-001, FR-016, FR-017)
- [X] T008 [P] Write `FuzzQuery` in `internal/query/fuzz_test.go` (no crash; printing and parsing again gives the same tree; every accepted query compiles in both dialects without a character of its text in the statement) and `FuzzRange` for times and time zones (FR-002, FR-017; SC-005)
- [X] T009 [P] Range tests in `internal/query/timerange_test.go`: RFC 3339, `last`, local time with `tz`, UTC without either, days of 23 and 25 hours, a local time that happens twice or never, the default range, the maximum and its exception for exact numbers and Call-IDs also inside `OR` (FR-003, FR-005)
- [X] T010 [P] Evaluator tests in `internal/query/eval_test.go`: the three-valued table of R-02, absent lists, `field:none` and its negation, ASCII case rules, numbers by digits (FR-016, R-02 to R-04)
- [X] T011 [P] Statement tests in `internal/query/sqlgen/sqlgen_test.go`: a golden statement per field, operator and dialect; the allow-list of tokens; an SQL injection corpus in `testdata/query/injection.txt` that only ever appears among the parameters; the scope present in every statement (FR-002, FR-026)
- [X] T012 [P] Scope tests in `internal/access/scope_test.go`: the zero value allows nothing; a node limit accepts a call that one allowed node observed; a list of nodes at its bound (FR-035)
- [X] T013 Contract tests of `Search` and `ReadCall` for the rules of [contracts/storage-reading.md](./contracts/storage-reading.md) in `internal/storage/contracttest/search.go`, with an independent plain reference in `internal/storage/contracttest/reference.go` that does not import the evaluator; include calls stored under another day than their start, days that overlap, a day dropped during a step, cancellation, and a timeout that leaves the connection usable (FR-003, FR-018, FR-033; SC-007) (depends on T020)

### Implementation

- [X] T014 Implement the catalog in `internal/query/catalog.go` with every field of [contracts/query-language.md](./contracts/query-language.md#fields) and `data-model.md` `Field.name`, `Field.aliases`, `Field.type`, `Field.operators`, `Field.values`, `Field.where`, `Field.indexed`, `Field.measured`, `Field.unit` and `Field.description` (FR-016, R-24)
- [X] T015 Implement the parser and its errors in `internal/query/parse.go` with `data-model.md` `Query.text`, `Query.root` and `Query.condition`; add the `//aztarn:parser` marker (FR-001, FR-017) (depends on T014)
- [X] T016 [P] Implement ranges in `internal/query/timerange.go` with `data-model.md` `Query.range`, embedding `time/tzdata` (FR-003, FR-005, R-23)
- [X] T017 Implement the three-valued evaluator and the ASCII fold in `internal/query/eval.go` (R-02, R-03) (depends on T015)
- [X] T018 [P] Implement `Identity` and `Scope` in `internal/access/identity.go` and `internal/access/scope.go` with `data-model.md` `Identity.kind`, `Identity.id`, `Identity.name`, `Identity.permissions` and `Scope` (FR-026, R-19)
- [X] T019 Implement the statements for PostgreSQL and SQLite in `internal/query/sqlgen/{sqlgen,postgres,sqlite}.go`: digits as ranges of text, `position` and `instr`, guarded lists with the quick test of the whole list, blocks of addresses, scope of nodes (FR-002, R-03 to R-05) (depends on T017, T018)
- [X] T020 Extend `Reader` with `Search` and its types in `internal/storage/search.go` as in [contracts/storage-reading.md](./contracts/storage-reading.md), and `ReadCall` with a `Scope` in `internal/storage/storage.go` (the other methods are added by T056 and T079, which implement them), and adapt its callers in `internal/cli/storage.go`, `internal/storage/goldenstage/` and the tests (R-19) (depends on T015, T018)

**Checkpoint**: the language parses, evaluates and compiles; the contract tests compile without an implementation; all existing suites pass.

---

## Phase 3: User Story 1 – Find a call in seconds (Priority: P1) 🎯 MVP

**Goal**: Searches by number, Call-ID and address over a time range, with pages, a timeout and exact partial results; a call opens wherever it is.

**Independent Test**: A day of 2.4 million rows is loaded; typical searches are compared with the reference and timed. Through Go interfaces; the network arrives with US3.

### Tests for User Story 1

- [X] T021 [P] [US1] Run the search contract tests on PostgreSQL in `internal/storage/postgres/search_test.go`, and check that the plan of a number, Call-ID and address search uses their index (FR-018, R-04)
- [X] T022 [P] [US1] Run them on SQLite in `internal/storage/sqlite/search_test.go`, and check which index leads for a rare number, a frequent code and both together (FR-018, R-07)
- [X] T023 [P] [US1] Step tests with the fake clock and a scripted reader in `internal/search/search_test.go`: newest first; step sizes; the timeout on the first, a middle and the last step; `complete_from` exact in each; an empty partial page; continuing gives the rest without repetition; default range; days before the oldest stored one; a day dropped meanwhile; a requester that leaves ends the step; an indexed condition that matches most of a day beside one that never matches is cut to shorter steps and advances on every page; nothing covered gives AZ-1309 and never the same cursor again (FR-003, FR-005, FR-019; SC-006)
- [X] T024 [P] [US1] Cursor tests and `FuzzCursor` in `internal/search/cursor_test.go`: another query, range, endpoint or token is refused (AZ-1306), and so is a cursor made or changed outside the collector, so that no search starts without its record; the key survives a restart; relative ranges stay fixed; calls stored while paging (FR-014)
- [X] T025 [P] [US1] Limit tests in `internal/search/limit_test.go`: 3 at a time, 2 per identity, the wait of 2 s as part of the timeout, freed after a timeout and a disconnection, and one connection always left to open calls (FR-019, R-09)
- [X] T026 [P] [US1] Opening tests in `internal/search/open_test.go`: a call live, closing, waiting in the queue and stored is found at every moment of a replay by the same UUID; the states of 003; late additions, corrections, rehydrated; outside the scope equal to unknown (FR-020, FR-035, R-10)

### Implementation for User Story 1

- [X] T027 [US1] Implement `Search` for PostgreSQL in `internal/storage/postgres/search.go`: days by stored start times, statement timeout from what is left, cancellation, `ErrDayDropped` (FR-003, FR-004) (depends on T019, T020)
- [X] T028 [US1] Implement `Search` for SQLite in `internal/storage/sqlite/search.go`: files of the step merged by start time, the probe of 2,000 entries and `INDEXED BY` (FR-018, R-07) (depends on T019, T020)
- [X] T029 [US1] Implement the signed cursor in `internal/search/cursor.go`, with its key through `internal/collector/state` and the `//aztarn:parser` marker (FR-014, R-08)
- [X] T030 [US1] Implement steps with their limit and cuts, page and partial results in `internal/search/search.go` with `data-model.md` `Query.limit`, `Search page.calls`, `Search page.range`, `Search page.partial`, `Search page.complete_from`, `Search page.oldest_stored`, `Search page.next` and `Search page.took_ms` (FR-003, FR-005, R-05) (depends on T027 to T029)
- [X] T031 [US1] Implement the limits on simultaneous searches in `internal/search/limit.go` and use them in `internal/search/search.go` (FR-019) (depends on T030)
- [X] T032 [P] [US1] Copy a live call between two messages in `internal/collector/assembly/copy.go`, one at a time per shard, and find a waiting record in `internal/collector/writeq/queue.go`; the live index in `internal/collector/live/index.go` gives a call up only after the queue has it (FR-020, R-10)
- [X] T033 [US1] Implement opening a call in `internal/search/open.go`: live, queue, storage (FR-020) (depends on T032)
- [X] T034 [US1] Add the profile `search` in `bench/profiles/search.yaml` and `tools/bench/search.go`: one day of 2.4 million rows without detail, the mix of indexed and broad searches, p50, p95 and the size of the data set in the report; budgets in `bench/budgets.yaml` for SC-001, SC-002 and SC-006. Measure, and replace the first figures of research.md R-05 and R-07 with these (depends on T030)

**Checkpoint**: a call is found by number and opened in both modes; the first speed figures of the product itself exist.

---

## Phase 4: User Story 2 – Combine filters (Priority: P1)

**Goal**: Every field, comparison, `OR`, negation and scope gives exactly the calls of the reference.

**Independent Test**: Each field and combination over the golden set, in both modes, against the reference.

### Tests for User Story 2

- [X] T035 [P] [US2] Golden expectations per field and for the combinations of the reference page in `internal/storage/contracttest/fields.go`, run by both backends (FR-001, FR-016, FR-018; SC-007)
- [X] T036 [P] [US2] Random queries with a fixed seed in `internal/storage/contracttest/random.go`: reference, evaluator, PostgreSQL and SQLite agree; under a minute per run (FR-018; SC-007)
- [X] T037 [P] [US2] Scope tests over a data set of three nodes in `internal/storage/contracttest/scope.go`: no answer, count, error or `oldest_stored` tells that a call outside the scope exists (FR-026, FR-035)

### Implementation for User Story 2

- [X] T038 [US2] Complete the fields that T035 to T037 show missing or different in `internal/query/sqlgen/`, `internal/query/eval.go`, `internal/storage/postgres/search.go` and `internal/storage/sqlite/search.go`: lists, loss and jitter of either direction, release by name and cause, address blocks in SQLite (FR-001, R-03, R-07)
- [X] T039 [US2] Report `not_measured` in `internal/search/search.go`, from the catalog (FR-016)
- [X] T040 [US2] Measure the broad filters with the profile of T034 and record them in research.md R-05; decide there on the quick test for lists (R-06)

**Checkpoint**: the language is complete for stored calls.

---

## Phase 5: User Story 3 – Automate with the API (Priority: P1)

**Goal**: Tokens, one access decision, the access record, and the HTTP API with its generated document. Nothing listens before the access check exists.

**Independent Test**: The curl examples of the guide and a client generated from the document work against a test instance.

### Tests for User Story 3

- [X] T041 [P] [US3] Token tests in `internal/access/tokens_test.go`: the secret appears once and never in the files, logs or errors; every rule of `data-model.md` "API token"; states with the fake clock; atomic writes and damaged files; last use written apart; constant-time comparison (FR-034, FR-036, FR-037)
- [X] T042 [P] [US3] Decision tests in `internal/access/decide_test.go`: every permission with and without those it needs, `deep_search` without `calls.view_raw` refused; a token with nodes on endpoints of the whole installation (FR-026, FR-035)
- [X] T043 [P] [US3] Access record tests in `internal/accesslog/accesslog_test.go`: fields, chain, rotation by day and size, retention and size limit with the event and the period lost, a full disk refuses (AZ-1341) and leaves the audit untouched, failures summarized per address, 10,000 addresses, no part of a token that is not valid (FR-030)
- [X] T044 [P] [US3] Command tests in `internal/cli/collector_api_token_test.go`: outputs in en and es, JSON, exit codes, the notice for `--node`, the warning for a node that is not enrolled, refusal without audit (FR-034, FR-035, FR-036)
- [X] T045 [P] [US3] Authorization matrix in `internal/api/matrix_test.go`, generated from the endpoint table: without identity, expired, revoked, without permission, outside the scope, node limit; an endpoint without a declared permission fails (FR-012, FR-026; SC-010)
- [X] T046 [P] [US3] Server tests in `internal/api/server_test.go`: error structure and request ID, headers of every answer, no CORS, sizes, connections and times, unknown parameters refused, rates per token and address, neither failures nor refused requests of one token affect another token of the same address, `Retry-After` (FR-012, FR-013, FR-028)
- [X] T047 [P] [US3] Network tests in `internal/api/tls_test.go`: renewal without restart, a pair that does not load keeps the previous one (AZ-1311), events at 14 days and after expiry (AZ-1312), TLS 1.1 refused; proxies: connections from elsewhere closed, client address from the header, a forged header ignored, HTTPS stated by the proxy (FR-027)
- [X] T048 [P] [US3] Endpoint tests in `internal/api/calls_test.go` and `internal/api/aggregates_test.go` over both backends: the answers of [contracts/rest-api.md](./contracts/rest-api.md); raw SIP as text and base64; without the permission no raw content; one access record per search and not per page; storage unavailable gives 503 (FR-010, FR-014, FR-020, FR-021, FR-030)
- [X] T049 [P] [US3] Document tests in `internal/api/openapi_test.go`: references resolve, every endpoint appears, every answer of the tests matches its schema (checker in `internal/testkit/openapi`, which T065 uses too), nothing removed or changed against `internal/api/testdata/openapi-baseline.json` (FR-011, FR-029; SC-004)
- [X] T050 [P] [US3] Contract tests of `SumAggregates` and `Transactions` in `internal/storage/contracttest/sums.go`: corrections of a minute, steps in a time zone with 23 and 25 hours, groups beyond 100 in `other`, partial ranges, node scope (FR-021, R-11, R-24)

### Implementation for User Story 3

- [X] T051 [US3] Implement the token store in `internal/access/tokens.go`, with its files through `internal/collector/state`: `data-model.md` `API token.id`, `API token.secret_sha256`, `API token.name`, `API token.permissions`, `API token.nodes`, `API token.created_at`, `API token.created_by`, `API token.expires_at`, `API token.revoked` and `API token.last_used_at`; calls registered functions when a token ends, with a sweep every second (FR-034, FR-036, R-18)
- [X] T052 [US3] Implement the decision in `internal/access/decide.go` (FR-026) (depends on T051)
- [X] T053 [US3] Implement the access record in `internal/accesslog/accesslog.go` with `data-model.md` `Access record.at`, `Access record.id`, `Access record.who`, `Access record.from`, `Access record.action`, `Access record.object`, `Access record.result`, `Access record.count`, `Access record.until` and `Access record.prev`; share the chain of lines with `internal/collector/admin/audit.go` instead of copying it (FR-030, R-21)
- [X] T054 [US3] Add the actions `api_token.create`, `api_token.list` and `api_token.revoke` to `internal/collector/admin/server.go` and `client.go`, audit before action (FR-034, FR-036) (depends on T051)
- [X] T055 [US3] Add the commands of [contracts/cli.md](./contracts/cli.md) in `internal/cli/collector_api_token.go`, registered in `internal/cli/collector.go` (FR-034) (depends on T054)
- [X] T056 [P] [US3] Implement `SumAggregates` and `Transactions` in `internal/storage/postgres/sums.go` and `internal/storage/sqlite/sums.go`, and their steps and bounds in `internal/search/sums.go` (FR-021, R-11, R-24)
- [X] T057 [US3] Implement the endpoint table and the router made from it in `internal/api/routes.go`, and the server with its limits, headers, errors and rates in `internal/api/{server,errors,ratelimit}.go` (FR-012, FR-013, FR-026, FR-028, R-16) (depends on T052, T053)
- [X] T058 [US3] Implement certificate and proxies in `internal/api/tls.go` with `data-model.md` `Certificate.cert_modified`, `Certificate.key_modified`, `Certificate.not_after` and `Certificate.load_error` (FR-027, R-20) (depends on T057)
- [X] T059 [US3] Implement search and call detail in `internal/api/calls.go`, written as a stream (FR-010, FR-020) (depends on T031, T033, T057)
- [X] T060 [P] [US3] Implement counts and transactions in `internal/api/aggregates.go` and `internal/api/transactions.go` (FR-010, FR-021) (depends on T056, T057)
- [X] T061 [P] [US3] Implement version, fields, nodes, enrollment, and collector status, events and storage in `internal/api/{meta,nodes,collector}.go`, with the audit actions of 002 for enrollment and revocation (FR-010, FR-016, FR-035) (depends on T057)
- [X] T062 [US3] Generate the OpenAPI document from the table (described by `internal/api/openapi.go`) and the Go types into `internal/api/openapi.json`, serve it, and add `docgen:api` in `tools/docgen/gen/api.go` with the field table; the drift check covers both (FR-011, R-17) (depends on T059 to T061)
- [X] T063 [US3] Open the API in `internal/collector/run.go` after storage and tokens, stop it on shutdown, apply reloads in `internal/collector/reload.go`, and add the lines of [contracts/cli.md](./contracts/cli.md) to `internal/collector/status.go` (FR-027, FR-032) (depends on T058 to T061)
- [X] T064 [US3] Include tokens and access record in backups. A restore with `--replace` sets the previous access record aside as it does with the audit, keeps the revocations known there, and names the tokens that came back, in `internal/storage/backup/{backup,restore}.go` and `internal/cli/backup.go`, with tests in `internal/storage/backup/restore_test.go` written first (FR-030, FR-033, FR-036, R-18, R-21) (depends on T051, T053)
- [X] T065 [US3] Integration test in `internal/collector/integration_api_test.go`: collector, token by command, search, open, counts, revocation; the write queue and ingest are unaffected while searches run; no query, number or token of the run appears in the logs at any level or in the metrics (FR-010, FR-031, FR-036; SC-012)
- [X] T066 [US3] Add the profile `api-open` in `bench/profiles/api-open.yaml` and `tools/bench/api.go`, with the budget of SC-008, and measure it (depends on T063)
- [X] T067 [US3] Write `docs/en/integrations/api-guide.md`, the token part of `docs/en/administration/sso-and-tokens.md` and `docs/en/user-guide/search.md`, with their Spanish versions; every example runs as written against the instance of T065 (depends on T063)

**Checkpoint**: P1 is complete. An engineer creates a token, finds a call with curl and opens it.

---

## Phase 6: User Story 5 – Watch calls in progress with the same filters (Priority: P2)

**Goal**: Live calls and events through the API, with the language of the search.

**Independent Test**: Subscribers with several filters during a replay receive exactly the events computed from the replay.

### Tests for User Story 5

- [X] T068 [P] [US5] Hub tests in `internal/collector/live/hub_test.go`: queries instead of the filter of 002, a call that begins and stops matching, scope by node that arrives later, overflow with its gap, one update per call and second (FR-015, FR-035)
- [X] T069 [P] [US5] Stream tests in `internal/api/live_test.go`: current calls and `ready`; reconnection with `gap`; heartbeat; a slow reader affects nobody; `end` for expiry, revocation within 5 s, duration and shutdown; streams per token and in total; a field without live meaning refused; access records for `/live/calls` and at start and end of a stream (FR-015, FR-028, FR-030, FR-036; SC-012)

### Implementation for User Story 5

- [X] T070 [US5] Replace `Filter` by a compiled query over the index row in `internal/collector/live/{hub,index}.go`, publish the row before the change from `internal/collector/assembly/shard.go` and `evict.go`, and adapt the tests of 002 that use the filter (FR-015, R-15)
- [X] T071 [US5] Implement `/live/calls` and `/live/events` in `internal/api/live.go`, ended by the token store of T051 (FR-015, FR-036) (depends on T070)
- [X] T072 [US5] Add the profile `live-api` in `bench/profiles/live-api.yaml` and `tools/bench/live_linux.go`: 100 subscribers with filters, from at least 25 tokens, at the sustained load, delay up to the subscriber, with the budget of SC-009; measure it (depends on T071)
- [X] T073 [US5] Add the live part to `docs/en/integrations/api-guide.md` and its Spanish version, and regenerate the document (depends on T071)

**Checkpoint**: 005 can build its live panel.

---

## Phase 7: User Story 4 – Search inside raw SIP when needed (Priority: P2)

**Goal**: Background jobs that find text in messages without harming ingest or searches.

**Independent Test**: Jobs over large ranges while the load is measured: limits, progress, cancellation and correct matches.

### Tests for User Story 4

- [X] T074 [P] [US4] Matching tests in `internal/search/deep/match_test.go`: text and expressions, case, headers repeated, compact and folded, method and code in the same message; the quick test never changes a result, letters outside ASCII included; `FuzzMatch` compares with and without it; an expression made to consume time grows linearly (FR-006, FR-022, R-13)
- [X] T075 [P] [US4] Worker tests with the fake clock in `internal/search/deep/worker_test.go`: busy time under the share over every 10 s with one and two jobs; read rate; pause by queue and drops, and return; time and result limits with the reason; cancellation within one second (FR-007, FR-008, FR-023; SC-003)
- [X] T076 [P] [US4] Job tests in `internal/search/deep/jobs_test.go`: every transition of `data-model.md` "Deep search job"; queue positions and its limit; restart gives `interrupted`; expiry and the bounds of kept jobs; a full disk ends the job as `failed`; the end of a token cancels its jobs within 5 s (FR-007, FR-008, FR-024, FR-036)
- [X] T077 [P] [US4] Contract tests of `Details` in `internal/storage/contracttest/details.go`: late additions of another day, absent, too large and unreadable blocks, a dropped day; its connection never takes the turn of a search (FR-007, FR-033)
- [X] T078 [P] [US4] Endpoint tests in `internal/api/deep_test.go`: create, list, matches while it runs, cancel, another token sees nothing, `settings.manage` with `deep_search` sees all and alone sees nothing, an access record for the first page of matches, calls no longer in the scope left out, `header:` refused in a search (FR-006, FR-024, FR-030)

### Implementation for User Story 4

- [X] T079 [P] [US4] Implement `Details` in `internal/storage/postgres/details.go` and `internal/storage/sqlite/details.go`, with the reserved connection (R-12)
- [X] T080 [P] [US4] Implement matching and the quick test in `internal/search/deep/match.go`; add the `//aztarn:parser` marker (FR-022, R-13)
- [X] T081 [US4] Implement jobs and their files in `internal/search/deep/jobs.go` with `data-model.md` `Deep search job.id`, `Deep search job.owner`, `Deep search job.nodes`, `Deep search job.query`, `Deep search job.range`, `Deep search job.text`, `Deep search job.regex`, `Deep search job.case_sensitive`, `Deep search job.header`, `Deep search job.method`, `Deep search job.code`, `Deep search job.state`, `Deep search job.reason`, `Deep search job.progress`, `Deep search job.matches`, `Deep search job.skipped`, `Deep search job.created_at`, `Deep search job.started_at`, `Deep search job.ended_at` and `Deep search job.expires_at`, and the matches with `Deep search match.call_uuid`, `Deep search match.first_at`, `Deep search match.hop`, `Deep search match.late`, `Deep search match.node`, `Deep search match.message`, `Deep search match.captured_at`, `Deep search match.offset`, `Deep search match.context` and `Deep search match.encoding` (FR-008, FR-024, R-14)
- [X] T082 [US4] Implement the worker, its time budget and pauses in `internal/search/deep/worker.go`, and start it in `internal/collector/run.go` with the fill of the write queue and the drops (FR-007, FR-023, R-12) (depends on T079 to T081)
- [X] T083 [US4] Implement the endpoints in `internal/api/deep.go` and regenerate the document (FR-006, FR-010) (depends on T082)
- [X] T084 [US4] Leave the directory of the jobs out of backups in `internal/storage/backup/backup.go`, with a test (FR-033)
- [X] T085 [US4] Add the profile `deep-search` in `bench/profiles/deep-search.yaml` and `tools/bench/deep.go`: processor share, effect on searches and drops at the sustained load, with the budgets of SC-003; measure it and replace the estimate of research.md R-12 (depends on T083)
- [X] T086 [US4] Write `docs/en/user-guide/deep-search.md` and its Spanish version (depends on T083)

**Checkpoint**: P2 is complete.

---

## Phase 8: User Story 6 – Keep and share searches (Priority: P3)

**Goal**: Named searches, private or shared, with results that follow the reader.

**Independent Test**: Two tokens save, list, run, change, share and delete searches.

### Tests for User Story 6

- [X] T087 [P] [US6] Tests in `internal/search/saved/saved_test.go`: every rule of `data-model.md` "Saved search", a query that a later version cannot read, a change over another change (AZ-1333), what happens when the owner's token is removed (FR-009, FR-025)
- [X] T088 [P] [US6] Endpoint tests in `internal/api/saved_test.go`: visibility between two tokens, results by the reader's scope, relative ranges computed when run (FR-009)

### Implementation for User Story 6

- [X] T089 [US6] Implement the store in `internal/search/saved/saved.go` with `data-model.md` `Saved search.id`, `Saved search.name`, `Saved search.query`, `Saved search.range`, `Saved search.owner`, `Saved search.shared`, `Saved search.created_at`, `Saved search.updated_at` and `Saved search.version`; its file is part of backups (FR-009, FR-025, FR-033)
- [X] T090 [US6] Implement the endpoints and the parameter `saved` in `internal/api/saved.go` and `internal/api/calls.go`, and regenerate the document (FR-009, FR-010) (depends on T089)
- [X] T091 [US6] Add saved searches to `docs/en/user-guide/search.md` and its Spanish version (depends on T090)

**Checkpoint**: every story works.

---

## Phase 9: Polish & Cross-Cutting Concerns

- [X] T092 [P] Write exposing the API in `docs/en/installation/collector-configuration.md`, `docs/en/security/hardening.md` and `docs/en/security/firewall.md` (certificate, reverse proxy, port 9063), with their Spanish versions (FR-027)
- [X] T093 [P] Write the access record in `docs/en/security/audit-log.md` and the new surfaces in `docs/en/security/threat-model.md`, with their Spanish versions (FR-030)
- [X] T094 [P] Update `docs/en/operations/{backup-and-restore,capacity,monitoring,troubleshooting}.md` and `docs/en/testing/benchmarks.md` with the measured figures, revoked tokens after a restore, the additional database connection of deep searches and counts by first node, with their Spanish versions
- [X] T095 Load test in `internal/collector/integration_search_load_test.go`: searches, streams and a deep search together during heavy ingest, without drops, with every search inside its timeout plus one second (FR-019, FR-023; SC-003, SC-006)
- [X] T096 Check memory and size: the idle collector stays under 100 MB with the API open (`collector-idle`), and the growth of the binary is recorded in research.md R-23
- [X] T097 Run the fuzz targets `FuzzQuery`, `FuzzRange`, `FuzzCursor` and `FuzzMatch` for the configured time, and add what they find to `testdata/` (SC-005)
- [X] T098 Run every section of [quickstart.md](./quickstart.md) on Linux as written, generate a client from the document with an external tool in a container, and correct what differs
- [X] T099 Gates: `make check`, `make test`, `make bench` with the state of each success criterion recorded here. SC-001 to SC-003 with 30 days stay open until the reference hardware runs them. SC-011 needs a person who has never used Aztarn
- [X] T100 Compare the code with spec, contracts and data model, and correct the documents where the implementation decided something else

### State of the success criteria (T099, 2026-12-24)

Measured on the development machine, with the sizes stated in research.md R-22.

| Criterion | State |
|---|---|
| SC-001, SC-002 | Met over one day of 2.4 million calls without detail (11 and 30 ms). **Open**: 30 days of that size, on the reference hardware |
| SC-003 | Met: at most 49.6 % of a processor over 10 s, searches at most 9 % slower, no drops, at 50 short calls per second. **Open**: beside 5,000 simultaneous calls, on the reference hardware |
| SC-004 | Met: a test compares the document with the endpoints. A client generated with an external tool compiles and works |
| SC-005 | Met: `FuzzQuery`, `FuzzRange`, `FuzzCursor` and `FuzzMatch`, 60 s each, without findings, so nothing was added to `testdata/` |
| SC-006 | Met: at most 0.11 s over the limit with three broad searches at a time |
| SC-007 | Met, with PostgreSQL and SQLite |
| SC-008 | Met: 25.9 ms, with 331,395 calls in 30 days. **Open**: the full size, as in 003 |
| SC-009 | Met: 1.39 s with 100 subscribers, without the steps of the clock (R-22) |
| SC-010, SC-012 | Met |
| SC-011 | **Open**: needs a person who has never used Aztarn |

What the last phase changed: two schemas of the document were renamed, because the generated Go client did not compile; `aztarn collector access-record verify` was added, because nothing could check the chain of the access record; and the benchmarks leave steps of the clock out of delays.

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (1)** has no dependencies. **Foundational (2)** needs it and blocks every story.
- **US1 (3)** needs phase 2.
- **US2 (4)** needs US1, because it completes the same statements.
- **US3 (5)** needs US1 for its main endpoints. Tokens, access record and counts (T041 to T044, T050 to T056) can start after phase 2.
- **US5 (6)** needs the server and tokens of US3.
- **US4 (7)** needs the search of US1 and the server of US3. It does not need US5.
- **US6 (8)** needs US3. It does not need US4 or US5.
- **Polish (9)** needs all stories. T092 and T093 can start after US3.

### Within Each User Story

- Tests are written first and fail before the implementation.
- Storage before the service, the service before the endpoints, the endpoints before benchmarks and guides.
- Touched by several tasks, one after another: `internal/api/routes.go`, `internal/api/openapi.json`, `internal/api/calls.go`, `internal/collector/run.go`, `internal/storage/backup/backup.go`, and the pages `user-guide/search.md` and `integrations/api-guide.md`.

### Parallel Opportunities

- Setup: T001, T002, T003, T005 and T006.
- Foundational tests T007 to T012; then T016 and T018 beside the parser.
- US1 tests T021 to T026; PostgreSQL (T027) beside SQLite (T028) and the copy of live calls (T032).
- US2 tests T035 to T037.
- US3 tests T041 to T050; T056 beside tokens and access record; T060 beside T061.
- US5 tests T068 and T069; US4 tests T074 to T078, then T079 beside T080; US6 tests T087 and T088.
- Documentation T092 to T094.

## Parallel Example: User Story 1

```text
Task: "Search contract tests on PostgreSQL in internal/storage/postgres/search_test.go"
Task: "Search contract tests on SQLite in internal/storage/sqlite/search_test.go"
Task: "Step tests in internal/search/search_test.go"
Task: "Cursor tests in internal/search/cursor_test.go"

Then:
Task: "Search for PostgreSQL in internal/storage/postgres/search.go"
Task: "Search for SQLite in internal/storage/sqlite/search.go"
Task: "Copy of a live call in internal/collector/assembly/copy.go"
```

## Implementation Strategy

### MVP First

1. Phases 1 and 2: language, scope, reading interface.
2. Phase 3 (US1): searches and opening a call, correct and measured, through Go interfaces.
3. Stop and validate the speed before building on it.

US1 alone has no way in from outside. The first version that a person can use is US1 with US3.

### Incremental Delivery

1. US1: calls are found and opened.
2. US2: every filter.
3. US3: tokens and API; the P1 scope is complete.
4. US5: live calls, which unblock 005.
5. US4: deep search.
6. US6: saved searches.
7. Polish: guides, load, fuzzing, gates.

## Notes

- [P] tasks touch different files and do not depend on incomplete tasks.
- Commit after each phase; the maintainer commits.
- If a task shows that the spec or a contract is wrong, the document is corrected first, then the code.
- PostgreSQL for the tests comes from the pinned container image (`make pull-test-images`) while Docker is running; without it, storage tests are reported as skipped.
- Tests use their own containers and databases, never one that is already running on the machine.
