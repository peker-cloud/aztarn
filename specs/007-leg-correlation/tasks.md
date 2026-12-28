---

description: "Task list for leg correlation (007)"
---

# Tasks: Leg Correlation

**Input**: Design documents from `specs/007-leg-correlation/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI and the spec's Testing Requirements make tests mandatory, and they are written before the code they verify. Go tests sit next to the code (`*_test.go`); those that need a browser carry the `e2e` or `security` tag of 012. Every test function carries `// Requirements: 007/FR-xxx`; success criteria are named in the comment text, not in that line.

**Organization**: One phase per user story, in the plan's delivery order: US2, US1 with a review of the look, US3 in two parts (collector, then agent), US4, US5. US2 comes before US1 because the whole call needs links to show.

**Upstream dependencies**: 001 (fingerprints, full-length set), 002 (summaries, closer, live events), 003 (day tables, migrations, backup), 004 (query language, access decision, API), 005 (call detail, ladder, live panel) and 006 (definitions, trunks, numbers, media table) are in place.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: User story the task belongs to (US1–US5)
- Every new source file, also JavaScript, CSS and SQL, starts with the SPDX header
- Every new user-facing string gets an English and a Spanish catalog entry
- Field constraints are cited as `data-model.md` `Entity.field`; the data model is canonical. Entities: `Leg`, `Link`, `Evidence`, `Group`, `CallDetail`, `Hello`, `Fingerprint`, `CorrelationDefinitions` (section `correlation`), `Token`
- "Review by the maintainer" is done by a person; nobody else sets `reviewed: true`

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Packages, codes, configuration, metrics, and tests that clean up after themselves.

- [X] T001 [P] Make the PostgreSQL container of the tests end by itself in `internal/testkit/pg/pg.go`: a label, a maximum life inside the container, and removal at the next start of those with that label that are older than it; test in `internal/testkit/pg/pg_test.go` that a killed test process leaves none after that time and that containers without the label are never touched
- [X] T002 [P] Create package skeletons with SPDX headers and package docs: `internal/correlation`, `internal/correlation/platform`, `internal/correlation/goldenstage`; test in `internal/agent/imports_test.go` that the agent reaches none of them, and in `internal/correlation/imports_test.go` that `correlation` reaches no storage, network or HTML
- [X] T003 [P] Register the codes AZ-1601 to AZ-1605 and AZ-1610 to AZ-1614 of [contracts/rest-api.md](./contracts/rest-api.md#errors) in `internal/errcode/correlation.go`, with en and es message keys in `internal/i18n/catalog/` (FR-010, FR-027)
- [X] T004 [P] Configuration tests of the collector in `internal/collector/config/correlation_test.go`: defaults, ranges and reload class of every key of [contracts/configuration.md](./contracts/configuration.md#collector); platforms with a repeated name, both or neither secret, more than 16; the warning of `insecure` with an address that is not local; a key for a method, header or threshold is refused as unknown (FR-018, FR-021, FR-023, FR-030)
- [X] T005 Add `correlation.*` with `doc` tags, validation and secrets read from the environment or a file in `internal/collector/config/`, absent from the diagnostic bundle; update `testdata/collector/valid.yaml` and `invalid.yaml` (FR-018, FR-021, FR-023, FR-030) (depends on T004)
- [X] T006 [P] Register the metrics of [contracts/configuration.md](./contracts/configuration.md#metrics) in `internal/collector/metrics/metrics.go` and `internal/agent/metrics/metrics.go`; test in their `metrics_test.go` that each label has a fixed set of values and that no Call-ID, number or header value can be one (FR-010)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: The step that receives legs, the groups, and links that are stored and read.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for the foundation (write first, see them fail)

- [X] T007 [P] Group tests in `internal/correlation/group_test.go`: legs by start and the first one as identifier; two groups join and every earlier identifier leads to the result; a rejected or withdrawn link divides it; a chain with one probable link makes the legs beyond it probable with the lowest confidence of the best path; 64 legs and `more`; the same result whatever the order of the links (FR-004, FR-019, FR-021; R-08, R-09)
- [X] T008 [P] Engine tests with the fake clock in `internal/correlation/engine_test.go`: legs that start, change and close; the window after the close; a full queue drops, counts and gives `pressure` without delaying the caller; the limit of memory frees the oldest hashes, then the oldest closed legs, with `limit`; the most certain method first and the others as evidence; two legs with one Call-ID never linked (FR-001, FR-004, FR-009, FR-016, FR-021, FR-030; R-01, R-18)
- [X] T009 [P] Link tests in `internal/storage/contracttest/links.go`, run by SQLite and PostgreSQL: migration of new and existing databases; every field and limit of `Link`; two rows by link, each on the day of its leg; the latest row counts; a group read from any leg, over several days, and with a leg whose day was dropped; `leg_link` days created and dropped whole with `call`; the writer cannot update or delete; backup and restore (FR-004, FR-009, FR-019, FR-028)
- [X] T010 [P] Definitions tests in `internal/definitions/correlation_test.go`: defaults, limits and validation of every field of the section with all errors and their path; only differences stored; the permission of the section; `definitions.json` of 006 is read unchanged (FR-002, FR-005, FR-012, FR-015, FR-023)
- [X] T011 [P] Summary tests in `internal/collector/assembly/correlate_test.go`: header values of the initial INVITE, `Replaces` as raw text, REFER observed, trunk, digits, times of ringing, answer and end, and addresses, codec, encryption and node of each flow; the same from an agent and from a HEP source; at most one change per second (FR-001, FR-013)

### Implementation

- [X] T012 Extend `Summary` and what fills it in `internal/collector/assembly/{correlate,call,shard}.go`, with the fields of `data-model.md` `Leg.call_uuid`, `Leg.call_id`, `Leg.nodes`, `Leg.started_at`, `Leg.ringing_at`, `Leg.answered_at`, `Leg.ended_at`, `Leg.trunk`, `Leg.headers`, `Leg.replaces`, `Leg.transfer` and `Leg.flows` (FR-001, FR-013, R-01) (depends on T011)
- [X] T013 Implement legs, links, evidence and groups in `internal/correlation/{leg,link,group}.go`, with `data-model.md` `Link.method`, `Link.kind`, `Link.confidence`, `Link.transfer`, `Link.state`, `Link.evidence`, `Link.found_at`, `Group.id`, `Group.legs`, `Group.more` (FR-004, FR-019, R-09) (depends on T007)
- [X] T014 Implement the engine with its queue, window, memory limit and the interface of a method in `internal/correlation/engine.go`, with `data-model.md` `Leg.outcomes` (FR-001, FR-002, FR-016, FR-021, FR-030) (depends on T008, T012, T013)
- [X] T015 [P] Add the section to the document, its defaults and validation in `internal/definitions/{document,defaults,validate,effective,diff}.go`, with `data-model.md` `CorrelationDefinitions.methods`, `CorrelationDefinitions.headers`, `CorrelationDefinitions.hosts`, `CorrelationDefinitions.fingerprint`, `CorrelationDefinitions.similarity` (FR-012, FR-023, R-12) (depends on T010)
- [X] T016 [P] Write the migrations `internal/storage/postgres/migrations/0004_correlation.sql` and that of a new SQLite family in `internal/storage/sqlite/migrations/`, with `data-model.md` `Link.id`, `Link.call_day`, `Link.call_uuid`, `Link.other_uuid`, `Link.other_day`, `Link.first`, `Link.method`, `Link.kind`, `Link.confidence`, `Link.transfer`, `Link.state`, `Link.evidence`, `Link.found_at`, `Link.at`, `Link.by_id`, `Link.by_name`, `Link.note`, its indexes and the storage-day type `leg_link` (FR-004, FR-009, R-08) (depends on T009)
- [X] T017 Write and read links and groups in `internal/storage/{storage,links}.go`, `internal/storage/postgres/links.go` and `internal/storage/sqlite/links.go`, level by level through the index, with `data-model.md` `Group.legs_expired`; carry them through `internal/collector/writeq/`, retention and `internal/storage/backup/` (FR-009, FR-019, FR-028, R-08) (depends on T013, T016)
- [X] T018 Run the engine beside the shards in `internal/collector/correlate.go` and `run.go`, server and standalone: definitions in use within 5 s, rows written once their leg is stored, order of the stop (FR-009, FR-023, FR-028) (depends on T005, T006, T014, T015, T017)
- [X] T019 Add `data-model.md` `CallDetail.correlation` to `internal/proto/call/v1/detail.proto`, generate with `tools/protogen`, and fill it at close in `internal/collector/closer/closer.go` without waiting for the engine; a link found later counts over it (R-17); tests in `internal/collector/closer/closer_test.go` and `internal/calldetail/calldetail_test.go`, with a block of 006 read as before (FR-016, R-17) (depends on T014)

**Checkpoint**: links given by a test are stored and read as groups in both engines; every existing suite passes; nothing links by itself yet.

---

## Phase 3: User Story 2 – Join legs that carry an identifier (Priority: P1) 🎯

**Goal**: Legs with `X-CID`, `Session-ID` or `Replaces` are linked from the first call, without configuration.

**Independent Test**: Golden captures with each identifier; groups, methods and evidence equal the expected ones.

### Tests (write first, see them fail)

- [X] T020 [P] [US2] Header tests in `internal/correlation/header_test.go`: exact value, spaces, 256 characters, several headers; `Session-ID` with its identifiers in any order, nil, and parameters; N legs give N − 1 links to the earliest; a header ignored by trunk of origin; `FuzzSessionID` (FR-002, FR-012, FR-014, R-02)
- [X] T021 [P] [US2] Constant value tests in `internal/correlation/shared_test.go`: more than 64 legs in 24 hours; a value that returns 6 seconds after its legs ended, and one that returns after 4; one call every 2 minutes with the same value leaves no link; a second carrier is not affected; links withdrawn also when their legs are only in storage, those with another method kept; set aside while it is still seen; 65,536 values (FR-014, FR-021, R-02)
- [X] T022 [P] [US2] Replaces tests in `internal/correlation/replaces_test.go`: tags in both orders, escaped characters, unknown dialog, dialog closed within the window, transfer mark also by a REFER; `FuzzReplaces` (FR-002, R-03)
- [X] T023 [P] [US2] Stage tests in `internal/correlation/goldenstage/stage_test.go` for the format of `expected/correlation.yaml` of 012, with several nodes in a case (FR-002)

### Implementation

- [X] T024 [P] [US2] Implement the method `header` in `internal/correlation/header.go` (FR-002, FR-012, FR-013) (depends on T014, T020)
- [X] T025 [US2] Implement the detection of constant values and the withdrawal of their links in `internal/correlation/shared.go`, read from their first leg in memory or in storage by `internal/collector/correlate.go`, with event AZ-1613 (FR-014) (depends on T018, T021, T024)
- [X] T026 [P] [US2] Implement the method `replaces` and the transfer mark in `internal/correlation/replaces.go`, and the parser of its text in `internal/sip/` (FR-002, R-03) (depends on T014, T022)
- [X] T027 [US2] Implement the golden stage in `internal/correlation/goldenstage/stage.go` and register it in `tools/testrun` and `tools/goldenadd` (FR-002) (depends on T023, T025, T026)
- [X] T028 [US2] Add with `tools/goldencases` the cases `legs-x-cid`, `legs-session-id`, `legs-constant-header`, `legs-second-carrier`, `legs-attended-transfer`, `legs-proxy-same-call-id` and `legs-conference` of [contracts/methods.md](./contracts/methods.md#golden-cases) in `testdata/golden/` (FR-002, FR-014; SC-001) (depends on T027)
- [X] T029 [US2] Integration test in `internal/collector/integration_correlation_test.go`: legs from an agent and from HEP linked in progress at most 5 s after the second one starts, on a new installation; storage slow and down; restart; server and standalone give the same (FR-001, FR-009, FR-012, FR-028; SC-004, SC-006) (depends on T018, T028)
- [X] T030 [US2] Review by the maintainer of the cases of T028 (depends on T028)

**Checkpoint**: two legs with an identifier are linked and stored.

---

## Phase 4: User Story 1 – See the whole call in one place (Priority: P1)

**Goal**: From any leg, one action opens the whole call: one flow, and the media of each leg.

**Independent Test**: With given links, open each leg and the whole call in both languages; order, labels and measurements equal those of each leg on its own.

### Tests (write first, see them fail)

- [X] T031 [P] [US1] Ladder tests in `internal/ladder/legs_test.go`: causal order inside each leg kept, also with offsets that would change it; order between legs by corrected time; largest correction; late messages; pages of 200 without repeating or losing any (FR-024, R-13)
- [X] T032 [P] [US1] Endpoint tests in `internal/api/group_test.go`: `group` and `group/flow` of [contracts/rest-api.md](./contracts/rest-api.md) with stored calls, in progress and mixed; no links gives `null`; a leg out of reach is only a number, and its identifier, link and evidence are absent, also when it is the first of the group; a link found after the close counts over the result in the block; expired legs and details; 17 legs give AZ-1605 (FR-004, FR-016, FR-024, FR-027)

### Implementation

- [X] T033 [US1] Implement the flow of several legs in `internal/ladder/legs.go` (FR-024, R-13) (depends on T031)
- [X] T034 [US1] Read a group from memory and storage with the access decision of each leg in `internal/collector/correlate.go` and `internal/api/group.go`, with `data-model.md` `Group.legs_hidden`; add both endpoints to `internal/api/routes.go` and `openapi.json` (FR-016, FR-024, FR-027, R-15) (depends on T018, T032, T033)
- [X] T035 [US1] Add the section of legs, the evidence and what each method says to the call detail in `internal/ui/{call,legs}.go`, by [contracts/pages.md](./contracts/pages.md) (FR-016, FR-024, FR-026) (depends on T034)
- [X] T036 [US1] Write the page of the whole call in `internal/ui/whole.go` and `internal/ui/assets/js/ladder.js`: legs, filter by leg, parts, choice of legs, media table of each leg in the order of the route, raw SIP with the record of 005 (FR-024) (depends on T034)
- [X] T037 [US1] Send `call_linked` for new and withdrawn links in `internal/collector/live/`, only to those who may see both legs, and show them in an open call in `internal/ui/assets/js/call.js`; tests in `internal/collector/live/hub_test.go` (FR-001, FR-027, R-14) (depends on T018, T035)
- [X] T038 [US1] Browser tests in `internal/ui/e2e/legs_test.go`: the five scenarios of the story in both languages and themes, one action from any leg, accessibility, without script, and SIP error codes red as everywhere (FR-024, FR-026, FR-027; SC-007) (depends on T036, T037)
- [X] T039 [P] [US1] Add the new texts and pages to the script corpus in `internal/ui/security/xss_test.go` and to `internal/api/matrix_test.go` and `internal/ui/access_test.go` (FR-024, FR-027) (depends on T036)
- [X] T040 [P] [US1] Write `docs/{en,es}/concepts/calls-legs-hops.md` and the parts about legs and the whole call in `docs/{en,es}/user-guide/call-detail.md` (FR-024) (depends on T036)

**Checkpoint**: MVP. A call with identifiers is seen as one.

---

## Phase 5: Review of the Look

- [X] T041 Take screenshots of the legs of a call and of the whole call with `tools/screenshots`, light and dark, en and es, into `docs/{en,es}/images/` (depends on T038)
- [X] T042 Review by the maintainer of those screenshots; corrections before the next screens (depends on T041)

---

## Phase 6: User Story 3 – Media fingerprints in the collector (Priority: P1)

**Goal**: Legs through a B2BUA that drops every header are linked by their audio, when both start together.

**Independent Test**: Golden captures of an anchoring B2BUA without transcoding, with it, SRTP, silence and shared recordings.

### Tests (write first, see them fail)

- [X] T043 [P] [US3] Fingerprint tests in `internal/correlation/fingerprint_test.go`: enters and leaves one host, two addresses of a node and of a defined host; lists shifted, with loss and a jitter buffer; 8 payloads, 60 %, 5 s with offsets applied; repeated payloads; confidence by the formula and never 100; the margin, and shared recordings give `ambiguous`; each reason of R-04 (FR-005, FR-015, FR-016)
- [X] T044 [P] [US3] Agent tests in `internal/agent/flow/fingerprint_test.go` and `internal/agent/pipeline/pipeline_test.go`: a payload equal to the one before does not count; it goes on for 3 s at most; no allocation by packet; `first_ns` (FR-015, FR-029, R-04)

### Implementation

- [X] T045 [US3] Before any change of the agent, take the profile `agent` three times with streams that start all the time, added to `tools/bench/agent_linux.go` and `bench/profiles/reference.yaml`, into `bench/reports/007-agent.md` (FR-029)
- [X] T046 [US3] Add `data-model.md` `Hello.addresses`, `Fingerprint.in_progress`, `Fingerprint.first_ns` and `Fingerprint.not_looked_at` to `internal/proto/agent/v1/agent.proto`; generate; send the addresses in `internal/agent/transport/` and keep them by node in `internal/collector/agentsrv/`; tests that an older agent and an older collector still work (FR-011, FR-015) (depends on T044, T045)
- [X] T047 [US3] Count only different payloads in `internal/agent/flow/fingerprint.go` and `internal/agent/pipeline/media.go`; regenerate the golden results that change and list them for the review of T051 (FR-015, R-04) (depends on T044, T046)
- [X] T048 [US3] Implement the index of hashes of 10 s in `internal/correlation/hashes.go` and the method `media_fingerprint` in `internal/correlation/fingerprint.go` (FR-005, FR-015, FR-016, FR-021) (depends on T014, T043, T046)
- [X] T049 [US3] Add with `tools/goldencases` the cases `legs-b2bua`, `legs-b2bua-two-nodes`, `legs-b2bua-silence`, `legs-b2bua-only-silence`, `legs-b2bua-two-addresses`, `legs-shared-recording`, `legs-transcoding`, `legs-srtp` and `legs-blind-transfer` in `testdata/golden/` (FR-015, FR-016; SC-002, SC-008) (depends on T047, T048)
- [X] T050 [US3] Integration test with two real agents through a B2BUA in `internal/collector/integration_media_test.go`: linked in progress within 5 s, also with an offset of 40 ms between nodes (FR-001, FR-015; SC-004) (depends on T049)
- [X] T051 [US3] Review by the maintainer of the cases of T049 and of the changes of T047 (depends on T049)

---

## Phase 7: User Story 3 – Streams in progress in the agent (Priority: P1)

**Goal**: A caller who waited in a queue is linked too, and the agent stays within its budgets.

**Independent Test**: The golden case with a wait in a queue, and the benchmark of the agent before and after.

- [X] T052 [P] [US3] Window tests with the fake clock in `internal/agent/flow/window_test.go`: opens with a new stream, 1 s, and 3 s at most in silence; windows share the streams they look at; only the other side of the host, never the same call nor encrypted ones; 64 at most, taking turns, with `not_looked_at`; a matched stream goes last while its other half is alive and is looked at again after a transfer; 4 equal payloads to be sent; places of capture and live listening untouched; no allocation by packet (FR-011, FR-029, R-05)
- [X] T053 [P] [US3] Configuration tests of `rtp.in_progress.*` in `internal/agent/config/config_test.go`, with the maximum of 96 and of three quarters of the places, and the keys with their `doc` tags in `internal/agent/config/{config,validate}.go` (FR-011)
- [X] T054 [US3] Implement the window and its table in `internal/agent/flow/window.go`, with the changes of the filter joined at its start and end, and the local comparison (FR-011, R-05) (depends on T052, T053, T045)
- [X] T055 [US3] Connect the window in `internal/agent/pipeline/media.go` and `internal/agent/batch/`, reload and metrics; use `in_progress` lists in `internal/correlation/fingerprint.go` without storing them, and give `limit` from `not_looked_at` (FR-010, FR-011, FR-016) (depends on T048, T054)
- [X] T056 [US3] Add the case `legs-b2bua-queue` in `testdata/golden/`, and an integration test with an agent of 006 that has no window (FR-011; SC-002) (depends on T055)
- [X] T057 [US3] Measure the agent three times after the changes of T046, T047 and T055 and compare in `bench/reports/007-agent.md`: processor, memory and network against the constitution. If a budget is missed, apply decision D22 and say so (FR-029) (depends on T055)
- [X] T058 [US3] Review by the maintainer of the case of T056 (depends on T056)
- [X] T059 [P] [US3] Write `docs/{en,es}/concepts/correlation.md` with diagrams of each method, what it needs and cannot join, and update `docs/{en,es}/operations/agent-limits.md` and `overview/agent.md` (FR-011, FR-015) (depends on T055)

**Checkpoint**: the P1 stories are complete: identifiers, media and queues.

---

## Phase 8: User Story 1 – Lists, search and settings (Priority: P1)

**Goal**: Linked calls are visible in every list, and an administrator adjusts the methods from the screen.

**Independent Test**: The mark, `group:` and a change of settings in both languages, in progress and stored.

### Tests (write first, see them fail)

- [X] T060 [P] [US1] Search tests in `internal/query/group_test.go` and `internal/storage/contracttest/fields.go`: `group:` with the identifier of any leg, with other conditions, over several days, live and stored, in both engines; a leg out of reach finds nothing; `group:none` gives AZ-1302 with its explanation (FR-019, FR-025, R-14)
- [X] T061 [P] [US1] List tests in `internal/api/calls_test.go` and `live_test.go`: `legs` and `legs_more` in rows of search and live; one read of links by page, whatever its rows; legs out of reach not counted (FR-025, FR-027)
- [X] T062 [P] [US1] Permission tests in `internal/access/permissions_test.go`: `correlation.manage` needs `calls.view`, `correlation.send` needs none and opens nothing else; the section of the definitions with each permission; tokens limited to nodes (FR-017, FR-023, FR-027)

### Implementation

- [X] T063 [US1] Resolve `group` in `internal/query/catalog.go`, `internal/search/` and both engines, and in the live index (FR-025) (depends on T017, T060)
- [X] T064 [US1] Add `legs` to the rows in `internal/api/{calls,live}.go`, and the mark in `internal/ui/{search,live,listed}.go` and their scripts, without reloading (FR-025, FR-026) (depends on T034, T037, T061)
- [X] T065 [US1] Add the permissions of `data-model.md` `Token.permissions` in `internal/access/identity.go` and the section `correlation` to `/definitions` in `internal/api/definitions.go` and the commands of 006 (FR-023, FR-027) (depends on T015, T062)
- [X] T066 [US1] Implement `GET /correlation/status` in `internal/api/correlation.go` and `openapi.json`, and `correlation` in `aztarn collector status` (FR-010, FR-014, FR-018) (depends on T018, T025, T065)
- [X] T067 [US1] Write the page of settings in `internal/ui/correlation.go`: methods with what they need, headers with the trunks they are ignored from, hosts, thresholds, values set aside; the version and conflicts of 006 (FR-014, FR-015, FR-023) (depends on T066)
- [X] T068 [US1] Browser tests in `internal/ui/e2e/correlation_test.go`: mark and search, live without reloading, a change in use for the next call, two windows that save, a header ignored by trunk; accessibility, both languages and themes; new pages in the security and access tables (FR-014, FR-023, FR-025, FR-026) (depends on T064, T067)
- [X] T069 [P] [US1] Write `docs/{en,es}/administration/correlation-settings.md`, and the parts about `group:`, the mark and the permissions in `user-guide/{search,screens}.md` and `administration/sso-and-tokens.md`, with how to make a PBX carry an identifier as the first advice (FR-014, FR-023, FR-025) (depends on T067)

---

## Phase 9: User Story 4 – Use what the platform already knows (Priority: P2)

**Goal**: Legs are linked by what an Asterisk or another platform says.

**Independent Test**: A simulated PBX and a client with known pairs; links, limits, and what happens when they stop.

### Tests (write first, see them fail)

- [X] T070 [P] [US4] Reader tests in `internal/correlation/platform/reader_test.go`, from the events recorded in R-06: `CHANNEL(pjsip,call-id)` and `SIPCALLID`; an empty Call-ID; a line of 1,024 bytes and an event of 64 KiB; hostile and cut input; `FuzzEvents` (FR-008, R-06)
- [X] T071 [P] [US4] Source tests with a simulated PBX in `internal/correlation/platform/source_test.go`: linkedid and bridge; TLS, a certificate that is not valid, a refused account; attempts from 1 s to 60 s; slow, silent and closed; 50,000 channels; it sends only the login; no secret in logs, errors or state (FR-008, FR-018)
- [X] T072 [P] [US4] Pair tests in `internal/api/pairs_test.go` and `internal/correlation/external_test.go`: accepted and refused with reasons, never whether a call exists; repeated; waiting 5 minutes; 500 by request, 10,000 waiting and 429; the token opens nothing else; `FuzzPairs` (FR-017, R-07)

### Implementation

- [X] T073 [P] [US4] Implement the reader and the source in `internal/correlation/platform/{reader,source,channels}.go` (FR-008, FR-018) (depends on T070, T071)
- [X] T074 [US4] Implement the method `platform` in `internal/correlation/platform.go` and run the sources in `internal/collector/correlate.go`, with reload, events AZ-1610 to AZ-1612, metrics and state (FR-002, FR-008, FR-010, FR-018) (depends on T014, T066, T073)
- [X] T075 [US4] Implement `POST /correlation/pairs` in `internal/api/correlation.go` and `openapi.json` and the method `external` in `internal/correlation/external.go` (FR-002, FR-017) (depends on T065, T072)
- [X] T076 [US4] Search the storage in `internal/collector/pairs.go`, without waiting, for the pairs whose calls are not in memory: by exact Call-ID, 20 per second, `correlation.pairs_max_age`, waiting while the write queue is over its threshold; those not found wait 5 minutes; tests in both engines, with a link within 1 minute (FR-017, FR-030; SC-004) (depends on T017, T075)
- [X] T077 [US4] Integration test in `internal/collector/integration_correlation_test.go`: scenarios of the story, with a source that stops while calls go on, and pairs of calls that ended 3 hours before (FR-008, FR-009, FR-017) (depends on T074, T076)
- [X] T078 [US4] Show the sources and their state in the page of settings in `internal/ui/correlation.go`, with browser tests in `internal/ui/e2e/correlation_test.go` (FR-018) (depends on T067, T074)
- [X] T079 [US4] Write `tools/asterisk-lab/main.go`, which starts versions 16 and 22 without ports to the outside, makes the call of the quickstart and removes everything it started, also when it is interrupted; run it, and also try `SIPCALLID` with `chan_sip` in version 16; correct R-06 with the results (FR-008) (depends on T074)
- [X] T080 [P] [US4] Write `docs/{en,es}/integrations/correlation-sources.md` with the read-only account and examples of pairs, and `api-guide.md` (FR-008, FR-017) (depends on T075, T079)

---

## Phase 10: User Story 5 – Review of links (Priority: P3)

**Goal**: People confirm or reject links, and the pending ones are in a list.

**Independent Test**: Confirm, reject and undo in one session, and see the result in another, in the search and in the audit.

### Tests (write first, see them fail)

- [X] T081 [P] [US5] Review tests in `internal/api/review_test.go` and `internal/storage/contracttest/links.go`: every transition of `Link.state`; both legs needed; a call in progress gives AZ-1602, not linked AZ-1601; audit first, and without it nothing changes; a rejected pair never linked again by a probable method, and further evidence of a deterministic one keeps the state; list by state, method and confidence with its pages (FR-006, FR-022, FR-027, R-16)

### Implementation

- [X] T082 [US5] Implement the review and `GET /correlation/links` in `internal/api/correlation.go`, `openapi.json` and both engines, with `data-model.md` `Link.state`, `Link.by_id`, `Link.by_name` and `Link.note`, and the rejected pairs in memory in `internal/correlation/engine.go` (FR-006, FR-022) (depends on T017, T065, T081)
- [X] T083 [US5] Write the actions in the call detail and the list of pending links in `internal/ui/{legs,correlation}.go` and the navigation, with both legs side by side (FR-006, FR-022) (depends on T035, T082)
- [X] T084 [US5] Browser tests in `internal/ui/e2e/review_test.go`: scenarios 3 and 4 of the story, undo, two sessions, both languages, accessibility; pages in the security and access tables (FR-006, FR-022) (depends on T083)

---

## Phase 11: User Story 5 – Similarity and recalibration (Priority: P3)

**Goal**: Environments without identifiers and with transcoding get probable links, off by default.

**Independent Test**: The labeled set: precision, links avoided by the margin, and the effect of a recalibration.

### Tests (write first, see them fail)

- [X] T085 [P] [US5] Labeled set in `internal/synth/legs.go` with its test: 2,000 pairs from a fixed seed, with delays, simultaneous calls to one number and lost messages (FR-003, R-19)
- [X] T086 [P] [US5] Similarity tests in `internal/correlation/similarity_test.go`: each signal at its limits; what was not observed counts for nothing; 60 % of the weight; 257 candidates give `limit`; a wait in a queue; threshold and margin; off by default; the result over the labeled set under 1 % of false links, and the share found (FR-003, FR-005; SC-003)
- [X] T087 [P] [US5] Recalibration tests in `internal/correlation/recalibrate_test.go`: 50 and 50; the division by pairs; the same result each time; nothing changes by itself; return to the initial and earlier values (FR-007, R-11)

### Implementation

- [X] T088 [US5] Implement the index by host and moment, the signals, the score and the method `similarity` in `internal/correlation/similarity.go`, and tune the weights of R-10 on the labeled set, correcting that table first if they change (FR-003, FR-005) (depends on T014, T085, T086)
- [X] T089 [US5] Implement the proposal in `internal/correlation/recalibrate.go` and `POST /correlation/recalibration` in `internal/api/correlation.go` and `openapi.json` (FR-007) (depends on T082, T087, T088)
- [X] T090 [US5] Write the page of similarity in `internal/ui/similarity.go`, with browser tests in `internal/ui/e2e/review_test.go` of scenarios 1, 2 and 5 (FR-003, FR-007) (depends on T083, T089)
- [X] T091 [US5] Add the case `legs-same-number` and the results of similarity to `legs-transcoding` in `testdata/golden/` (FR-003, FR-005) (depends on T088)
- [X] T092 [US5] Review by the maintainer of the cases of T091 (depends on T091)
- [X] T093 [P] [US5] Write `docs/{en,es}/user-guide/correlation.md`: reading the confidence, reviewing links, similarity and recalibration; the published precision says that its set is synthetic (FR-003, FR-006, FR-007) (depends on T090)

---

## Phase 12: Polish & Cross-Cutting Concerns

- [X] T094 [P] Benchmark profile `correlation` in `tools/bench/correlation.go` and `bench/profiles/correlation.yaml`, with budgets in `bench/budgets.yaml`: time to store a call with and without it, delay of a link, whole call of 4 legs and 200 messages, and similarity with every call through one host at the sustained load (FR-021; SC-004, SC-007)
- [X] T095 Add legs with identifiers and fingerprints to `internal/synth` and `bench/profiles/collector-sustain.yaml`; run it, `collector-idle`, `ui-panels`, `search` and `storage-size` against their budgets, with the memory of correlation (FR-021; SC-005) (depends on T094)
- [X] T096 Test of the whole access matrix in `internal/api/matrix_test.go` and `internal/ui/access_test.go`: every endpoint and page of 007 exists and answers as its contract says, for no identity, no permission, other nodes and another site (FR-027) (depends on T090)
- [X] T097 Test in `internal/collector/integration_correlation_test.go` that links do not change the statistics of 006 nor the stored calls, that nothing starts because of one, and that no Call-ID, number, header value or secret reaches logs or metrics (FR-009, FR-010, FR-018, FR-020) (depends on T077)
- [X] T098 [P] Update `docs/{en,es}/reference/` with `tools/docgen`, and `operations/{monitoring,capacity,upgrade,backup-and-restore,collector-limits,collector-troubleshooting}.md` and `installation/{agent,collector}-configuration.md` (FR-010, FR-021, FR-023) (depends on T090)
- [X] T099 Take the final screenshots with `tools/screenshots`; run every check, suite and fuzz target; walk through [quickstart.md](./quickstart.md) (depends on T057, T084, T095, T096, T097, T098)
- [X] T100 Review by the maintainer of the screenshots of T099 (depends on T099)
- [X] T101 Write the state of the success criteria in `specs/007-leg-correlation/tasks.md`, with what stays open: reference hardware, Safari and SC-009; update the status in `README.md` and `README.es.md` (depends on T099)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (1)** has no dependencies. **Foundational (2)** needs it and blocks every story.
- **US2 (3)** needs phase 2. **US1, whole call (4)** needs phase 2 and is of use with the links of US2. **Review (5)** needs phase 4.
- **US3, collector (6)** needs phase 2. **US3, agent (7)** needs phase 6.
- **US1, lists and settings (8)** needs phase 4.
- **US4 (9)** needs the permissions and state of phase 8.
- **US5, review (10)** needs phases 4 and 8. **US5, similarity (11)** needs phase 10.
- **Polish (12)** needs all stories. T094 can start after phase 4, and its part of similarity after phase 11.

### Within Each User Story

- Tests are written first and fail before the implementation. Those of a browser come after the page.
- Functions without storage or HTML first, then the collector, API, page and guide.
- Touched by several tasks, one after another: `internal/correlation/engine.go`, `internal/collector/correlate.go`, `integration_correlation_test.go`, `internal/api/correlation.go`, `internal/api/routes.go`, `openapi.json`, `internal/ui/{legs,correlation,routes}.go`, `app.css`, and `internal/i18n/catalog/{en,es}.yaml`.

### Parallel Opportunities

- Setup: T001, T002, T003, T004 and T006. Foundational tests T007 to T011, then T015 beside T016.
- US2 tests T020 to T023, then T024 beside T026. US3 tests T043 beside T044, and T052 beside T053.
- US4 tests T070 to T072, then T073 beside T075. US5 tests T085 to T087.
- Phase 6 does not need phase 4: they can go side by side. Benchmarks are written in parallel and run one at a time.

## Parallel Example: User Story 2

```text
Task: "Header tests in internal/correlation/header_test.go"
Task: "Constant value tests in internal/correlation/shared_test.go"
Task: "Replaces tests in internal/correlation/replaces_test.go"

Then:
Task: "Method header in internal/correlation/header.go"
Task: "Method replaces in internal/correlation/replaces.go"
```

## Implementation Strategy

### MVP First

1. Phases 1 and 2: links are stored and read as groups.
2. US2: legs with an identifier are linked without configuration.
3. US1: the whole call on one screen, and the review of the look.

### Incremental Delivery

1. US3: legs without any identifier, then those that waited in a queue, with the agent measured.
2. US1, lists and settings. The P1 scope is complete.
3. US4: what a PBX or platform knows.
4. US5: review, then similarity.
5. Polish.

## Notes

- [P] tasks touch different files and do not depend on incomplete tasks.
- Commit after each phase; the maintainer commits.
- If a task shows that the spec or a contract is wrong, the document is corrected first, then the code.
- T030, T042, T051, T058, T092 and T100 wait for a person. Work that does not depend on them goes on, except the screens after T042.
- Images and tests contain only golden or synthetic data.

### State of the success criteria (2026-12-28)

Measured on the development machine, a virtual machine of 8 cores; the profiles are in `docs/en/testing/benchmarks.md`.

| Criterion | State |
|---|---|
| SC-001 | Met in the golden cases: every leg with an identifier is linked, no false link. Reviewed by the maintainer |
| SC-002 | Met in the golden cases, those of a queue, of silence and of the same recording included. Reviewed by the maintainer |
| SC-003 | Met on the labeled set, which is synthetic: 1 false link of 8,337 (0.01 %), and 83 % of the pairs found. **Open**: real traffic, through the links that people review |
| SC-004 | Met here: 3.4 ms more for each batch at the sustained load, at most 8 ms to tell a link. Pairs of older calls within 1 minute in both engines |
| SC-005 | Met: no drops with more than 5,000 legs in progress and 50 new ones per second, 25 % of a core, 389 MiB; 23.8 MiB idle |
| SC-006 | Met: browser test on a new installation |
| SC-007 | Met here: 301 ms at p95. **Open**: the reference hardware |
| SC-008 | Met in the golden cases |
| SC-009 | **Open**: needs a person who has never used Aztarn |

FR-029: the agent used a tenth more processor, and no more memory or network that can be measured (`bench/reports/007-agent.md`). **Open**: the reference hardware, and Safari for the pages.

What the measurements and the tests found, corrected in the documents first and then in the code:

- A PBX usually adds `X-CID` only to the call that it makes, with the Call-ID of the one that it received. The value is compared with the Call-ID of the legs too (R-02).
- With 256 candidates, similarity left legs out from 22 calls per second through one host. The limit is 1,024 (R-10).
- The fingerprints of a call that is answered at once could come before their call and were dropped. They wait 2 seconds (R-05).
- The files of a batch in SQLite are written up to four at a time, so a batch takes less than before with or without links (003 research).
- What correlation keeps of closed calls has its own bound and does not count in the memory after a burst (002 SC-003).
- A link that was withdrawn did not say why. Its evidence has the reason now, on screen and in the API (FR-016).
- The mark of a blind transfer depended on which link was found first. It does not any more (FR-002).
