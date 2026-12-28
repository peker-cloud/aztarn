---

description: "Task list for quality metrics, call diagnostics and analytics (006)"
---

# Tasks: Quality Metrics, Call Diagnostics and Analytics

**Input**: Design documents from `specs/006-quality-analytics/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI and the spec's Testing Requirements make tests mandatory, and they are written before the code they verify. Go tests sit next to the code (`*_test.go`); those that need a browser carry the `e2e` or `security` tag of 012. Every test function carries `// Requirements: 006/FR-xxx`; success criteria are named in the comment text, not in that line.

**Organization**: One phase per user story, in the plan's delivery order: US1, US2 in two parts with a review of the look between them, US4, US3 with a second review, US5, US6. US4 comes before US3 because everything by trunk needs the definitions.

**Upstream dependencies**: 001 (cumulative counters, RTCP), 002 (assembly, closer, live index), 003 (day tables, migrations, backup), 004 (query language, access decision, API) and 005 (pages, live panel, media table) are in place. The agent does not change.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: User story the task belongs to (US1–US6)
- Every new source file, also JavaScript, CSS and SQL, starts with the SPDX header
- Every new user-facing string gets an English and a Spanish catalog entry
- Field constraints are cited as `data-model.md` `Entity.field`; the data model is canonical. Entities: `CallDetail`, `Flow`, `StreamSeries`, `Call` (call row), `Finding`, `RuleOutcome`, `ProvisionalFinding`, `QualityRow`, `Acknowledgement`, `Definitions`, `RuleChange`, `Trunk`, `NormalizationRule`, `Suppression`, `Token`, `Preference`
- "Review by the maintainer" is done by a person; nobody else sets `reviewed: true`

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Packages, codes, configuration, metrics.

- [X] T001 [P] Create package skeletons with SPDX headers and package docs: `internal/analysis`, `internal/analysis/emodel`, `internal/analysis/rules`, `internal/definitions`, `internal/definitions/trunk`, `internal/definitions/numbers`, `internal/quality`; test in `internal/agent/imports_test.go` that the agent reaches none of them, and in `internal/analysis/imports_test.go` that `analysis`, `definitions` and `quality` do not reach storage or `internal/ui` (FR-039, R-21)
- [X] T002 [P] Register the codes AZ-1501 to AZ-1507 and AZ-1510 to AZ-1513 of [contracts/rest-api.md](./contracts/rest-api.md#errors) in `internal/errcode/quality.go`, with en and es message keys in `internal/i18n/catalog/` (FR-027, FR-037)
- [X] T003 [P] Configuration tests in `internal/collector/config/analysis_test.go`: defaults, ranges and reload without a restart of every key of [contracts/configuration.md](./contracts/configuration.md#configuration-file); a key for a rule, threshold or trunk is refused as unknown (FR-004, FR-027)
- [X] T004 Add `analysis.*`, `limits.quality_keys` and `storage.retention.quality_minute` with `doc` tags and validation in `internal/collector/config/`; update `testdata/collector/valid.yaml` and `invalid.yaml` (FR-004, FR-019) (depends on T003)
- [X] T005 [P] Register the metrics of [contracts/configuration.md](./contracts/configuration.md#metrics) in `internal/collector/metrics/metrics.go`, and test in `internal/collector/metrics/metrics_test.go` that each label has a fixed set of values and that no trunk, number or name can be one (FR-040)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: What a stored call needs so that it can be analyzed, the columns that hold the results, and the definitions with their defaults.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for the foundation (write first, see them fail)

- [X] T006 [P] Series tests in `internal/collector/assembly/series_test.go`: steps of 5 s from cumulative snapshots; at 240 points neighbors join and the step doubles, with the sum of every column unchanged; 24 h; a counter that goes back or jumps; two SSRCs; the limit of memory refuses new series and counts them (FR-004, FR-038, R-02)
- [X] T007 [P] Coverage and drop tests in `internal/collector/assembly/coverage_test.go` and `internal/collector/nodes/drops_test.go`: pairs by `rtp` and `sip`, both directions needed, a pair does not cover another one with the same phone, 24 h, the oldest leaves at the limit and is counted; intervals of drops by node with their reason, also batches lost by a reconnection, joined and counted beyond 64 (FR-025, R-04; SC-006)
- [X] T008 [P] Block tests in `internal/calldetail/calldetail_test.go`: round trip of the new fields; a block of 005 is read with them absent; a reader of 005 ignores them (FR-004)
- [X] T009 [P] Migration and row tests in `internal/storage/contracttest/`, run by SQLite and PostgreSQL: new columns and tables in new and existing databases; a day written by 005 is read with absent values and is not rewritten; round trip of every new field and its limits; `quality_minute` and `finding_ack` days created, dropped whole and included in the state of 003, without a row deleted by retention; the writer can only insert in the new tables and the reader only read; backup and restore of every new table (FR-015, FR-036, FR-041, R-15)
- [X] T010 [P] Definitions tests in `internal/definitions/definitions_test.go`: every limit and rule of validation, with all errors and their path; a change of an old version refused; only differences stored; effective value with its origin in the fixed order; profiles of the product cannot be edited; damaged, missing and newer file; a stop between temporary file and rename; `FuzzDefinitions` (FR-009, FR-010, FR-027, FR-042, R-08)

### Implementation

- [X] T011 Add the fields `Flow.at_answer`, `Flow.series`, `CallDetail.coverage`, `CallDetail.node_drops`, `CallDetail.outcomes` and the message `StreamSeries` of `data-model.md` (`StreamSeries.start_ns`, `StreamSeries.step_ms`, `StreamSeries.packets`, `StreamSeries.bytes`, `StreamSeries.lost`, `StreamSeries.jitter_us`, `StreamSeries.gap`) in `internal/proto/call/v1/detail.proto`; generate with `tools/protogen`; read and write them in `internal/calldetail/calldetail.go` (FR-004, FR-025) (depends on T008)
- [X] T012 Keep the series and the snapshot at the answer for each flow in `internal/collector/assembly/series.go`, `call.go` and `shard.go`, with the shared limit of memory (FR-001, FR-004, R-01, R-02) (depends on T006, T011)
- [X] T013 [P] Record intervals of drops by node in `internal/collector/nodes/drops.go`, from the counts of the agent and from gaps in batches (FR-025, R-04) (depends on T007)
- [X] T014 Implement the table of coverage in `internal/collector/assembly/coverage.go`, shared by the shards, and put into the block the coverage and drops of a call when it closes (FR-025, R-04) (depends on T007, T011, T013)
- [X] T015 Write the migrations `internal/storage/postgres/migrations/0003_quality.sql` and those of the SQLite families `calls`, `aggregates`, `ops` and the new `quality`, with `data-model.md` `Call.trunk_out`, `Call.mos_estimated`, `Call.media_class`, `Call.count_node`, `Call.destination`, `Call.findings`, the tables of `QualityRow` and `Acknowledgement`, and the storage-day types `quality_minute` and `finding_ack`, with a SQLite family for the latter; day handling and retention in `internal/storage/{daytable,plan}.go` and both engines; rights of writer and reader in `internal/storage/postgres/rights.go`; the new tables in `internal/storage/backup/` and both engines (FR-015, FR-019, FR-041) (depends on T009)
- [X] T016 Carry the new columns, and `Call.trunk`, `Call.mos_x100`, `Call.finding_rules`, `Call.finding_severity` and `Call.analysis_ref` of `data-model.md`, through `internal/collector/writeq/`, `internal/storage/rows/` and both engines (FR-036) (depends on T015)
- [X] T017 Implement the document, its validation, the file with versions and the swap in memory in `internal/definitions/{document,validate,file,effective}.go`, with `data-model.md` `Definitions.format`, `Definitions.version`, `Definitions.changed_at`, `Definitions.changed_by`, `Definitions.profile`, `Definitions.profiles`, `Definitions.rules`, `Definitions.overrides`, `Definitions.metrics`, `Definitions.assistance`, `RuleChange.enabled`, `RuleChange.severity` and `RuleChange.parameters` (FR-009, FR-010, FR-012, FR-027, R-08) (depends on T010)
- [X] T018 Write the defaults of the three profiles and of the metrics of [contracts/rules.md](./contracts/rules.md) in `internal/definitions/defaults.go`, and a test that compares them with the tables of that contract (FR-010, FR-042, R-14) (depends on T017)
- [X] T019 Load the definitions at the start of the collector and in standalone mode in `internal/collector/run.go`, with event AZ-1510 and the state in `aztarn collector status` when they cannot be read; add `definitions.json` and `suppressions.json` to `internal/storage/backup/` with their restore (FR-027, FR-041) (depends on T017)

**Checkpoint**: calls are stored with series, coverage and empty new columns; all existing suites pass; memory of `collector-sustain` stays in its budget.

---

## Phase 3: User Story 1 – Media path analysis (Priority: P1) 🎯

**Goal**: The call detail shows what each point measured, what the endpoints reported, where degradation is first observed, and when.

**Independent Test**: Golden captures with loss at known segments; measurements by point and first segment equal the expected ones.

### Tests (write first)

- [X] T020 [P] [US1] E-model tests in `internal/analysis/emodel/emodel_test.go`: R 93.2 by default, table B.1 of G.107 within 0.1, each codec of table I.4 of G.113 with loss from 0 to 20 % and delay from 0 to 400 ms, burst ratio 1, a codec without reference gives no value and its reason (FR-003, R-05; SC-002)
- [X] T021 [P] [US1] Metric tests in `internal/analysis/metrics_test.go`: values by stream, early and after the answer, mean and maximum of jitter; RTCP with LSR and DLSR, RTCP-XR, reports without a known SSRC and out of range; session metrics of FR-005; absent never 0; T.38 and video outside MOS (FR-001, FR-002, FR-003, FR-005)
- [X] T022 [P] [US1] Segment tests in `internal/analysis/segment_test.go`: order by addresses and by fingerprint, no order gives its reason, loss that grows at one point, loss only in the report of the endpoint, an earlier loss that does not grow (FR-007, R-06)
- [X] T023 [P] [US1] Reference test in `internal/analysis/reference_test.go`: loss and jitter computed from the packets of every golden case with an independent implementation, within 0.1 points and 1 ms (FR-001; SC-002)

### Implementation

- [X] T024 [P] [US1] Implement the E-model and its codec table in `internal/analysis/emodel/emodel.go` (FR-003) (depends on T020)
- [X] T025 [US1] Implement the input over `CallDetail` and summary, and the metrics, in `internal/analysis/{input,metrics,rtcp}.go`, with hold, codecs and addresses over time from the SDP of the messages (FR-001, FR-002, FR-005, R-03) (depends on T011, T021, T024)
- [X] T026 [US1] Implement the first segment in `internal/analysis/segment.go` (FR-007) (depends on T022, T025)
- [X] T027 [US1] Change `Analyzer` in `internal/collector/closer/closer.go` so that it runs before the detail is encoded and fills `Call.mos_x100` and `Call.mos_estimated`; a panic is caught and counted, and the call is stored (FR-003, FR-018, FR-036) (depends on T016, T025)
- [X] T028 [US1] Add the golden stage `measurements` in `internal/analysis/goldenstage/` and connect it in `internal/golden`; write `expected/measurements.yaml` for the present cases, one per case because measurements do not depend on the profile ([012](../012-quality-docs-testing/contracts/golden-case.md)) with `tools/goldenadd` (SC-002) (depends on T025)
- [X] T029 [US1] Add the golden cases `two-points-loss-between`, `loss-after-last-point`, `g729-loss`, `fax-t38` and `loss-in-one-minute` in `tools/goldencases/` and `testdata/golden/`, and prepare what the maintainer needs to review them (SC-002) (depends on T028)
- [ ] T030 [US1] Review by the maintainer of the cases of T029 in `testdata/golden/*/case.yaml` and of the measurements of T028 (depends on T028, T029)
- [X] T031 [US1] Serve `GET /calls/{uuid}/analysis` without `profile`, with streams, segments and series, in `internal/api/analysis.go`, routes and OpenAPI, for stored calls and calls in progress (FR-037) (depends on T026, T027)
- [X] T032 [P] [US1] Add `Preference.assistance` of `data-model.md` in `internal/session/preferences.go` and `internal/ui/preferences.go`, limited by the maximum of the definitions, with tests (FR-012) (depends on T017)
- [X] T033 [US1] Extend the media table of 005 in `internal/ui/call.go` with both sources side by side, "not reported", thresholds by assistance level, MOS "estimated" with its delay or "not estimated" with its reason, and the first segment (FR-007, FR-012, FR-024) (depends on T031, T032)
- [X] T034 [US1] Draw packets per second, loss and jitter aligned with the messages in `internal/ui/assets/js/series.js` and `internal/ui/callseries.go`; selecting a moment selects its messages; also as a table (FR-024) (depends on T033)
- [X] T035 [US1] Browser tests in `internal/ui/e2e/mediapath_test.go`: the six scenarios of the story in both languages and themes, accessibility, and without script the table (FR-007, FR-012, FR-024) (depends on T034)
- [X] T036 [P] [US1] Write `docs/{en,es}/concepts/quality.md` (metrics with their standard, precision, MOS and its limits) and the media path part of `docs/{en,es}/user-guide/call-detail.md` (FR-001, FR-003) (depends on T033)

**Checkpoint**: an engineer sees where and when the loss was, with values that equal the packets.

---

## Phase 4: User Story 2 – Configurable call diagnostics, at close (Priority: P1)

**Goal**: Each call says which documented conditions it met, which not, and which could not be evaluated, with defaults that work and can be changed.

**Independent Test**: For each rule, golden captures that trigger it and that do not under each profile; overrides by scope; the screen by assistance level.

### Tests (write first)

- [X] T037 [P] [US2] Interval tests in `internal/analysis/interval_test.go`: hold and inactive, re-INVITE to another address, coverage by pair, drops, silence suppression, early end, call partial or over its limits; each gives the right reason of the fixed list (FR-025, R-04; SC-006)
- [X] T038 [P] [US2] A test for each rule with positive, negative and not evaluated cases under the three profiles in `internal/analysis/rules/*_test.go`, and catalog tests in `internal/analysis/rules/catalog_test.go`: IDs and parameters equal [contracts/rules.md](./contracts/rules.md), texts in both languages, a rule that fails does not stop the others (FR-008, FR-010, FR-018)
- [X] T039 [P] [US2] Finding tests in `internal/analysis/finding_test.go`: evidence that exists, 8 KiB with shortened evidence, origin of the threshold, order of overrides by node and by either trunk, suppressed findings apart from the severity of the row (FR-009, FR-011, FR-015)
- [X] T040 [P] [US2] Token tests in `internal/access/permissions_test.go` and `internal/collector/admin/admin_test.go`: the new list replaces the old one, sessions stay, streams and deep searches without permission end within 5 s, what 004 FR-035 asks is still needed, revoked is refused, without audit nothing changes, an upgrade gives nothing (FR-043, R-19)
- [X] T041 [P] [US2] Definitions tests over the API in `internal/api/definitions_test.go`: permission by section, `If-Match`, 412 with what changed, `dry_run`, `effective`, confirm of one and of all, return to default, tokens limited to nodes refused, audit before the change, in use within 5 s (FR-016, FR-027, FR-034, FR-037; SC-005)

### Implementation

- [X] T042 [US2] Implement the intervals that can be evaluated in `internal/analysis/interval.go` (FR-025) (depends on T025, T037)
- [X] T043 [US2] Implement the catalog, `Finding` and `RuleOutcome` of `data-model.md` (`Finding.evidence_cut`, `Finding.rule`, `Finding.version`, `Finding.severity`, `Finding.measured`, `Finding.threshold`, `Finding.parameters`, `Finding.direction`, `Finding.node`, `Finding.from`, `Finding.to`, `Finding.evidence`, `Finding.confidence`, `Finding.suppressed_by`, `RuleOutcome.rule`, `RuleOutcome.version`, `RuleOutcome.result`, `RuleOutcome.reason`) in `internal/analysis/{catalog,finding}.go` (FR-008, FR-011, FR-018) (depends on T017, T039)
- [X] T044 [P] [US2] Implement `media.one-way`, `media.none` and `media.early-missing` in `internal/analysis/rules/{oneway,none,early}.go` (FR-008, FR-025) (depends on T038, T042, T043)
- [X] T045 [P] [US2] Implement `media.loss`, `media.jitter` and `media.mos` in `internal/analysis/rules/{loss,jitter,mos}.go` (FR-008) (depends on T038, T043)
- [X] T046 [P] [US2] Implement `sdp.address-mismatch` and `sdp.negotiation-failure` in `internal/analysis/rules/{address,negotiation}.go` (FR-008) (depends on T038, T043)
- [X] T047 [P] [US2] Implement `sip.ack-timeout`, `sip.retransmissions`, `sip.auth-loop`, `session.srd` and `clock.offset-applied` in `internal/analysis/rules/{ack,retransmissions,auth,srd,clock}.go` (FR-008) (depends on T038, T043)
- [X] T048 [US2] Evaluate at close in `internal/collector/closer/closer.go` with the definitions in memory, skip rules (never metrics, `Call.media_class` included) with the reason `pressure`, fill `Call.findings`, `Call.finding_rules`, `Call.finding_severity`, `Call.media_class` and `Call.analysis_ref`, and `Call.count_node`, with the metrics of FR-040 and the events AZ-1512 and AZ-1513 (FR-014, FR-028, FR-038, FR-040) (depends on T027, T044, T045, T046, T047)
- [X] T049 [US2] Add the golden stage `findings` with `outcomes` for the three profiles in `internal/analysis/goldenstage/`, and expected files for all present cases (SC-001, SC-006) (depends on T048)
- [X] T050 [US2] Add the golden cases `no-media` (with an earlier call between the same addresses), `direct-media`, `direct-media-known-phone`, `one-direction-observed`, `signaling-only`, `node-drops-data`, `silence-suppression`, `ack-timeout`, `negotiation-failure`, `auth-loop`, `short-call`, `high-jitter`, `slow-setup` and `transcoding` in `tools/goldencases/` and `testdata/golden/` (SC-001, SC-006) (depends on T049)
- [X] T051 [US2] Review by the maintainer of the cases of T050 in `testdata/golden/*/case.yaml` and of the findings of T049 (SC-001) (depends on T049, T050)
- [X] T052 [US2] Change the permissions of a token in `internal/access/tokens.go`, `internal/collector/admin/api_token.go` and `internal/cli/collector_api_token.go`, with `data-model.md` `Token.permissions` and `Token.rights_generation`, the new permissions in `internal/access/identity.go`, and the end of what a removed one allowed (FR-037, FR-043) (depends on T040)
- [X] T053 [US2] Serve `/definitions`, `/definitions/confirm` and `/rules` in `internal/api/definitions.go`, routes and OpenAPI, with audit before the change in `internal/collector/admin/audit.go` (FR-009, FR-016, FR-027, FR-034, FR-037) (depends on T041, T052)
- [X] T054 [US2] Add `aztarn collector definitions show|check|apply|reset` in `internal/cli/collector_definitions.go` and `internal/collector/admin/definitions.go`, with tests of every exit code (FR-027) (depends on T053)
- [X] T055 [US2] Re-evaluate with a profile in `internal/api/analysis.go`, two at a time and within the limits of searches, storing nothing; without detail, AZ-1505 (FR-014) (depends on T031, T048)
- [X] T056 [P] [US2] Measure `finding` and `severity` for stored calls, and `mos`, `media` and `node.first`, in `internal/query/catalog.go`, `eval.go` and `sqlgen/`, with the fields of calls in `internal/api/calls.go`; a call that was not analyzed is not "without findings" (FR-036, R-15) (depends on T016, T048)
- [X] T057 [US2] Write the suggestions by rule and version in `internal/i18n/catalog/{en,es}.yaml` and `internal/analysis/rules/suggestions.go`, with a test that each has both languages and names no cause as certain (FR-013) (depends on T043)
- [X] T058 [US2] Build the diagnostics panel in `internal/ui/diagnostics.go`, `internal/ui/assets/js/diagnostics.js` and `app.css`: findings by severity, condition not met, not evaluated with its reason, evidence that selects its message, stream or time, re-evaluation beside what is stored, suggestions apart, what each assistance level shows, a notice when messages arrived after the analysis, and evidence and re-evaluation that say when the detail has expired; neutral until a threshold was set or confirmed (FR-011, FR-012, FR-013, FR-025, FR-034) (depends on T055, T057)
- [X] T059 [US2] Build the pages of rules, one rule, profiles and assistance limits of [contracts/pages.md](./contracts/pages.md) in `internal/ui/rules.go`: origin of each value, overrides, confirm, return to default, clone, and what somebody else changed beside what was typed (FR-009, FR-010, FR-012, FR-027, FR-033, FR-034) (depends on T053)
- [X] T060 [US2] Browser and access tests in `internal/ui/e2e/diagnostics_test.go`, `internal/ui/e2e/rules_test.go` and `internal/ui/security/`: scenarios 1 to 8 and 10 of the story, levels, colors before and after confirming, late messages, a call whose detail expired, script corpus in names and notes (FR-012, FR-027, FR-034; SC-014) (depends on T058, T059)
- [X] T061 [P] [US2] Write `docs/{en,es}/concepts/analysis.md` and the new `docs/{en,es}/administration/analysis-rules.md` (rules, needs, defaults with their source, order of overrides, profiles, assistance, suggestions), and what to do after the upgrade in `administration/sso-and-tokens.md` and `operations/upgrade.md` (FR-008, FR-010, FR-043) (depends on T059)

**Checkpoint**: a new installation gives a finding for a call with one-way media, and an administrator can change every rule.

---

## Phase 5: Review of the look (diagnostics)

- [X] T062 Extend `tools/screenshots` with the media path, series, diagnostics panel by level, and rules, in both themes, from golden data (FR-033) (depends on T035, T060)
- [ ] T063 Review by the maintainer of those screenshots; corrections go to `docs/design/ui-reference.md` first and then to `internal/ui/` (FR-034) (depends on T062)

---

## Phase 6: User Story 2 – Findings while the call is in progress (Priority: P1)

**Goal**: One-way media and no media are seen while they happen.

**Independent Test**: A replayed call that loses one direction shows its provisional finding within 5 s after the minimum duration, and its times when the media returns.

- [X] T064 [P] [US2] Tests in `internal/collector/assembly/provisional_test.go`: found after the minimum duration, ended by the return of media and by hold, equal to the evaluation at close on every golden case, first to stop under pressure, no state left after the close (FR-026, FR-038, R-07)
- [X] T065 [US2] Implement the look at calls in progress in `internal/collector/assembly/provisional.go` and `timers.go`, sharing `internal/analysis/interval.go`, with `data-model.md` `ProvisionalFinding.rule`, `ProvisionalFinding.severity`, `ProvisionalFinding.direction`, `ProvisionalFinding.since`, `ProvisionalFinding.until` and `ProvisionalFinding.threshold` (FR-026) (depends on T042, T064)
- [X] T066 [US2] Put `provisional` in the live row, events and live API in `internal/collector/live/` and `internal/api/live.go`, and evaluate `finding:` and `severity:` over it in `internal/query/eval.go` (FR-026, FR-036) (depends on T056, T065)
- [X] T067 [US2] Show them "so far" in the live panel (`internal/ui/panel/`, `internal/ui/live.go`, `internal/ui/assets/js/live.js`) and in an open call, replaced by the stored ones at the end; each live row shows its highest severity by name (005 FR-010) (FR-026, FR-034) (depends on T058, T066)
- [X] T068 [US2] Browser test of scenario 9 in `internal/ui/e2e/provisional_test.go`, with the time from the answer to the screen (FR-026) (depends on T067)
- [X] T069 [P] [US2] Add findings so far to `docs/{en,es}/user-guide/screens.md` and `concepts/analysis.md` (FR-026) (depends on T067)

**Checkpoint**: US2 is complete.

---

## Phase 7: User Story 4 – Consistent numbers and trunks (Priority: P1)

**Goal**: Calls know the trunks they came and went through, and equivalent numbers are the same number.

**Independent Test**: Rule sets over raw numbers equal the expected forms; searches find them; a call through two trunks is found by both.

### Tests (write first)

- [X] T070 [P] [US4] Trunk tests in `internal/definitions/trunk/trunk_test.go`: networks, ports, nodes, headers, priority, longest prefix, then name; incoming from the first hop, outgoing by the branch that answered or was tried last; own servers in between; 500 trunks in under 20 µs per call (FR-022, R-09)
- [X] T071 [P] [US4] Number tests in `internal/definitions/numbers/numbers_test.go`: rules of a trunk before the general ones, first match, both sides, limits of length, no match keeps the form of 003, destination groups with the longest prefix (FR-023, FR-030, R-10)
- [X] T072 [P] [US4] Preview tests in `internal/api/preview_test.go`: calls by trunk, overlaps, numbers before and after, headers read from at most 200 details, nothing written (FR-031, FR-032)

### Implementation

- [X] T073 [P] [US4] Implement the matching in `internal/definitions/trunk/trunk.go`, and its section with `data-model.md` `Definitions.trunks`, `Trunk.name`, `Trunk.label`, `Trunk.priority`, `Trunk.enabled`, `Trunk.matches`, `Trunk.numbers` and `Trunk.early_media_expected` in `internal/definitions/validate.go` (FR-022) (depends on T070)
- [X] T074 [P] [US4] Implement the numbers in `internal/definitions/numbers/numbers.go` with `data-model.md` `NormalizationRule.side`, `NormalizationRule.prefix`, `NormalizationRule.min_length`, `NormalizationRule.max_length`, `NormalizationRule.remove`, `NormalizationRule.add`, `Definitions.numbers` and `Definitions.destinations` (FR-023, FR-030) (depends on T071)
- [X] T075 [US4] Give a call its trunks while it lives in `internal/collector/assembly/trunk.go`, and to the row at close with the destination group and the normalized numbers in `internal/collector/closer/summary.go`; raw numbers stay (FR-022, FR-023) (depends on T073, T074)
- [X] T076 [US4] Put `trunk` and `trunk_out` in the live row, events and API in `internal/collector/live/` and `internal/api/`, and apply overrides by trunk in `internal/analysis/` and `assembly/provisional.go` (FR-009, FR-022, FR-036) (depends on T065, T075)
- [X] T077 [US4] Measure `trunk`, `trunk.in`, `trunk.out` and `destination` in `internal/query/`, compared exactly with their indexes, and look for an exact number also as the general rules write it (FR-022, FR-036, R-10, R-15) (depends on T075)
- [X] T078 [US4] Serve `/definitions/preview`, `/trunks` and `/trunks/candidates` in `internal/api/trunks.go`, routes and OpenAPI (FR-031, FR-032, FR-037) (depends on T053, T072, T075)
- [X] T079 [US4] Add the golden cases `two-trunks-one-call-id`, `retry-second-carrier` and `early-media-missing` (a trunk that expects it) in `tools/goldencases/` and `testdata/golden/`, with definitions in the case and the expected trunks and findings; extend `specs/012-quality-docs-testing/contracts/golden-case.md` first (FR-022) (depends on T076)
- [X] T080 [US4] Review by the maintainer of the cases of T079 in `testdata/golden/*/case.yaml` (depends on T079)
- [X] T081 [US4] Build the pages of trunks, one trunk with preview, numbers and destination groups in `internal/ui/trunks.go`, the trunk in the search, call and live panel, and the trunks with their calls in progress (FR-022, FR-031, FR-032, FR-033) (depends on T077, T078)
- [X] T082 [US4] Browser and access tests in `internal/ui/e2e/trunks_test.go` and `internal/ui/security/`: the scenarios of the story except the quality view, two editors, a rule disabled for a trunk (scenario 3 of US2) (FR-009, FR-022, FR-031) (depends on T081)
- [X] T083 [P] [US4] Write `docs/{en,es}/administration/trunks.md`, and trunks and numbers in `user-guide/search.md` (FR-022, FR-023) (depends on T081)

**Checkpoint**: a call through two carriers is found by either one.

---

## Phase 8: User Story 3 – Quality over time by trunk (Priority: P1)

**Goal**: One view shows which trunk and which half hour is different, and leads to its calls.

**Independent Test**: Synthetic traffic with a known window of loss; every value equals a direct sum of the calls.

### Tests (write first)

- [X] T084 [P] [US3] Distribution tests in `internal/quality/distribution_test.go`: random sets against exact percentiles, at most 10 % away and 0.05 for MOS; adding in any order gives the same; corrections; encoding with its version and `FuzzDistribution` (FR-029, R-12; SC-003)
- [X] T085 [P] [US3] Metric tests in `internal/quality/metrics_test.go`: one table of final states for ASR, NER, SER, SEER, ineffective, ACD and SRD, equal to the table of R-13; challenges and several nodes count once; shares over what could be observed, equal with the rule disabled, suppressed or skipped under pressure (FR-006, FR-028)
- [X] T086 [P] [US3] Statistics tests in `internal/quality/collect_test.go`: every scope of R-11, both trunks once each and once in the total, the same trunk on both sides, `none`, `other` over the limit, codes and findings by rule, late calls as differences, the row of the total with 0, quarters completed after `kill -9` (FR-019, FR-020, FR-022, R-11)
- [X] T087 [P] [US3] Concurrency tests in `internal/quality/concurrency_test.go`: exact maximum, mean by time, seconds observed, restart, calls with findings so far (FR-019, FR-020, R-16)
- [X] T088 [P] [US3] Week tests in `internal/quality/weeks_test.go`: same local time across both changes of the clock in two zones, an hour that does not exist or happens twice, weeks without data (FR-021, R-17)
- [X] T089 [US3] Verification test in `internal/storage/contracttest/quality.go` for both engines: a week of random calls with restarts and corrections, all metrics and scopes equal to a direct sum; recomputing twice writes nothing; expired days are named (FR-019, FR-020; SC-003) (depends on T015)

### Implementation

- [X] T090 [P] [US3] Implement distributions in `internal/quality/distribution.go` and definitions of metrics in `internal/quality/metrics.go` (FR-006, FR-028, FR-029) (depends on T084, T085)
- [X] T091 [US3] Implement collecting, both resolutions, concurrency and completion at start in `internal/quality/{collect,concurrency}.go`, connected to the closer and assembly, with `data-model.md` `QualityRow.day`, `QualityRow.row_id`, `QualityRow.at`, `QualityRow.scope`, `QualityRow.node_id`, `QualityRow.trunk`, `QualityRow.destination`, `QualityRow.values`, `QualityRow.correction` (FR-019, FR-020) (depends on T076, T086, T087, T090)
- [X] T092 [US3] Write and read the rows in `internal/storage/{postgres,sqlite}/quality.go` through `internal/collector/writeq/`, with the interface in `internal/storage/storage.go` (FR-019, FR-020) (depends on T089, T091)
- [X] T093 [US3] Implement views and comparison with weeks in `internal/quality/{view,weeks}.go`: step, few calls, observed in full, in part or not, threshold with its origin (FR-021, FR-028, FR-029, FR-034) (depends on T088, T092)
- [X] T094 [US3] Serve `GET /quality` and `GET /quality/breakdown` in `internal/api/quality.go`, routes and OpenAPI, with the scopes by node for a limited token and the steps of the contract (FR-006, FR-019, FR-037) (depends on T093)
- [X] T095 [US3] Add `aztarn collector statistics recompute` in `internal/cli/collector_statistics.go` and `internal/collector/admin/statistics.go`, in portions that wait for the write queue, with audit (FR-020) (depends on T092)
- [X] T096 [US3] Build the map, and the trend with failures by code, findings by rule and distribution of the setup time, in `internal/ui/quality.go`, `internal/ui/assets/js/quality.js` and `app.css`, as a table that works without script; each value leads to an editable search; expired calls, no data, few calls and "counts in both trunks" are said (FR-006, FR-019, FR-021, FR-033, FR-034, FR-035) (depends on T094)
- [X] T097 [US3] Add calls in progress, ASR, NER, share of one-way media and the strip of 12 hours by trunk to the live panel in `internal/ui/panel/`, read once per minute for all panels, by node without trunks (FR-033) (depends on T081, T093)
- [X] T098 [US3] Browser tests in `internal/ui/e2e/quality_test.go`: the five scenarios, scenario 4 of US4, one action to the calls (by trunk, destination, node and `none`, with the same number of calls as the cell) and two more to the evidence, limited tokens, both themes and accessibility (FR-033, FR-034, FR-035; SC-010) (depends on T096, T097)
- [X] T099 [P] [US3] Write the new `docs/{en,es}/user-guide/quality.md`, `concepts/aggregates.md` and the table of definitions in `concepts/quality.md` and `glossary/index.md` (FR-006, FR-028, FR-029) (depends on T096)

**Checkpoint**: the P1 scope is complete.

---

## Phase 9: Review of the look (quality)

- [X] T100 Add the map, the trend, the trunks and the live panel by trunk to `tools/screenshots`, in both themes, from synthetic data (FR-033) (depends on T098)
- [ ] T101 Review by the maintainer of those screenshots; corrections go to `docs/design/ui-reference.md` first and then to `internal/ui/` (FR-034) (depends on T100)

---

## Phase 10: User Story 5 – Work through the findings (Priority: P2)

**Goal**: A team reviews findings together, and known ones do not disturb.

**Independent Test**: Calls with known findings; list, acknowledgement, suppression, expiry and records through UI and API.

- [X] T102 [P] [US5] Tests in `internal/storage/contracttest/findings.go` and `internal/api/findings_test.go`: the list equals the search, pages, pending by default, undo, two people at the same time, a note at its limit, dropped with the day of its calls, acknowledged on a frozen day, access record, limited tokens, the finding and the counts unchanged (FR-015, FR-037)
- [X] T103 [P] [US5] Suppression tests in `internal/definitions/suppression_test.go`: scopes, planned, active, ended and expired, at most one year and 500, audit first, stored and marked, in use within 5 s (FR-015, FR-016)
- [X] T104 [US5] Implement acknowledgements in `internal/storage/{postgres,sqlite}/findings.go` with `data-model.md` `Acknowledgement.id`, `Acknowledgement.call_uuid`, `Acknowledgement.rule`, `Acknowledgement.state`, `Acknowledgement.call_day`, `Acknowledgement.by_id`, `Acknowledgement.by_name`, `Acknowledgement.at` and `Acknowledgement.note`, in the partition of the day of the call (FR-015, FR-041) (depends on T015, T102)
- [X] T105 [US5] Implement suppressions in `internal/definitions/suppression.go` with `data-model.md` `Suppression.id`, `Suppression.rule`, `Suppression.scope`, `Suppression.from`, `Suppression.until`, `Suppression.reason`, `Suppression.by_id`, `Suppression.by_name`, `Suppression.created_at` and `Suppression.ended_at`, applied in `internal/analysis/finding.go` and to provisional ones (FR-015, FR-016) (depends on T103)
- [X] T106 [US5] Serve `/findings`, the acknowledgement and `/suppressions` in `internal/api/{findings,suppressions}.go`, routes and OpenAPI (FR-037) (depends on T104, T105)
- [X] T107 [US5] Build the list in `internal/ui/findings.go`, acknowledging and suppressing from the diagnostics panel, and suppressions in the pages of rules (FR-015, FR-033) (depends on T106)
- [X] T108 [US5] Browser and access tests of the three scenarios in `internal/ui/e2e/findings_test.go` and `internal/ui/security/` (FR-015) (depends on T107)
- [X] T109 [P] [US5] Write the new `docs/{en,es}/user-guide/findings.md`, and the new records in `security/audit-log.md` (FR-015, FR-016) (depends on T107)

---

## Phase 11: User Story 6 – Concurrency history (Priority: P2)

**Goal**: How many calls were in progress at each moment, by trunk and node, beside the week before.

**Independent Test**: Traffic with a known profile; maximum and mean equal the expected ones at every resolution.

- [X] T110 [P] [US6] Tests in `internal/api/concurrency_test.go`: the peak and its time at every step, a restart without data, the week before, one and several nodes ("at most") (FR-019, FR-021, FR-037)
- [X] T111 [US6] Serve `GET /concurrency` in `internal/api/concurrency.go` and `internal/quality/view.go`, routes and OpenAPI (FR-037) (depends on T093, T110)
- [X] T112 [US6] Build the chart in `internal/ui/concurrency.go` and `internal/ui/assets/js/concurrency.js`, with its table and the line of calls with findings so far (FR-033, FR-034) (depends on T111)
- [X] T113 [US6] Browser tests of both scenarios in `internal/ui/e2e/concurrency_test.go` (FR-033) (depends on T112)
- [X] T114 [P] [US6] Add concurrency to `docs/{en,es}/user-guide/quality.md` and how to size with it to `operations/capacity.md` (FR-033) (depends on T112)

---

## Phase 12: Polish & Cross-Cutting Concerns

- [X] T115 [P] Benchmark profile `analysis` in `tools/bench/analysis.go` and `bench/profiles/analysis.yaml`, with budgets in `bench/budgets.yaml`: time per call at close over the golden mix and over calls with 1,000 messages (SC-004)
- [X] T116 [P] Benchmark profile `quality` in `tools/bench/quality.go` and `bench/profiles/quality.yaml`: 30 days with 50 trunks, 10 nodes and 20 groups; p95 of both views in both engines; size against the calls of the day (SC-007, SC-009)
- [X] T117 Add trunks, rules and media in one direction to `internal/synth` and `bench/profiles/collector-sustain.yaml`, with the processor used by calls in progress and the memory of series; run it, `collector-idle`, `ui-panels` and `storage-size` against their budgets (FR-038; SC-008, SC-013) (depends on T115, T116)
- [X] T118 Compare the agent before and after with the profile `reference` in `bench/reports/`, three runs each (FR-039; SC-011)
- [X] T119 Test of the whole access matrix in `internal/api/matrix_test.go` and `internal/ui/access_test.go`: every endpoint and page of 006 exists and answers as its contract says, for no identity, no permission, other nodes and another site (FR-037)
- [X] T120 Test in `internal/analysis/passive_test.go` and `internal/collector/integration_quality_test.go` that a finding starts nothing, that no number or name reaches logs or metrics, and that server and standalone give the same results (FR-017, FR-040, FR-041)
- [X] T121 [P] Update `docs/{en,es}/reference/` with `tools/docgen`, and `operations/{monitoring,capacity,backup-and-restore,collector-troubleshooting}.md`, `installation/collector-configuration.md` and `integrations/api-guide.md` (FR-040, FR-041)
- [X] T122 Take the final screenshots with `tools/screenshots`; run every check, suite and fuzz target; walk through [quickstart.md](./quickstart.md) (depends on T117, T118, T119, T120, T121)
- [X] T123 Write the state of the success criteria in `specs/006-quality-analytics/tasks.md`, with what stays open: reference hardware, Safari and SC-012 (depends on T122)

### State of the success criteria (2026-12-27)

Measured on the development machine, a virtual machine of 8 cores; the profiles are in `docs/en/testing/benchmarks.md`.

| Criterion | State |
|---|---|
| SC-001 | Met by the tests over the corpus: no difference with the expected files. The maintainer reviewed 49 of the 50 cases. **Open**: `forked-invite` (T030) |
| SC-002 | Met: loss, jitter and MOS against the packets and the tables of G.107 |
| SC-003 | Met in both engines: the views equal a direct sum of the calls |
| SC-004 | Met here: 0.04 ms per call on average; 2.3 ms with 1,000 messages. **Open**: the reference hardware |
| SC-005 | Met: a change applies to the next call |
| SC-006 | Met |
| SC-007 | Met here: at most 305 ms with PostgreSQL and 407 ms with SQLite at p95, compared with four weeks. **Open**: the reference hardware. Every trunk at once over 30 days of concurrent calls is outside the criterion: 2 s |
| SC-008 | Met: no drops with 50 trunks and 2 % of the calls with media in one direction; 23 % of a core, 311 MiB, live p99 1.0 s; 22.9 MiB idle |
| SC-009 | Met: 4.3 % with PostgreSQL, 3.0 % with SQLite |
| SC-010 | Met: browser test |
| SC-011 | Processor met. Memory is 0.6 MiB (2 %) above the variation between runs, because the agent is the same program as the collector and its file grew: `bench/reports/006-agent.md`. **Open**: whether the agent becomes a program of its own, to be decided before 011 |
| SC-012 | **Open**: needs a person who has never used Aztarn |
| SC-013 | Met: 0.1 to 0.4 % of a core |
| SC-014 | Met: a new installation reports one-way media without configuration |

The review found that an answered call kept the 487 of another branch of its fork as its final status. The 2xx stays now, and the Reason header is that of the BYE ([002 R-08](../002-collector-ingest/research.md)).

Also open: Safari, and the review of the screenshots (T063, T101).

What the benchmarks changed: in SQLite the statistics are kept in the order in which the views read them, and the identifier of a row begins with its time ([data-model.md](./data-model.md)). Before that, 30 days of concurrent calls of 50 trunks did not end within the time limit. A long range is now read in parts of a week, each with its own `storage.read_timeout`.

What the last run of the suites changed: a minute or a quarter was missing from the views between the moment in which it was handed over to be written and that in which the storage had it, which is short, but lasts as long as the storage is not available. It is read from memory now until it is stored (R-11, `TestReading`).

[quickstart.md](./quickstart.md) was walked through by the suites: section 2 to 5 by those of the browser, the commands by those of the CLI and of the storage. Not by hand.

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (1)** has no dependencies. **Foundational (2)** needs it and blocks every story.
- **US1 (3)** needs phase 2. **US2 at close (4)** needs the metrics of US1 (T025, T027, T031).
- **Review (5)** needs US1 and US2 at close. **US2 during the call (6)** needs phase 4.
- **US4 (7)** needs the definitions over the API (T053) and, for overrides during a call, T065.
- **US3 (8)** needs US4. **Review (9)** needs US3.
- **US5 (10)** needs phase 4, and US4 for scopes by trunk. **US6 (11)** needs the rows of US3. They do not depend on each other.
- **Polish (12)** needs all stories. T115 can start after phase 4, and T118 at any time.

### Within Each User Story

- Tests are written first and fail before the implementation. Those of a browser come after the page.
- Functions without storage or HTML first, then the collector, API, page and guide.
- Touched by several tasks, one after another: `closer.go`, `internal/definitions/validate.go`, `internal/api/routes.go`, `openapi.json`, `internal/ui/routes.go`, `app.css`, `internal/query/catalog.go`, `internal/i18n/catalog/{en,es}.yaml`, and `concepts/quality.md`.

### Parallel Opportunities

- Setup: T001, T002, T003 and T005. Foundational tests T006 to T010, then T013 beside T011, T015 and T017.
- US1 tests T020 to T023. US2 tests T037 to T041, then rules T044 to T047, and T052 beside them.
- US4 tests T070 to T072, then T073 beside T074. US3 tests T084 to T088.
- US5 beside US6. Benchmarks are written in parallel and run one at a time.

## Parallel Example: User Story 2

```text
Task: "Interval tests in internal/analysis/interval_test.go"
Task: "Rule tests in internal/analysis/rules/*_test.go"
Task: "Token tests in internal/access/permissions_test.go"

Then:
Task: "media.one-way, media.none, media.early-missing"
Task: "media.loss, media.jitter, media.mos"
Task: "sdp.address-mismatch, sdp.negotiation-failure"
Task: "sip.*, session.srd, clock.offset-applied"
```

## Implementation Strategy

### MVP First

1. Phases 1 and 2: calls keep what an analysis needs.
2. US1: where and when the loss was. It is of use alone.
3. US2 at close, and the review of the look.

### Incremental Delivery

1. US1 and US2: one call is explained, also while it lasts.
2. US4 and US3: trunks over time. The P1 scope is complete.
3. US5 and US6: work of the team and capacity.
4. Polish.

## Notes

- [P] tasks touch different files and do not depend on incomplete tasks.
- Commit after each phase; the maintainer commits.
- If a task shows that the spec or a contract is wrong, the document is corrected first, then the code.
- T030, T051, T063, T080 and T101 wait for a person. Work that does not depend on them goes on.
- Images and tests contain only golden or synthetic data.
