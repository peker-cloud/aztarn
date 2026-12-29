---

description: "Task list for alerts and integrations (009)"
---

# Tasks: Alerts and Integrations

**Input**: Design documents from `specs/009-alerts-integrations/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI and the spec's Testing Requirements make tests mandatory, and they are written before the code they verify. Go tests sit next to the code (`*_test.go`); those that need a browser carry the `e2e` or `security` tag of 012. Every test function carries `// Requirements: 009/FR-xxx`; success criteria are named in the comment text, not in that line.

**Organization**: One phase per user story: US1 with a review of the look, US3, US2 in two parts (metrics, then Alertmanager and Zabbix), US4, US5. The three P1 stories come before the P2 ones.

**Upstream dependencies**: 002 (metrics, events, admin socket), 003 (state directory, backup, storage state), 004 (search language, API), 005 (frame, streams), 006 (definitions, statistics, live findings), 007 (platforms) and 008 (permissions, limits, tenants, audit) are in place.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: User story the task belongs to (US1–US5)
- Every new source file, also JavaScript, CSS and YAML, starts with the SPDX header; a generated JSON file has none, because the format has no comments
- Every new user-facing string gets an English and a Spanish catalog entry
- Field constraints are cited as `data-model.md` `Entity.field`; the data model is canonical. Entities, by its headings: `Rule`, `Alert`, `Silence`, `HistoryLine`, `Destination`
- When a task changes what another specification says ([plan.md](./plan.md#changes-to-other-specifications)), that document is changed first, in the same task
- "Review by the maintainer" is done by a person

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Packages, codes, configuration, metrics, permissions.

- [X] T001 [P] Create package skeletons with SPDX headers and package docs: `internal/alerts`, `internal/alerts/notify`, `internal/alerts/notify/{webhook,alertmanager,zabbix}`, `internal/integrations`, `internal/testkit/receivers`; test in `internal/alerts/imports_test.go` that `alerts` reaches no network, storage or HTML, and that it does not import `notify`
- [X] T002 [P] Register the codes AZ-1801 to AZ-1810 and AZ-1820 to AZ-1826 of [contracts/rest-api.md](./contracts/rest-api.md#errors) in `internal/errcode/alerts.go` and the events in `internal/collector/observe/events.go`, with en and es messages in `internal/i18n/catalog/{en,es}.yaml` (FR-028)
- [X] T003 [P] Configuration tests in `internal/collector/config/alerts_test.go`: defaults, ranges and reload class of every key of [contracts/configuration.md](./contracts/configuration.md#keys-of-the-collector); each kind of destination valid and with each refusal: a secret in the file, one of under 32 characters, a repeated name, a user in the URL, `http` without `allow_unencrypted`, 17 destinations, 9 addresses; nothing is required (FR-005 to FR-007, FR-017, FR-029)
- [X] T004 Add `alerts.*`, `storage.retention.alerts` and `observe.{names,token_env,token_file,max_series}` in `internal/collector/config/{alerts,config,storage}.go` with `doc` tags, validation and secrets from the environment or a file, with `data-model.md` `Destination.name`, `Destination.kind`, `Destination.tenants` and the other keys of the contract; absent from the diagnostic bundle; update `testdata/collector/{valid,invalid}.yaml` (FR-009, FR-017, FR-025, FR-029) (depends on T003)
- [X] T005 [P] Register the metrics of [contracts/metrics.md](./contracts/metrics.md#alerts) about alerts and series in `internal/collector/metrics/metrics.go`, with descriptions in en and es; test in `metrics_test.go` that each label has a fixed set of values or is a name of the configuration (FR-010)
- [X] T006 [P] Add `alerts.manage` (of the installation, needs `calls.view`) and `alerts.silence` (works with limits) to `internal/access/identity.go` and to the built-in roles in `internal/accounts/role.go`: `silence` for operator, listener and admin; test in `internal/accounts/rules_test.go` that roles made by somebody do not change; first change `specs/008-users-access-audit/contracts/permissions.md` (FR-023)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Rules are definitions, alerts have a state on disk, and the engine gets calls.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for the foundation (write first, see them fail)

- [X] T007 [P] Keep a state directory written by the version of 008 (accounts, tenants, definitions, tokens, records) in `testdata/collector/state-008/`, made by `tools/goldencases` with fictitious data; test in `internal/collector/upgrade_test.go` that it opens unchanged, with no rule and no alert (FR-001a, FR-028)
- [X] T008 [P] Rule tests in `internal/definitions/alerts_test.go`: every field and limit of `Rule`; every type of [contracts/rules.md](./contracts/rules.md) with a valid and an invalid document; order of the two thresholds by direction; 500 long rules reach the limit of the section and a trunk can still be saved; names that do not exist; two changes from one version; what the difference between two documents says for the audit; `FuzzAlertRules` (FR-002, FR-003, FR-016)
- [X] T009 [P] State file tests in `internal/alerts/store_test.go`: written before anything is sent, whole or not at all; a damaged file is kept aside, starts empty and gives AZ-1825; 2,000 alerts; one write at most for each evaluation (FR-015, FR-027)
- [X] T010 [P] Ring tests in `internal/alerts/ring_test.go`: slots for windows from 1 minute to 1 hour; the running sum equals adding the slots again after a million random steps; percentiles equal those of 006 for the same calls; release of objects without calls; the limit of memory and of 1,000 objects with `other` (FR-001, FR-027)

### Implementation

- [X] T011 Implement the section `alerts` in `internal/definitions/{alerts,document,validate,diff}.go` with `data-model.md` `Rule.id`, `Rule.name`, `Rule.template`, `Rule.enabled`, `Rule.type`, `Rule.parameters`, `Rule.limits`, `Rule.by`, `Rule.window`, `Rule.for`, `Rule.recover_after`, `Rule.warning`, `Rule.critical`, `Rule.minimum_calls`, `Rule.destinations`, `Rule.schedule`, `Rule.reminder` and `Rule.note`, and the limits of the section and of the document (1.5 MiB) of the data model; the section needs `alerts.manage` in `internal/api/definitions.go`; first change `specs/006-quality-analytics/data-model.md` (FR-003, FR-016) (depends on T006, T008)
- [X] T012 Implement the state file in `internal/alerts/{alert,store}.go` with `data-model.md` `Alert.id`, `Alert.rule`, `Alert.object`, `Alert.state`, `Alert.severity`, `Alert.started_at`, `Alert.condition_since`, `Alert.first`, `Alert.highest`, `Alert.last`, `Alert.calls_from`, `Alert.change`, `Alert.sent` and `Alert.silence` (FR-012, FR-015) (depends on T009)
- [X] T013 Implement the rings and shared series in `internal/alerts/{ring,series}.go`: slots, running sums, percentiles with the scales of `internal/quality`, memory accounted by `alerts.max_bytes` (FR-001, FR-027, R-02) (depends on T010)
- [X] T014 Give notice of calls that end, start and move from `internal/quality/{collect,concurrency}.go` and `internal/collector/quality.go` to a subscriber that can be absent, with the destination group at the start; with more than one subscriber (engine, metrics); test in `internal/quality/collect_test.go` that without a subscriber nothing is allocated (FR-001; SC-010, R-01) (depends on T013)

**Checkpoint**: a rule can be saved, its rings fill with real calls, and every existing suite passes.

---

## Phase 3: User Story 1 – Know about one-way media on a trunk (Priority: P1) 🎯 MVP

**Goal**: A rule from a template, its alert on screen and at a webhook, a link to its calls, and its end.

**Independent Test**: Inject a degradation on one of four trunks; verify the time, the content, that there is one alert, and its end.

### Tests (write first, see them fail)

- [X] T015 [P] [US1] Evaluation tests with a simulated clock in `internal/alerts/evaluate_test.go`, a table with every type about calls: start after `for`, end after `recover_after`, a value equal to the threshold, two severities, few calls, one whole window first, no data, objects removed, a revoked node, a rule changed in what is measured and in its name only, a jump of the wall clock; and in `schedule_test.go` the schedule: past midnight, both changes of clock, several parts, end of an alert, minutes from before do not count, when it starts again (FR-002, FR-012, FR-015, FR-030)
- [X] T016 [P] [US1] Test in `internal/alerts/restart_test.go`: an alert goes on after a restart without a second start, does not end before values, and the change that was on disk without a result is sent with the same identifier (FR-015; SC-004)
- [X] T017 [P] [US1] Previous weeks tests in `internal/alerts/weeks_test.go`: same weekday and time with a change of clock, 1 to 4 weeks, too few weeks, storage that does not answer, values of the next two quarters, no query during an evaluation (FR-001, FR-002)
- [X] T018 [P] [US1] Field `ended` in `internal/query/parse_test.go`, `eval_test.go` and `internal/query/querytest`: operators, range, times with an offset, wrong values, and the same calls with PostgreSQL, SQLite and in memory (FR-013)
- [X] T019 [P] [US1] Queue tests in `internal/alerts/notify/queue_test.go`: a newer change replaces the waiting one, growing intervals, three failures and the present state afterwards, a slow destination does not delay another, 1,000 changes, order of start and end (FR-008; SC-005)
- [X] T020 [P] [US1] Webhook tests in `internal/alerts/notify/webhook/webhook_test.go` with a receiver in `internal/testkit/receivers/webhook.go`: the document of [contracts/notifications.md](./contracts/notifications.md#webhook) compared field by field, signature with one and two secrets, the same identifier in each attempt, redirections, 4xx, 408, 429, 5xx, an answer without end, no numbers or Call-IDs (FR-007, FR-020)

### Implementation

- [X] T021 [US1] Implement values and evaluation for the types about calls in `internal/alerts/{engine,evaluate,types}.go`, as in [contracts/rules.md](./contracts/rules.md#evaluation), with the limit of active alerts of a rule and in all, each with its summary alert; and `Rule.schedule` of `data-model.md` in `internal/alerts/schedule.go` (FR-001, FR-002, FR-012, FR-021, FR-030) (depends on T012, T013, T014, T015)
- [X] T022 [US1] Implement previous weeks in `internal/alerts/weeks.go` and their reader in `internal/quality/weeks.go`, each quarter of an hour, one query at a time (FR-002, R-04) (depends on T017, T021)
- [X] T023 [US1] Implement limits by a search in `internal/alerts/query.go`: the evaluator of `internal/query` on the call that closed, 50 rules, fields that only stored calls have refused in `internal/definitions/alerts.go`; test in `internal/alerts/query_test.go` (FR-003, R-02) (depends on T021)
- [X] T024 [P] [US1] Add the type `time` and the field `ended` in `internal/query/{catalog,parse,eval}.go`, `internal/query/sqlgen` and `internal/api/openapi.go`; first change `specs/004-search-api/contracts/query-language.md` (FR-013, R-15) (depends on T018)
- [X] T025 [US1] Implement queues and the state of a destination in `internal/alerts/notify/{queue,destination}.go`, with `data-model.md` `Destination.state`, `Destination.since` and the bounds of the data model; each kind is an implementation of one interface, so a later one, such as email, changes no rule, alert or history (FR-008, FR-018) (depends on T019)
- [X] T026 [US1] Implement the webhook in `internal/alerts/notify/webhook/webhook.go` and the texts in `internal/alerts/notify/text.go`, in the language of the configuration, with the public address or without a link (FR-007, FR-020) (depends on T020, T025)
- [X] T027 [P] [US1] Implement the calls behind an alert in `internal/alerts/link.go`: the search of each type of [contracts/rules.md](./contracts/rules.md#calls-behind-an-alert), `matching` counted with it at the close of a call, `ended` and the earliest start, or the live panel; test in `link_test.go` for every row of that table (FR-013) (depends on T021, T024)
- [X] T028 [US1] Join engine, state, queues and reload in `internal/collector/{alerts,run,reload}.go`: destinations and interval change without a restart; nothing is subscribed without rules (FR-016, FR-017, FR-027) (depends on T021, T025, T026)
- [X] T029 [US1] Integration test in `internal/collector/alerts_test.go` with synthetic calls on four trunks: one alert on one trunk, on time (SC-001); `matching` of the alert and the calls behind its link are the same for each row of the table (SC-007); calls in progress with one-way media; the end (FR-002, FR-013) (depends on T022, T027, T028)
- [X] T030 [US1] Write the templates about calls in `internal/definitions/alerttemplates.go` with the values of [contracts/rules.md](./contracts/rules.md#templates), and names and explanations in both catalogs (FR-001a) (depends on T011)
- [X] T031 [US1] Implement the preview in `internal/alerts/preview.go` over the views of `internal/quality/view.go`: quarters, or minutes up to 24 hours, 30 days, one at a time for each person, schedule applied, AZ-1808; test in `preview_test.go` (FR-014, R-16) (depends on T021)
- [X] T032 [US1] API of active alerts, one alert, rules, templates, preview and destinations with their test in `internal/api/{alerts,routes}.go`, as in [contracts/rest-api.md](./contracts/rest-api.md), refused to somebody with a limit until T083; rules can be read with `calls.view`; tests in `internal/api/alerts_test.go`; regenerate `openapi.json`; first change `specs/004-search-api/contracts/rest-api.md` (FR-016, FR-019, FR-023, FR-028) (depends on T028, T030, T031)
- [X] T033 [P] [US1] Commands `aztarn collector alerts list` and `alerts test` in `internal/cli/collector_alerts.go` and `internal/collector/admin/alerts.go`; rules, alerts and destinations in `internal/collector/statusview/statusview.go`; test in `internal/cli/collector_alerts_test.go` (FR-019, FR-026) (depends on T028)
- [X] T034 [US1] Page of active alerts and of one alert in `internal/ui/alerts.go`, `internal/ui/html/` and `internal/ui/assets/js/alerts.js`: values beside the threshold, basis, number of calls, changes by the stream, number in the navigation, empty list with what is not evaluated; first change `specs/005-web-ui/contracts/pages.md` (FR-012, FR-013, FR-026) (depends on T032)
- [X] T035 [US1] Pages of rules, their form and preview in `internal/ui/alertrules.go`: switch, present value, state with its reason, fields by type, schedule, two people editing, read only without `alerts.manage`, what an alert that fires will do when the rule changes; the form works without scripts (FR-003, FR-014, FR-016, FR-023, FR-026, FR-030) (depends on T032)
- [X] T036 [US1] Page of destinations in `internal/ui/alertdestinations.go`: state, last error, test with its result, rules that use each, missing ones, unencrypted ones; how to add one when there is none (FR-008, FR-017, FR-019) (depends on T032)
- [X] T037 [US1] Before a trunk, node, tenant or destination group is deleted, say which rules use it in `internal/ui/{trunks,tenants,nodes}.go` and `internal/api/{definitions,nodes}.go`; test in `internal/ui/alerts_test.go` (FR-013, FR-016) (depends on T035)
- [X] T038 [US1] Browser tests in `internal/ui/e2e/alerts_test.go`: from a template to an alert and its test (SC-006), keyboard, without scripts, axe, both themes and languages, 360 pixels; colors only of severities (FR-026) (depends on T034, T035, T036)
- [X] T039 [P] [US1] Write `docs/{en,es}/administration/alerts.md` (types with an example each, basis, thresholds, durations, schedules, preview) and the webhook in `docs/{en,es}/integrations/alerting.md`, with a verification of the signature in two languages and an example of forwarding to a chat (FR-002, FR-007) (depends on T026, T035)
- [X] T040 [US1] Prepare screenshots of the alert pages in both themes with `tools/screenshots/main.go`, for the **review by the maintainer** of the look (FR-026) (depends on T038)

**Checkpoint**: quickstart sections 2 (first part) and 3 pass. **Stop: the maintainer reviews the look.**

---

## Phase 4: User Story 3 – Aztarn reports its own blind spots (Priority: P1)

**Goal**: Conditions of the collector as rules, enabled together.

**Independent Test**: Cause each condition; verify its alert and its end.

### Tests (write first, see them fail)

- [X] T041 [P] [US3] Condition tests in `internal/alerts/conditions_test.go`: every row of [contracts/rules.md](./contracts/rules.md#state-of-aztarn), its end, not applicable, the wait for nodes after a start, revoked nodes, conditions without a state that expire (FR-002, FR-015)
- [X] T042 [P] [US3] Group action tests in `internal/api/alertsetup_test.go`: all or none, one version, one record that names each rule, templates about calls refused, repeated action, dismissed offer (FR-032)

### Implementation

- [X] T043 [US3] Implement the conditions in `internal/alerts/conditions.go` with a source interface, filled in `internal/collector/alerts.go` from nodes that are not revoked, queues, storage, maintenance, archive, certificate, platforms, providers, destinations and records (FR-002, R-05) (depends on T041)
- [X] T044 [US3] Templates of the state of Aztarn in `internal/definitions/alerttemplates.go` and both catalogs, and the group action with `alerts.setup_dismissed` in `internal/api/alerts.go` (FR-001a, FR-032) (depends on T042, T043)
- [X] T045 [US3] Page `/alerts/setup` and its offer on `/alerts` in `internal/ui/alertsetup.go` (FR-032) (depends on T044)
- [X] T046 [P] [US3] Implement the periodic signal in `internal/alerts/notify/running.go`, each minute by destination, off by default; test in `running_test.go` (FR-022)
- [X] T047 [US3] Integration test in `internal/collector/integration_alert_state_test.go`: silent node, paused storage, database stopped, failed archive; alert and end delivered without the database; no silent node after a restart (FR-001, FR-002, FR-015, FR-027) (depends on T043, T046)
- [X] T048 [US3] Browser test in `internal/ui/e2e/alertsetup_test.go`: leave out one, choose a destination, the others are active, under 1 minute (FR-032; SC-011) (depends on T045)
- [X] T049 [P] [US3] Document conditions, group action, and how another tool notices that Aztarn is stopped in `docs/{en,es}/administration/alerts.md` and `docs/{en,es}/operations/monitoring.md` (FR-022) (depends on T045, T046)

**Checkpoint**: quickstart sections 2 and 5 pass.

---

## Phase 5: User Story 2, part 1 – Metrics and dashboards (Priority: P1)

**Goal**: Calls by trunk, node and tenant for Prometheus, and dashboards that lead back.

**Independent Test**: Collect under a known load; verify names, labels, series and values; run every query.

### Tests (write first, see them fail)

- [X] T050 [P] [US2] Series tests in `internal/collector/metrics/calls_test.go`: every family of [contracts/metrics.md](./contracts/metrics.md#calls); counts equal the quality view for the same calls; 200 trunks and 50 nodes under the limit and under 1 second; the limit with `other` and AZ-1826; escaped names (FR-009, FR-010, FR-025; SC-003)
- [X] T051 [P] [US2] Access tests in `internal/collector/observe/names_test.go`: `local`, `token`, `off`; loopback with each header of a proxy; other hosts with a right, wrong and missing token; the answer without names equals that of today; `/metrics` of the API always asks for the token (FR-009; SC-009)
- [X] T052 [P] [US2] Tests of the generated files in `internal/integrations/integrations_test.go`: each query names metrics and labels that exist, each link has trunk and times, nothing asks for a plugin (FR-011)

### Implementation

- [X] T053 [US2] Implement the call families with their limit in `internal/collector/metrics/calls.go`, fed by the notice of T014 (FR-009, FR-010, FR-025) (depends on T050)
- [X] T054 [P] [US2] Expose the last values of each agent in `internal/collector/metrics/agents.go`; first change `specs/001-capture-agent/contracts/metrics.md` and `specs/002-collector-ingest/contracts/metrics.md` (FR-010)
- [X] T055 [US2] Implement who sees names, the token and the notices in `internal/collector/observe/http.go`, and `/metrics` on the listener of the API in `internal/api/server.go` (FR-009, R-13) (depends on T051, T053)
- [X] T056 [US2] Write the four dashboards as data in `internal/integrations/grafana.go`, generated by `tools/docgen/main.go` into `internal/integrations/files/`, with the check of drift in `tools/check` (FR-011, R-14) (depends on T052, T053)
- [X] T057 [US2] Download of the files with the public address: `GET /integration-files/{name}` in `internal/api/alerts.go`, page of destinations in `internal/ui/alertdestinations.go`, and `aztarn collector integration-file` in `internal/cli/collector_alerts.go` (FR-011) (depends on T056)
- [X] T058 [P] [US2] Write `docs/{en,es}/integrations/prometheus-grafana.md` and `docs/{en,es}/operations/{dashboards,monitoring}.md`: collection, protection with the case of a proxy on the same server, number of series, import, times in which the counts differ from the quality view (FR-009, FR-011, FR-025) (depends on T055, T056)

**Checkpoint**: quickstart section 8 passes.

---

## Phase 6: User Story 2, part 2 – Alertmanager and Zabbix (Priority: P1)

**Goal**: Alerts arrive as those of any other host.

**Independent Test**: Deliver starts, changes and ends to the receivers of test, and then to real ones.

### Tests (write first, see them fail)

- [X] T059 [P] [US2] Alertmanager tests in `internal/alerts/notify/alertmanager/alertmanager_test.go` with `internal/testkit/receivers/alertmanager.go`: labels that do not change, refresh, `endsAt`, end repeated for 5 minutes, change of severity, every address with its own state, one by one after a 400, authentication, own authority (FR-005; SC-004)
- [X] T060 [P] [US2] Zabbix tests in `internal/alerts/notify/zabbix/zabbix_test.go` with `internal/testkit/receivers/zabbix.go`: header and lengths, packets of 250 values, names with quotes, values refused after a discovery, TLS with certificates, an answer that is cut or too long; `FuzzAnswer` (FR-006)

### Implementation

- [X] T061 [US2] Implement Alertmanager in `internal/alerts/notify/alertmanager/alertmanager.go` (FR-005, R-10) (depends on T059)
- [X] T062 [US2] Implement the protocol, discovery and periodic values in `internal/alerts/notify/zabbix/{protocol,zabbix}.go` (FR-006, R-11) (depends on T060)
- [X] T063 [US2] Write the template as data in `internal/integrations/zabbix.go`, generated as those of T056; test in `integrations_test.go` that its keys are those that are sent (FR-006) (depends on T056, T062)
- [X] T064 [US2] Join both kinds in `internal/collector/alerts.go`, with their test from the screen, the API and the command (FR-005, FR-006, FR-019) (depends on T061, T062)
- [X] T065 [US2] Outage test in `internal/collector/integration_delivery_test.go`: an hour of a silent destination with a simulated clock, restarts and lost answers in between; the others have no delay, the reception does not change, no change arrives twice as two (FR-008; SC-004, SC-005) (depends on T064)
- [X] T066 [US2] Write `tools/alerts-lab` (real Alertmanager, Zabbix 6.0 and 8.0, Prometheus, Grafana, one at a time, images by digest, its containers removed at the end) and run it; what the documentation did not confirm (R-11) goes to [research.md](./research.md) (FR-005, FR-006, FR-011) (depends on T057, T063, T064)
- [X] T067 [P] [US2] Complete `docs/{en,es}/integrations/alerting.md`: Alertmanager with a route of example, Zabbix step by step with its template, certificates, and reading by HTTP (FR-005, FR-006) (depends on T066)

**Checkpoint**: quickstart sections 4 and 9 pass. The P1 scope is complete.

---

## Phase 7: User Story 4 – Silences and history (Priority: P2)

**Goal**: Planned work without notifications, and what happened last week.

**Independent Test**: Silence a trunk during a degradation, let the silence end, read the history.

### Tests (write first, see them fail)

- [X] T068 [P] [US4] Silence tests in `internal/alerts/silence_test.go`: every field of `Silence`; match by each part and all together; planned, ended by somebody, ended by time; start under a silence, silence over an alert that was sent, end under it; restart; what the queue, Alertmanager (refresh) and Zabbix (severities) do in each case (FR-004, FR-015, FR-023)
- [X] T069 [P] [US4] Reminder tests in `internal/alerts/notify/reminder_test.go`: interval, end, restart, only to webhooks and never silenced (FR-031)
- [X] T070 [P] [US4] History tests in `internal/alerts/history_test.go`: every field of `HistoryLine`; range, filters and pages; a cut line; deletion by age and size with AZ-1824; `FuzzHistory` (FR-004, FR-027)

### Implementation

- [X] T071 [US4] Implement silences in `internal/alerts/silence.go` with `data-model.md` `Silence.id`, `Silence.rules`, `Silence.trunks`, `Silence.nodes`, `Silence.tenants`, `Silence.everything`, `Silence.minimum_severity`, `Silence.starts_at`, `Silence.ends_at`, `Silence.reason`, `Silence.created_by`, `Silence.ended_by` and `Silence.ended_at`, and their effect on delivery in `internal/alerts/notify/queue.go`, `alertmanager/alertmanager.go` and `zabbix/zabbix.go` (FR-004, FR-005, FR-006, R-08) (depends on T068)
- [X] T072 [US4] Implement `Rule.reminder` of `data-model.md` in `internal/alerts/notify/{reminder,queue}.go` (FR-031) (depends on T069, T071)
- [X] T073 [US4] Implement the history in `internal/alerts/history.go` with `data-model.md` `HistoryLine.ended_at`, `HistoryLine.end_reason`, `HistoryLine.silences` and `HistoryLine.deliveries`, and its retention (FR-004) (depends on T070)
- [X] T074 [US4] API of silences and history in `internal/api/alerts.go`, with the actions of [its contract](./contracts/rest-api.md#records) in `internal/collector/admin/audit.go` and `alert.view` in `internal/accesslog/accesslog.go`; tests in `internal/api/alerts_test.go` (FR-004, FR-023, FR-028) (depends on T071, T073)
- [X] T075 [US4] Pages of silences and history, "Silence…" on an alert, deliveries of an alert, and the reminder in the form of a rule, in `internal/ui/{alertsilences,alerthistory,alertrules}.go` (FR-004, FR-026, FR-031) (depends on T072, T074)
- [X] T076 [US4] Backup and restore in `internal/storage/backup/{backup,restore}.go`: rules, silences, alerts and history; the secrets of destinations in the warning; alerts end as `restored` and nothing is sent; tests in their `_test.go` (FR-028, FR-029) (depends on T073)
- [X] T077 [US4] Browser test in `internal/ui/e2e/alertsilences_test.go`: an operator silences for two hours with a reason, ends it, and reads the history (FR-004, FR-023) (depends on T075)
- [X] T078 [P] [US4] Document silences, reminders, history and restore in `docs/{en,es}/administration/alerts.md` and `docs/{en,es}/operations/backup-and-restore.md` (FR-004, FR-031) (depends on T075, T076)

**Checkpoint**: quickstart section 6 passes.

---

## Phase 8: User Story 5 – Alerts that keep customers apart (Priority: P2)

**Goal**: Limited people and reserved destinations get only what is theirs.

**Independent Test**: Alerts on two tenants and on a call between both; every screen, the API and each destination.

### Tests (write first, see them fail)

- [X] T079 [P] [US5] Visibility tests in `internal/alerts/visible_test.go`: limits by tenant, trunk, node and mixed; alerts on everything, a destination group and the state of Aztarn; numbers and highest severity without a trace of others; silences that name objects of others (FR-023, FR-024)
- [X] T080 [P] [US5] Reservation tests in `internal/definitions/alertreserve_test.go`: each division and limit against a reserved destination, a rule limited by a search, a change of tenants (AZ-1810), a change of the configuration later (FR-024)
- [X] T081 [P] [US5] Extend the isolation suite in `internal/securitytest/isolation_test.go` and the matrices in `internal/api/matrix_test.go` and `internal/ui/access_test.go` with every new path, stream, destination and `/metrics`, and with hostile names of rules and trunks (FR-009, FR-023, FR-024; SC-009)

### Implementation

- [X] T082 [US5] Implement what somebody sees in `internal/alerts/visible.go`, and the check of reserved destinations in `internal/definitions/alerts.go` and again before each delivery in `internal/alerts/notify/destination.go` (FR-023, FR-024, R-17) (depends on T079, T080)
- [X] T083 [US5] Open the API and pages of alerts, silences and history to somebody with a limit in `internal/api/{alerts,routes}.go` and `internal/ui/{table,alerts,alertsilences,alerthistory}.go`; the form of a rule says who reads its name and note (FR-023) (depends on T074, T075, T081, T082)
- [X] T084 [US5] Send to a reserved Zabbix only the trunks and nodes of its tenants in `internal/alerts/notify/zabbix/zabbix.go`, with its test (FR-006, FR-024) (depends on T082)
- [X] T085 [P] [US5] Document reserved destinations and what a limited person sees in `docs/{en,es}/administration/{alerts,tenants}.md`, and the new outgoing connections in `docs/{en,es}/security/{threat-model,firewall,hardening}.md` (FR-023, FR-024) (depends on T083)

**Checkpoint**: quickstart section 7 passes.

---

## Phase 9: Polish & Cross-Cutting Concerns

- [X] T086 [P] Seven simulated days in `internal/alerts/week_test.go`, on the engine with real statistics: every template with its values on normal traffic fires nothing, and each injected condition fires its template (SC-008) (FR-001a, FR-002)
- [X] T087 Benchmark profile `alerts` in `tools/bench/alerts.go`: 100 rules over 200 trunks at the sustained load, evaluation under 50 ms and under 2 % of a core, memory, no drops; the metrics of 200 trunks and 50 nodes without rules under 16 MiB and 0.5 % of a core; and the engine without rules at zero; limits in `tools/bench/budgets.go` and results in `docs/{en,es}/testing/benchmarks.md` (FR-027; SC-002, SC-010)
- [X] T088 [P] Test in `internal/collector/integration_alertquiet_test.go` that an installation without rules or destinations opens no connection and that the engine subscribes nothing (FR-001a; SC-010)
- [X] T089 [P] Capacity and limits in `docs/{en,es}/operations/{capacity,collector-limits}.md`, and upgrade notes in `docs/{en,es}/operations/upgrade.md` (FR-027)
- [X] T090 Final screenshots with `tools/screenshots/main.go` in `docs/{en,es}/images/`, and the **review by the maintainer** (FR-026) (depends on T083)
- [X] T091 Update the state in `README.md` and `README.es.md`, and regenerate the references with `go run ./tools/docgen` (FR-011)
- [X] T092 Run [quickstart.md](./quickstart.md) from start to end, every check and suite, and the fuzz targets of T008, T060 and T070 for the configured time; write the state of the success criteria at the end of this file (FR-027) (depends on T086 to T091)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (1)** and **Foundational (2)** block everything.
- **US1 (3)** needs 2. It is the MVP.
- **US3 (4)** needs the engine, queues and pages of US1.
- **US2 part 1 (5)** needs T014, and T036 for the download. It can go beside US3.
- **US2 part 2 (6)** needs the queues of US1, and T056 for the template.
- **US4 (7)** needs US1.
- **US5 (8)** needs US4, and phase 6 for T084.
- **Polish (9)** needs all stories. T088 can start after phase 3.

### Within Each User Story

- Tests are written first and fail before the implementation. Those of a browser come after the page.
- Functions without network or HTML first, then the collector, API, page and guide.
- Touched by several tasks, one after another: `internal/definitions/{alerts,alerttemplates}.go`, `internal/alerts/notify/{queue,destination}.go`, `internal/collector/alerts.go`, `internal/api/{alerts,routes}.go`, `openapi.json`, `internal/ui/{table,alerts,alertrules,alertdestinations}.go`, `app.css`, `internal/i18n/catalog/{en,es}.yaml`, and `docs/{en,es}/administration/alerts.md`.

### Parallel Opportunities

- Setup: T001, T002, T003, T005 and T006. Foundational tests T007 to T010.
- US1 tests T015 to T020, then T024 beside T021 and T025; T033 beside T034; T039 beside T038.
- US3 tests T041 and T042, then T046 beside T043. US2 tests T050 to T052 and T059 with T060, then T061 beside T062.
- US4 tests T068 to T070, then T073 beside T071. US5 tests T079 to T081.
- Benchmarks and the real tools run one at a time.

## Parallel Example: User Story 1

```text
Task: "Evaluation tests in internal/alerts/evaluate_test.go"
Task: "Field ended in internal/query"
Task: "Queue tests in internal/alerts/notify/queue_test.go"
Task: "Webhook tests in internal/alerts/notify/webhook/webhook_test.go"

Then:
Task: "Evaluation in internal/alerts/{engine,evaluate,types}.go"
Task: "Field ended in internal/query"
Task: "Queues in internal/alerts/notify/{queue,destination}.go"
```

## Implementation Strategy

### MVP First

1. Phases 1 and 2: rules, state and rings.
2. US1: an alert on screen and at a webhook, and the review of the look.

### Incremental Delivery

1. US3: the blind spots, with one button.
2. US2: metrics and dashboards, then Alertmanager and Zabbix. The P1 scope is complete.
3. US4: silences and history.
4. US5: several customers.
5. Polish.

## Notes

- [P] tasks touch different files and do not depend on incomplete tasks.
- Commit after each phase; the maintainer commits.
- If a task shows that the spec or a contract is wrong, the document is corrected first, then the code.
- T040 and T090 wait for a person. No golden case needs a review. T066 needs Docker and downloads public images.
- Images and tests contain only fictitious data.

## State of the Success Criteria

Measured on the development machine, a virtual machine of 8 cores; the profile is in `docs/en/testing/benchmarks.md`.

| Criterion | State |
|---|---|
| SC-001 | Met in the browser test and with the receivers of the tests: the alert is on the page and at the webhook within its duration, one evaluation and 5 seconds |
| SC-002 | Met: 100 rules over 200 trunks take 14 ms (p50) and 19 ms (p95), add 0.15 % of a core and 23 MiB, and nothing is dropped at more than 5,000 calls in progress and 50 new ones per second. **Open**: the reference hardware |
| SC-003 | Met: 200 trunks in both directions, 50 nodes and 20 tenants are about 20,800 series, under the limit of 25,000, and are written in under 1 second |
| SC-004 | Met with the receivers of the tests, also with a cluster of Alertmanager, a restart and a lost answer: a change that is sent again has the same identifier |
| SC-005 | Met: a destination that does not answer delays neither the others nor the reception |
| SC-006 | Met in the browser test, from the template to the test of the destination. **Open**: the time of an administrator who has never used it |
| SC-007 | Met: the search that a notification opens has as many calls as the first number of the alert |
| SC-008 | Met: no template fires in seven simulated days of normal traffic, and each one fires with its condition |
| SC-009 | Met: the security suite finds no data of another tenant in alerts, history, notifications and metrics |
| SC-010 | Met: without rules nothing is connected and no use can be measured; the metrics of calls take 0.06 % of a core and 0.2 MiB |
| SC-011 | Met in the browser test: one page and one button |

Alertmanager, Zabbix 6.0 and 8.0, Prometheus and Grafana were checked with the real programs by `tools/alerts-lab`: every query of the four dashboards has data or a reason not to, and the link of a point opens the search of its trunk. **Open**: Safari for the pages, and Zabbix with certificates of a real server.

What the tests and the measurements found, corrected in the documents first where they said something else, and then in the code:

- When the collector stopped, the record of the last live streams could be lost, because the access record closed before they had ended. The API waits for its last answer now.
- An evaluation spent most of its time sorting names; it keeps their order now.
- The panels by result had random colors. Only the codes of errors are red now, as in the pages.
- The preview of a rule was offered without saying that it counts calls by their start.
- The page of the system spoke of tenants also where there are none.
- The list of alerts arrived as markup that a script read. It arrives as data now, and the script makes only the elements that it knows (005 FR-004).
- Accounts reached a package of the agent through the metrics.
