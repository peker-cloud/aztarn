---

description: "Task list for the web UI (005)"
---

# Tasks: Web UI

**Input**: Design documents from `specs/005-web-ui/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI and the spec's Testing Requirements make tests mandatory, and they are written before the code they verify. Go tests sit next to the code (`*_test.go`); those that need a browser carry the `e2e` or `security` tag of 012. Every test function carries `// Requirements: 005/FR-xxx`; success criteria are named in the comment text, not in that line.

**Organization**: One phase per user story, in the plan's delivery order: US1, US2, US3, a stop to review the look, US4, US5, US6, US7, US8, US9.

**Not here**: FR-013 (quality screens) and FR-015 (alerts) are delivered by 006 and 009; the spec lists them under Delivery Passes.

**Upstream dependencies**: 002 (live hub, admin socket, events), 003 (counts, backup) and 004 (query language, search, access decision, tokens, access record, API server) are in place. `internal/testkit/browser` has only a launcher.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: User story the task belongs to (US1–US9)
- Every new source file, also JavaScript, CSS and SVG, starts with the SPDX header
- Every new user-facing string gets an English and a Spanish catalog entry
- Field constraints are cited as `data-model.md` `Entity.field`; the data model is canonical

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Packages, codes, configuration, metrics and the browser harness.

- [X] T001 [P] Create package skeletons with SPDX headers and package docs: `internal/ui`, `internal/ui/html`, `internal/ui/format`, `internal/ui/panel`, `internal/ui/assets`, `internal/session`, `internal/calldiff`
- [X] T002 [P] Register the codes AZ-1400 to AZ-1405 of [contracts/configuration.md](./contracts/configuration.md#error-codes-added) in `internal/errcode/ui.go`, with en and es message keys in `internal/i18n/catalog/` (FR-005)
- [X] T003 [P] Configuration tests in `internal/collector/config/ui_test.go`: defaults, ranges and reload class of every key of [contracts/configuration.md](./contracts/configuration.md); an idle time above the absolute one is refused; `ui.enabled` has no effect without the API (FR-001, FR-023, FR-031)
- [X] T004 Add the `ui.*` struct with `doc` tags and validation in `internal/collector/config/ui.go`; update `testdata/collector/valid.yaml` and `invalid.yaml` (FR-031) (depends on T002, T003)
- [X] T005 [P] Register the metrics of [contracts/metrics.md](./contracts/metrics.md) in `internal/collector/metrics/metrics.go`, with the new reasons of `collector_api_refused_total`, and test the fixed sets of labels in `internal/collector/metrics/metrics_test.go` (FR-031)
- [X] T006 [P] Add `chromedp` to `go.mod` for tests, check its license and those of its dependencies in `tools/check/licenses.yaml`, and test in `cmd/aztarn/imports_test.go` that neither it nor `html/template` or `text/template` is linked into the binary, and in `internal/agent/imports_test.go` that the agent does not reach `internal/ui` or `internal/session` (R-03, R-17)
- [X] T007 Extend `internal/testkit/browser/` with a harness, and add `internal/testkit/webrig/`: a collector over SQLite with golden calls and a clock that the test moves, a page per language and theme, `Step` helpers (open, type, press, read), and a failure on any script dialog, console error or violation of the content policy; skip with `SkipReason` without a browser, fail with `STRICT=1`; connect the suites `e2e` and `security` in `tools/testrun/main.go` (R-16) (depends on T006)
- [X] T008 [P] Vendor axe-core with its version, SHA-256 and license in `internal/testkit/browser/vendor/`, with a helper `Accessible(t, page)` in `internal/testkit/browser/axe.go` that fails with the rule and element, and an entry in `tools/check/licenses.yaml` (R-14; SC-005)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: What writes a page, what decides who gets it, and what every script shares.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for the foundation (write first, see them fail)

- [X] T009 [P] Builder tests in `internal/ui/html/html_test.go`: text and attributes escaped; invalid UTF-8 and control characters visible; no function takes markup, script, style or an event attribute (checked over the exported names); an address only from the page table; and `FuzzHTML`, which parses the result with `golang.org/x/net/html` and compares structure and text (FR-004, R-03; SC-006)
- [X] T010 [P] Format tests in `internal/ui/format/format_test.go` over one table of examples, `internal/ui/format/testdata/examples.json`: numbers with grouping, durations, bytes, percentages, dates and times in both languages, the zone always written, the repeated hour of a clock change told apart by its offset, a value that is absent never as zero (FR-005, FR-029, R-13)
- [X] T011 [P] Page table tests in `internal/ui/routes_test.go`: a row without permission, declared twice or without title stops the start; no page outside [contracts/pages.md](./contracts/pages.md), and each one equal to its row there (that all of them exist is checked in the polish phase); navigation only from the table and only what the person may open; an unknown parameter is refused; `next` accepts only paths of the table (FR-018, FR-021, FR-022)
- [X] T012 [P] Asset tests in `internal/ui/assets/assets_test.go`: the directory of the fingerprint changes with any file, one year of cache, compression once, 404 for another fingerprint, no address of another server in any file, and the weight of each page under 300 KB compressed (FR-001, FR-002, FR-019, R-15)
- [X] T013 [P] Contrast test in `internal/ui/assets/contrast_test.go`: reads the tokens of `app.css`, computes every declared pair of text and background in both themes, and compares the tokens with `docs/design/ui-reference.md` (FR-006, FR-008, R-14; SC-005)
- [X] T014 [P] Text tests in `internal/ui/text_test.go`: walks the source and refuses a constant text given as data; every `ui.*` key is used and every used key exists; only `ui.js.*` keys go to the script file of a language (FR-005; SC-004)

### Implementation

- [X] T015 Implement the builder in `internal/ui/html/{html,address,icon}.go` with the `//aztarn:parser` marker for its fuzz target (FR-004) (depends on T009)
- [X] T016 [P] Implement the formats in `internal/ui/format/format.go` (FR-005) (depends on T010)
- [X] T017 [P] Write the tokens, base elements and components of `docs/design/ui-reference.md` for both themes in `internal/ui/assets/css/app.css`; add the tokens that the dark theme lacks to the reference first (FR-006, FR-008) (depends on T013)
- [X] T018 [P] Write the shared modules `internal/ui/assets/js/{app,format,keys,list,stream}.js`: start of a page, the formats of T010, shortcuts, rows with one focus, a stream that connects again, stops 10 s after the tab is hidden and says when values are not current (FR-003, FR-007, R-07, R-13)
- [X] T019 Implement the serving of assets and the script file per language in `internal/ui/assets/assets.go` (FR-001, FR-019) (depends on T012, T017, T018)
- [X] T020 Implement the page table and its router in `internal/ui/routes.go` with `data-model.md` `Page.method`, `Page.path`, `Page.rule`, `Page.monitoring`, `Page.passive`, `Page.records`, `Page.title`, `Page.navigation` and `Page.wide` (FR-021, FR-022) (depends on T011, T015)
- [X] T021 Move what the handlers of `internal/api/{calls,saved,deep,nodes,live,collector}.go` do between the access decision and the JSON into functions that `internal/ui` can call, with the same records, limits and tests; no answer of the API changes (FR-022, R-02; SC-010)

**Checkpoint**: a page can be written and served only through the table; all existing suites pass; the API answers byte for byte as before.

---

## Phase 3: User Story 1 – Sign in and stay in control of access (Priority: P1) 🎯

**Goal**: A person exchanges a token for a session, gets what their permissions allow, and loses it when the token ends. Tokens can be renewed.

**Independent Test**: Every page without identity, with an ended one, without each permission and limited to one node, compared with the API; a renewal in the middle of a session.

### Tests (write first)

- [X] T022 [P] [US1] Session tests in `internal/session/session_test.go`: the end by each reason, 20 per identity with the least recently used one ended, 1,000 in total, last use only by requests that are not passive, also with `Aztarn-Passive` and live streams of the API, a monitoring session without the two limits, the file without a secret, a start with a damaged file (FR-023; SC-012)
- [X] T023 [P] [US1] Renewal tests in `internal/access/tokens_test.go`: another secret with the same identity, the generation, an expired token that is still listed, a revoked one, a name taken meanwhile, the limit of valid tokens, no change without its audit record; a restored token that the server does not know is expired, keeps its saved searches and works after `renew`; private saved searches stay after an expiry and go with a revocation or when the token is no longer listed; `MergeRestored` keeps the higher generation (FR-032; SC-012)
- [X] T024 [P] [US1] Command tests in `internal/cli/collector_api_token_test.go`: `renew` with each exit code of [contracts/cli.md](./contracts/cli.md), the secret shown once, the notice of 14 days in `list` (FR-032)
- [X] T025 [P] [US1] Sign-in tests in `internal/ui/signin_test.go`: the same answer for an unknown, wrong, expired and revoked token; the cookie with encryption, behind a declared proxy and without either; a sign-in sent from another site is refused; `next` keeps the parameters; a request that comes from another site gets the page that loads again, once; the limit of failures does not end open sessions; the token in no log, record or address (FR-009, FR-025, R-04)
- [X] T026 [P] [US1] API session tests in `internal/api/session_test.go`: the cookie where a token is accepted, a header that wins over it, a passive request that does not prolong the session, a change from another site refused with AZ-1401, a monitoring screen refused with AZ-1402 (FR-024, FR-022)
- [X] T027 [US1] Access matrix in `internal/ui/access_test.go`, made from the page table: every page and action without identity, without its permission, limited to a node outside, from another site, and as a monitoring screen, compared with the declaration and with the records it leaves (FR-022, FR-024; SC-008) (depends on T011)

### Implementation

- [X] T028 [US1] Implement sessions in `internal/session/session.go` with `data-model.md` `Session.id`, `Session.secret_sha256`, `Session.kind`, `Session.identity`, `Session.generation`, `Session.began_at`, `Session.last_used_at`, `Session.from` and `Session.zone` (FR-023, R-04) (depends on T022)
- [X] T029 [US1] Implement `Renew` in `internal/access/tokens.go` with `data-model.md` `API token.secret_sha256`, `API token.expires_at`, `API token.generation`, `API token.renewed_at` and `API token.renewed_by`; `MergeRestored`, also for tokens that the server does not know; and delete what belongs only to a token when it is revoked or no longer listed, also in `internal/search/saved/saved.go` (FR-032, R-06) (depends on T023)
- [X] T030 [US1] Add `api_token_renew` to the admin socket in `internal/collector/admin/` with the audit action `api_token.renew`, and the command in `internal/cli/collector_api_token.go` (FR-032) (depends on T024, T029)
- [X] T031 [US1] Accept the session as an identity in `internal/api/server.go`, with `http.CrossOriginProtection` for what changes something, and end the streams of a session in `internal/api/live.go`; add `session.begin` and `session.end` to `internal/accesslog/` (FR-022 to FR-024) (depends on T026, T028)
- [X] T032 [US1] Implement the handler of the UI in `internal/ui/server.go`: the same limits and request ID as the API, headers of R-05, answers of [contracts/pages.md](./contracts/pages.md#answers) with the page of an error, and metrics; join it to the listener in `internal/collector/api.go` (FR-001, FR-004, FR-024) (depends on T020, T031)
- [X] T033 [US1] Write the frame in `internal/ui/frame.go`: sidebar from the page table, toolbar, notice of a token that expires in 14 days or less, source code link; and the pages of sign-in, sign-out, errors and `GET /license` in `internal/ui/{signin,errors,about}.go` (FR-009, FR-017a, FR-021, FR-033) (depends on T032)
- [X] T034 [US1] Test in `internal/storage/backup/restore_test.go` that a backup has no sessions, and which tokens a restore names, on a new server and over an installation; then leave sessions out in `internal/storage/backup/`, name in the restore the tokens that came back expired and those that kept a newer secret, and add `ui` to `aztarn collector status` in `internal/collector/statusview/` (FR-023, FR-031, FR-032) (depends on T028, T029)
- [X] T035 [US1] Browser tests in `internal/ui/e2e/signin_test.go`, both languages and themes: scenarios 1, 2 and 7 of the story and the notice of scenario 5 (the rest needs later screens: 4 in T050, 3 and 6 in T065, the end of 5 in T071 and T081), a link opened from another site, a revocation and a renewal with a page open, and `Accessible` on each page (FR-009, FR-023; SC-005, SC-008, SC-012) (depends on T007, T008, T033)
- [X] T036 [P] [US1] Write the part of a person's token in `docs/{en,es}/administration/sso-and-tokens.md` (create, sign in, renew, revoke) and `docs/{en,es}/security/hardening.md` (sessions, monitoring screen, addresses in proxy logs); add the keys to the generated reference

**Checkpoint**: a person signs in to an empty frame with their navigation; nothing answers without its permission.

---

## Phase 4: User Story 2 – Find a call (Priority: P1)

**Goal**: Search from the browser, with tokens, errors at their position, exact partial results and addresses that can be shared.

**Independent Test**: Every documented search example through the page, compared with the API.

### Tests (write first)

- [X] T037 [P] [US2] Parts tests in `internal/query/parts_test.go`: the text of a query divided into tokens with positions that join to the same text, also with mistakes; digits only as `number:`, a text with `@` as `callid:`, any other text unchanged with the fields that could be meant (FR-012, R-10)
- [X] T038 [P] [US2] Search page tests in `internal/ui/search_test.go`: every example of `docs/en/user-guide/search.md` gives the calls of the API; a relative range is redirected to an absolute one before any record; a mistake is marked and the text kept; partial with its covered range and "continue"; storage that does not answer, with the reason and the text kept; a range over the maximum with the counts; a field that is not measured; the total only when known; one record for each search and none for its next pages (FR-012, FR-018, FR-026, FR-029; SC-010)

### Implementation

- [X] T039 [US2] Implement the parts and the plain forms in `internal/query/parts.go` (FR-012) (depends on T037)
- [X] T040 [US2] Write the page in `internal/ui/search.go`: field with tokens, range with common choices, assisted filters from the field catalog without those that are not measured, results with alternating rows and selection, notices, counts per minute for long ranges as an SVG chart with its table (FR-012, FR-018, FR-021, FR-026, FR-029) (depends on T038, T039)
- [X] T041 [US2] Write `internal/ui/assets/js/search.js` and, for the rules of the parts, `internal/ui/assets/js/parts.js`: suggestions of fields and closed values without requests, tokens that can be edited with the keyboard, copy as an absolute or relative link, row and position restored after "back" with only the internal ID kept (FR-007, FR-012, FR-018) (depends on T040)
- [X] T042 [US2] Browser tests in `internal/ui/e2e/search_test.go`, both languages and themes: the six scenarios, without JavaScript, with the keyboard only, at 1024 px and at the width of a phone, `Accessible` (FR-002, FR-006, FR-012; SC-005) (depends on T041). Scenario 3 is in T038, with an answer made for it; going back in scenario 6 is tested here with another page, and with a call in T050
- [X] T043 [P] [US2] Write the search screen in `docs/{en,es}/user-guide/search.md` and `docs/{en,es}/user-guide/screens.md` (frame and search), with what an address contains

**Checkpoint**: a call is found from the browser. With US1 this is the first version that a person can use.

---

## Phase 5: User Story 3 – Call detail tells the story of one call (Priority: P1)

**Goal**: The ladder, the raw SIP on request, the summary and the media table, for stored calls and calls in progress.

**Independent Test**: Golden calls and one of 5,000 messages, compared with the golden results.

### Tests (write first)

- [X] T044 [P] [US3] Page tests in `internal/ui/call_test.go` over the golden calls: order, lanes grouped by node, merged messages, retransmission, late, corrections with source, size and confidence, release, media table with announced and observed addresses and RTCP, absent values as not observed; each state of the detail with its reason; the same page for a call that does not exist and one outside the scope (FR-011, FR-029; SC-010)
- [X] T045 [P] [US3] Visit tests in `internal/ui/visit_test.go`: opening leaves no reading; the first selection leaves one and the others none; another visit leaves another; the limits of `data-model.md` Visit; without the permission no raw text and a notice (FR-011, FR-022)

### Implementation

- [X] T046 [US3] Implement visits and `GET /calls/{uuid}/raw` in `internal/ui/raw.go`, with `data-model.md` `Visit.session`, `Visit.call_uuid`, `Visit.id` and `Visit.recorded_at`, and the page of one message for browsers without script (FR-011, R-09) (depends on T045)
- [X] T047 [US3] Write the page in `internal/ui/call.go`: summary, media path table, list of messages in pages of 200, notices, copyable link (FR-011, FR-029) (depends on T044). The rows of the search lead to it
- [X] T048 [US3] Write the ladder in `internal/ui/assets/js/ladder.js`: rows of fixed height with only the visible ones as elements, lanes under their node, arrows in SVG, markers, duplicates that unfold, one focus, position and size for assistive technology (FR-011, FR-020, R-09) (depends on T047)
- [X] T049 [US3] Write `internal/ui/assets/js/call.js`: raw SIP pane with "show more", exact bytes and copy, the raw text asked for at the first selection, and a call in progress followed by the live events, with the detail asked again at most every 2 s and the selection kept (FR-003, FR-011) (depends on T046, T048)
- [X] T050 [US3] Browser tests in `internal/ui/e2e/call_test.go`, both languages and themes: the seven scenarios, scenario 4 of User Story 1, a call in progress that does not prolong the session, 5,000 messages with the time to the first ones and no pause above 100 ms while scrolling, a call that ends while open, many nodes, very long headers, without JavaScript, keyboard only, `Accessible` (FR-011, FR-020; SC-003, SC-005) (depends on T049); scenario 6 of User Story 2 with a call
- [X] T051 [US3] Script corpus in `testdata/security/xss/` and tests in `internal/ui/security/xss_test.go`: each text through every captured field (URIs, display names, headers, SDP, User-Agent, node names, CNAME) and through every parameter, on every page that exists; nothing runs and no violation is reported; new pages join from the page table (FR-004; SC-006) (depends on T007, T042, T049)
- [X] T052 [P] [US3] Write `docs/{en,es}/user-guide/call-detail.md`: how to read the ladder, the corrections and the media table; the parts of 006, 007 and 010 stay named as not available

**Checkpoint**: a call is found, opened and understood from the browser.

---

## Phase 6: Review of the look

**Purpose**: The maintainer sees real screens before the rest is built (plan, delivery order 4).

- [X] T053 Write `tools/screenshots/main.go`: images of a list of pages from golden data in both languages and themes, repeatable, with only documentation addresses and fictitious numbers; and `make screenshots` (012 FR-012)
- [X] T054 Show the maintainer the images of sign-in, search and call detail, light and dark, at 1440 and 1920 px. **Stop here until they answer**
- [X] T055 Apply their corrections: first in `docs/design/ui-reference.md`, then in `internal/ui/assets/css/app.css` and the pages; run T013, T035, T042 and T050 again (FR-006) (depends on T054). Their answer: the look stays as it is, with complete information; SIP error codes (400 to 699) are red in the search, the call detail and the ladder, and no other observed value has a color

---

## Phase 7: User Story 4 – Live panel shows what is happening now (Priority: P1)

**Goal**: Counters, chart, calls in progress with a bar for each direction, and nodes, live and without cost for each panel.

**Independent Test**: A synthetic scenario with media in one direction and loss; each element shows the expected values within 2 s.

### Tests (write first)

- [X] T056 [P] [US4] Totals tests in `internal/collector/assembly/media_test.go` and `internal/collector/live/index_test.go`: the live totals of each direction equal those of the call once stored, over the golden calls; several nodes are not added; unknown direction is absent; a call whose media stopped keeps its totals; no data race (FR-010, R-07; SC-010)
- [X] T057 [P] [US4] Board tests in `internal/ui/panel/board_test.go`: one board for equal filters and scopes, and two for different scopes; only rows that changed; order; an update that was missed gives the whole view; at most 4 updates per second; the end without panels; 32 boards; rows outside the scope never appear; active calls of each node; an update every 5 s with its `pace` under pressure, and the normal pace 10 s after it (FR-003, FR-010, FR-030)
- [X] T058 [P] [US4] Count tests in `internal/ui/panel/counts_test.go`: today from midnight in the zone, also on a day of 23 hours; calls in progress by the minute in which they began; hours that are over read once; last week absent when not stored; an old correction appears; storage that does not answer gives absent numbers with the reason, and the panel goes on; one read for equal scope and zone (FR-010, FR-029, FR-030, R-08)

### Implementation

- [X] T059 [US4] Move `totals` of `internal/collector/closer/summary.go` to a function shared with `internal/collector/assembly/shard.go`, and add `data-model.md` `Live row.media` to `internal/collector/live/index.go` (FR-010, R-07) (depends on T056)
- [X] T060 [US4] Add `rtp_from_caller` and `rtp_from_callee` to `LiveCall` in `internal/api/live.go`; regenerate `internal/api/openapi.json`, its baseline and `docs/{en,es}/reference/api.md` (FR-010) (depends on T059)
- [X] T061 [US4] Implement boards in `internal/ui/panel/board.go` with `data-model.md` `Board.key`, `Board.rows`, `Board.views`, `Board.panels` and `Board.seq`, the active calls of each node, and the slower pace from `Runtime.pressure` in `internal/collector/api.go` (FR-010, FR-030) (depends on T057, T059)
- [X] T062 [P] [US4] Implement the counts in `internal/ui/panel/counts.go` (FR-010, R-08) (depends on T058)
- [X] T063 [US4] Write the stream of [contracts/live-panel.md](./contracts/live-panel.md) and the page in `internal/ui/live.go`: counters, chart as SVG with its table, list, filter, nodes in the sidebar, what is counted and since when; the state of the moment when no more streams are allowed (FR-003, FR-010, FR-018) (depends on T061, T062)
- [X] T064 [US4] Write `internal/ui/assets/js/live.js`: rows that do not move while in use, new calls announced, bars, chart steps that open the search, values marked as not current, announcements at most every 10 s, no animation when motion is reduced (FR-003, FR-006, FR-010, FR-029) (depends on T063)
- [X] T065 [US4] Browser tests in `internal/ui/e2e/live_test.go`, both languages and themes: the six scenarios, scenarios 3 and 6 of User Story 1, a hidden tab, five tabs of one person, a monitoring screen past the idle time, another version of the collector, keyboard only, `Accessible` (FR-003, FR-010, FR-023; SC-002, SC-005) (depends on T064)
- [X] T066 [US4] Benchmark `ui-panels` in `tools/bench/ui_linux.go` with its budgets in `bench/budgets.yaml`: 20 panels with 5 filters at 5,000 simultaneous calls against the same load without them; processor, memory, drops, delay to the panel (FR-030; SC-002, SC-009) (depends on T063)
- [X] T067 [P] [US4] Write the live panel and the monitoring screen in `docs/{en,es}/user-guide/screens.md`, and `docs/{en,es}/operations/capacity.md` with the result of T066

**Checkpoint**: every P1 story works; the panel holds its budget.

---

## Phase 8: User Story 5 – Saved and deep searches (Priority: P2)

**Goal**: Save, share and run searches; start, follow and cancel deep searches.

**Independent Test**: Each action through the pages, with its effect seen through the API.

- [X] T068 [P] [US5] Page tests in `internal/ui/{saved,deep}_test.go`: private and shared, a change with an old version, one that cannot be interpreted; `header:` offers a deep search and starts nothing; each state and reason of a job; matches with their message; progress is passive; the owner and the manager (FR-012, FR-022, FR-023)
- [X] T069 [US5] Write saved searches in `internal/ui/saved.go`, in the sidebar and in the search page (FR-012) (depends on T068)
- [X] T070 [US5] Write deep searches in `internal/ui/deep.go` and `internal/ui/assets/js/deep.js`: form, list, progress, matches that open the call at their message, calls not looked into (FR-012, FR-029) (depends on T068)
- [X] T071 [US5] Browser tests in `internal/ui/e2e/searches_test.go`, both languages and themes: the four scenarios, saved searches found again after a renewal, `Accessible` (FR-012, FR-032; SC-005, SC-012) (depends on T069, T070)
- [X] T072 [P] [US5] Write the screens in `docs/{en,es}/user-guide/deep-search.md` and `docs/{en,es}/user-guide/search.md`

---

## Phase 9: User Story 6 – Nodes and state of the system (Priority: P2)

**Goal**: See and connect nodes, and see how the collector is, without a terminal.

**Independent Test**: Each action through the pages, with its effect through the API and in the audit.

- [X] T073 [P] [US6] Page tests in `internal/ui/{nodes,system}_test.go`: the enrollment token once and not after "back"; revoking needs its confirmation; the audit names the token of the person; the heplify command for each transport with names that need quoting; the page says that nothing was created and no key reaches the server; notices only for those who may see them (FR-014, FR-016, FR-022)
- [X] T074 [US6] Write nodes in `internal/ui/nodes.go` and `internal/ui/assets/js/hep.js`, with the key made in the browser; check the flags of the command against the official documentation of heplify (FR-014, R-12) (depends on T073)
- [X] T075 [US6] Write the state of the system, storage and events in `internal/ui/system.go`, and the notices in `internal/ui/frame.go` (FR-016) (depends on T073)
- [X] T076 [US6] Browser tests in `internal/ui/e2e/admin_test.go`, both languages and themes: the five scenarios, `Accessible` (FR-014, FR-016; SC-005) (depends on T074, T075)
- [X] T077 [P] [US6] Write the screens in `docs/{en,es}/administration/nodes.md` and `docs/{en,es}/installation/hep-sources.md`

---

## Phase 10: User Story 7 – English or Spanish, light or dark, by person (Priority: P2)

**Goal**: Each person keeps their language, zone, theme, page size and shortcuts.

**Independent Test**: Every page in both languages and themes; two people in different zones.

- [X] T078 [P] [US7] Preference tests in `internal/session/preferences_test.go`: values, defaults, a value of a later version kept, 1,000 at most, deleted with the token, inside the backup, the same after a renewal (FR-028, FR-032; SC-012)
- [X] T079 [US7] Implement preferences in `internal/session/preferences.go` with `data-model.md` `Preferences.identity`, `Preferences.language`, `Preferences.zone`, `Preferences.theme`, `Preferences.page_size` and `Preferences.shortcuts`, and include them in `internal/storage/backup/` (FR-028) (depends on T078)
- [X] T080 [US7] Write the page in `internal/ui/preferences.go`, the choice before signing in, and the help of the shortcuts in `internal/ui/assets/js/keys.js` (FR-007, FR-008, FR-028) (depends on T079)
- [X] T081 [US7] Browser tests in `internal/ui/e2e/preferences_test.go`: the three scenarios; preferences found again after a renewal; every page of the table in both languages without a text of the other; the examples of T010 in the browser; every shortcut and its visible control (FR-005, FR-007, FR-028; SC-004) (depends on T080)
- [X] T082 [P] [US7] Write preferences, languages, themes and the table of keyboard shortcuts in `docs/{en,es}/user-guide/screens.md` (FR-007, FR-028)

---

## Phase 11: User Story 8 – Compare two calls (Priority: P3)

**Goal**: Two calls side by side with their differences.

**Independent Test**: Golden pairs with known differences.

- [X] T083 [P] [US8] Tests in `internal/calldiff/calldiff_test.go`: golden pairs, a retransmission on one side, headers in another order, SDP by line, values of each call left out unless asked for, 500 messages, equal calls without a difference (FR-027, R-11)
- [X] T084 [US8] Implement the alignment in `internal/calldiff/calldiff.go` with `data-model.md` `Comparison.first`, `Comparison.second`, `Comparison.rows`, `Comparison.rows.state`, `Comparison.rows.differences` and `Comparison.summary` (FR-027) (depends on T083)
- [X] T085 [US8] Write the page in `internal/ui/compare.go`, reached from the selection of the search; without raw SIP it compares what the person may see, and says so (FR-012, FR-027) (depends on T084)
- [X] T086 [US8] Browser tests in `internal/ui/e2e/compare_test.go`, both languages and themes: the two scenarios, two readings recorded, `Accessible` (FR-027; SC-005) (depends on T085)
- [X] T087 [P] [US8] Add the comparison to `docs/{en,es}/user-guide/call-detail.md`

---

## Phase 12: User Story 9 – About screen (Priority: P3)

**Goal**: Version, quotation, license, source code and author.

**Independent Test**: Each field, with the version of the build.

- [X] T088 [P] [US9] Tests in `internal/ui/about_test.go`: every field of FR-017 word for word in both languages, commit and date from the build and "not known" without them, the configured source address equal here, in `GET /version` and in `aztarn version` (FR-017, FR-017a, R-18)
- [X] T089 [US9] Write the dialog and its page in `internal/ui/about.go`, and print the source address in `aztarn version` in `internal/cli/` (FR-017, FR-017a) (depends on T088)
- [X] T090 [US9] Browser test in `internal/ui/e2e/about_test.go`: dialog and page, focus returned on closing, the source code link before signing in, `Accessible` (FR-017, FR-017a; SC-005) (depends on T089)

---

## Phase 13: Polish & Cross-Cutting Concerns

- [X] T091 [P] Benchmark `ui-open` in `tools/bench/ui_open.go`: weight of each page, time to the first live data, a call of 5,000 messages; and `collector-idle` with the UI, against the budgets (FR-019, FR-020; SC-001, SC-003, SC-011)
- [X] T092 [P] Snapshots of the key screens in `internal/ui/e2e/snapshot_test.go` with their tolerance and the references in `internal/ui/e2e/testdata/` (Testing Requirements)
- [X] T093 [P] Finish `docs/{en,es}`: `installation/collector-configuration.md`, `security/{threat-model,audit-log}.md`, `operations/{monitoring,troubleshooting,backup-and-restore}.md`, `testing/{prerequisites,benchmarks}.md`; images of T053 in the user guide
- [X] T094 Load test in `internal/collector/integration_ui_load_test.go`: panels, searches and a deep search while calls arrive; no drop, and an answer to every page (FR-030; SC-009)
- [X] T095 Run `FuzzHTML` and the fuzz targets of `internal/query` for the configured time; add what they find to `testdata/` (SC-006)
- [X] T096 Measure the binary, the resident memory of the agent and of the idle collector before and after, and record them in research.md R-17; the agent must not grow beyond the variation between runs without the change, measured with at least five of each (SC-011)
- [X] T097 Run [quickstart.md](./quickstart.md) from start to end in Chromium and by hand in Firefox; correct what differs
- [X] T098 Test in `internal/ui/routes_test.go` that every row of contracts/pages.md exists; compare the code with spec, contracts and data model, and correct the documents or the code; update the amended contracts of 002, 003 and 004
- [X] T099 Set the status of `specs/005-web-ui/spec.md` to `Implementing`, which makes `reqcov` require a test for each requirement except FR-013 and FR-015. Gates: `make check`, `make test`, `make bench`, with the state of each success criterion recorded here. Open until somebody has them: Safari, the reference laptop (SC-001, SC-003), a person who has never used Aztarn (SC-007)

### State of the success criteria (2026-12-26)

Measured on the development machine; the profiles are in `docs/en/testing/benchmarks.md`.

| Criterion | State |
|---|---|
| SC-001 | Met here: first live data after 85 ms at most without a cache, browser and collector on one machine; 0.4 s in Firefox over the network of a virtual machine. **Open**: the reference laptop over a LAN |
| SC-002 | Met: p95 1.25 s from capture to panel |
| SC-003 | Met here: first messages of 5,000 after 286 ms at most, longest pause 50 ms. **Open**: the reference laptop |
| SC-004 | Met: `make check` compares both catalogs and refuses text outside them |
| SC-005 | Met: no violation on any page, in both languages and themes |
| SC-006 | Met: the corpus runs nothing. `FuzzHTML`, `FuzzQuery` and `FuzzRange`, 60 s each, found nothing, so nothing was added to `testdata/` |
| SC-007 | **Open**: needs a person who has never used Aztarn |
| SC-008 | Met: every row of the page table |
| SC-009 | Met: 20 panels add 3.2 % of a core and 11 MiB at 5,000 simultaneous calls, without drops. With 250 calls per second, pages and deep searches beside them (`TestPagesUnderLoad`), every page answered within 25 ms |
| SC-010 | Met |
| SC-011 | Met: 21.7 MiB with the UI on. The agent did not grow (research R-17) |
| SC-012 | Met; an open screen goes to sign-in within 1 s of the renewal |
| FR-019 | Met: the heaviest page is 30 KiB of 300 |

[quickstart.md](./quickstart.md) was run with a real collector and agent, by hand in Firefox 162 and by the suites in Chromium. It showed that a connection that goes silent without being closed kept old values on the screen as current: the event `beat` was added to the [contract](./contracts/live-panel.md) and to both streams. Safari is **open**.

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (1)** has no dependencies. **Foundational (2)** needs it and blocks every story.
- **US1 (3)** needs phase 2, and every other story needs US1: no page answers without a session.
- **US2 (4)** and **US3 (5)** need US1. US3 can be opened by its address without US2.
- **Review (6)** needs US1 to US3, and comes before the other stories.
- **US4 (7)** needs US1. T056 and T059 can start after phase 2.
- **US5 (8)** needs the search page of US2 and the call of US3 (a match opens its message). **US6 (9)** and **US7 (10)** need only US1. **US8 (11)** needs US2 (selection) and US3 (raw SIP and its records). **US9 (12)** needs US1.
- **Polish (13)** needs all stories.

### Within Each User Story

- Tests are written first and fail before the implementation. Those of a browser come after the page, because they need it to run.
- Functions without HTML before the page, the page before its script, the script before the guide.
- Touched by several tasks, one after another: `internal/ui/routes.go`, `internal/ui/frame.go`, `internal/ui/assets/css/app.css`, `internal/i18n/catalog/{en,es}.yaml`, `internal/api/live.go`, `internal/storage/backup/`, and the pages `user-guide/screens.md` and `user-guide/search.md`.

### Parallel Opportunities

- Setup: T001, T002, T003, T005, T006 and T008.
- Foundational tests T009 to T014; then T016 to T018 beside the builder.
- US1 tests T022 to T026; sessions (T028) beside renewal (T029).
- US2 tests T037 and T038; US3 tests T044 and T045; US4 tests T056 to T058, then boards (T061) beside counts (T062).
- After the review, US5, US6 and US7 do not depend on each other.

## Parallel Example: User Story 4

```text
Task: "Totals tests in internal/collector/assembly/media_test.go"
Task: "Board tests in internal/ui/panel/board_test.go"
Task: "Count tests in internal/ui/panel/counts_test.go"

Then:
Task: "Boards in internal/ui/panel/board.go"
Task: "Counts in internal/ui/panel/counts.go"
```

## Implementation Strategy

### MVP First

1. Phases 1 and 2: what writes and serves a page.
2. US1: sign in. Alone it shows an empty frame, so the first version that is of use is US1 with US2.
3. US3, and then the review of the look. Correcting three screens is cheap, and fifteen are not.

### Incremental Delivery

1. US1 and US2: a call is found.
2. US3: it is understood. Review.
3. US4: the P1 scope is complete.
4. US5, US6, US7: daily work and administration.
5. US8, US9 and polish.

## Notes

- [P] tasks touch different files and do not depend on incomplete tasks.
- Commit after each phase; the maintainer commits.
- If a task shows that the spec or a contract is wrong, the document is corrected first, then the code.
- Tests use their own browser profile, containers and databases, never those already in use on the machine.
- Images and tests contain only golden or synthetic data.
