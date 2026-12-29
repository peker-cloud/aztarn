---

description: "Task list for users, access control and audit (008)"
---

# Tasks: Users, Access Control and Audit

**Input**: Design documents from `specs/008-users-access-audit/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI and the spec's Testing Requirements make tests mandatory, and they are written before the code they verify. Go tests sit next to the code (`*_test.go`); those that need a browser carry the `e2e` or `security` tag of 012. Every test function carries `// Requirements: 008/FR-xxx`; success criteria are named in the comment text, not in that line.

**Organization**: One phase per user story, in the plan's delivery order: US1, US2 with a review of the look, US3 in two parts (limits, then statistics), US6, US5, US4. US6 is P1 and comes before the P2 stories.

**Upstream dependencies**: 002 (administrative record, admin socket), 003 (migrations, backup), 004 (access decision, tokens, access record), 005 (sessions, pages), 006 (definitions, trunks, statistics) and 007 (links) are in place.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: User story the task belongs to (US1–US6)
- Every new source file, also JavaScript, CSS and SQL, starts with the SPDX header
- Every new user-facing string gets an English and a Spanish catalog entry
- Field constraints are cited as `data-model.md` `Entity.field`; the data model is canonical. Entities, by its headings: `User`, `Limits`, `Role`, `Mapping`, `Tenant`, `TokenSignIn` (Sign-in with tokens), `SavedSearch`, `Token` (API token), `Session`, `Call`, `MinuteAggregate` and `Quality` (Statistics), `AuditRecord`, `AccessRecord`
- When a task changes what another specification says ([plan.md](./plan.md#changes-to-other-specifications)), that document is changed first, in the same task
- A task that uses a module of [research.md](./research.md) R-13 for the first time adds it to `go.mod` with its exact version, and runs `go run ./tools/check licenses govulncheck`
- "Review by the maintainer" is done by a person

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Packages, codes, configuration, metrics.

- [X] T001 [P] Create package skeletons with SPDX headers and package docs: `internal/accounts`, `internal/sso`, `internal/sso/oidc`, `internal/sso/ldap`, `internal/audit`; test in `internal/accounts/imports_test.go` that `accounts` reaches no network, storage or HTML, and that `sso` does not reach `accounts`
- [X] T002 [P] Register the codes AZ-1701 to AZ-1716 and AZ-1720 to AZ-1724 of [contracts/rest-api.md](./contracts/rest-api.md#errors) in `internal/errcode/accounts.go`, with en and es message keys in `internal/i18n/catalog/{en,es}.yaml` (FR-005, FR-027)
- [X] T003 [P] Configuration tests in `internal/collector/config/accounts_test.go`: defaults, ranges and reload class of every key of [contracts/configuration.md](./contracts/configuration.md#keys-of-the-collector); OIDC without `public_url`, LDAP without encryption, a secret written in the file, a repeated name and more than 8 providers are refused with the reason; nothing is required for local accounts (FR-005, FR-006, FR-013, FR-018)
- [X] T004 Add `sign_in.*`, `sso.*` and `audit.*` with `doc` tags, validation and secrets from the environment or a file in `internal/collector/config/accounts.go`, absent from the diagnostic bundle; update `testdata/collector/valid.yaml` and `invalid.yaml` (FR-013, FR-018) (depends on T003)
- [X] T005 [P] Register the metrics of [contracts/configuration.md](./contracts/configuration.md#metrics) in `internal/collector/metrics/metrics.go`; test in `metrics_test.go` that each label has a fixed set of values and that no name of a person, group, tenant or address can be one (FR-028)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Users exist as identities, and sessions and records know them.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for the foundation (write first, see them fail)

- [X] T006 [P] Keep a state directory written by the version of 007 (tokens in every state, sessions, saved searches, preferences, definitions, both records) in `testdata/collector/state-007/`, made by a program in `tools/goldencases` with fictitious data; test in `internal/collector/upgrade_test.go` that it opens unchanged and that every token gets the same answers, media keys apart, which T036 adds (FR-010, FR-024; SC-006)
- [X] T007 [P] Store tests in `internal/accounts/store_test.go`: every field and limit of `User` and `Role`; whole or not at all when the disk fails; a damaged file does not stop the collector, refuses sign-ins and gives an event; two changes from one version; the number of users and roles; IDs of deleted accounts kept; `FuzzAccounts` (FR-008, FR-015, FR-026, FR-029)
- [X] T008 [P] Decision tests in `internal/access/user_test.go`: kind `user`; permissions of several roles add up; a change counts on the next request; rules "any identity" and "any user"; a disabled user has nothing; the zero value of everything is refused (FR-007, FR-008, FR-019, FR-026)
- [X] T009 [P] Session tests in `internal/session/user_test.go`: identity by kind and ID; `setup` opens only its pages, lasts 15 minutes, ends with a restart, 3 by person and 500 in all; `generation` ends the other sessions; a new secret at sign-in and when permissions grow; sessions of 007 are read (FR-004, FR-026)

### Implementation

- [X] T010 Implement users and roles with their file in `internal/accounts/{store,user,role}.go` and `internal/collector/state/state.go`, with `data-model.md` `User.id`, `User.name`, `User.display_name`, `User.kind`, `User.provider`, `User.subject`, `User.state`, `User.roles`, `User.limits`, `User.generation`, `User.created_at`, `User.created_by`, `User.changed_at`, `User.version`, `User.groups_checked_at`, `User.last_sign_in_at`, `Role.id`, `Role.name`, `Role.permissions`, `Role.second_factor`, `Role.built_in`, `Role.version`; built-in roles of [contracts/permissions.md](./contracts/permissions.md#built-in-roles) (FR-008, FR-015, FR-026, R-02) (depends on T001, T002, T007)
- [X] T011 Add the kind `user`, the new permissions and the rules "any identity" and "any user" to `internal/access/{identity,decide}.go`; the tables of `internal/api/routes.go` and `internal/ui/routes.go` accept them and still refuse a row that says nothing (FR-007, R-01) (depends on T008, T010)
- [X] T012 Extend `internal/session/session.go` with `data-model.md` `Session.identity`, `Session.kind` and `Session.provider_until`, and join users, sessions, streams and jobs in `internal/collector/{run,api}.go` by the callbacks of a token that ends (FR-004, FR-026, R-05, R-16) (depends on T009, T011)
- [X] T013 Extend both records: `internal/collector/admin/audit.go` with `data-model.md` `AuditRecord.actor` and its new actions, and `internal/accesslog/accesslog.go` with `AccessRecord.who`, `AccessRecord.client` and `AccessRecord.object`, also for refused sign-ins; test in their `_test.go` that records of 007 verify, that no secret can be written, and that a name typed for an account that does not exist is left out (FR-012, R-10) (depends on T011)

**Checkpoint**: a user made by a test signs in through the session store, is decided and recorded; every existing suite passes.

---

## Phase 3: User Story 1 – First administrator and local accounts (Priority: P1) 🎯 MVP

**Goal**: One command, a password of their own, a second factor, and accounts for the team.

**Independent Test**: New installation and one upgraded from tokens only: create the first administrator, sign in, enroll, create an account and sign in with it.

### Tests (write first, see them fail)

- [X] T014 [P] [US1] Password tests in `internal/accounts/password_test.go`: argon2id with its parameters written; hashed again when they grow; 11 and 12 characters, common ones, the own name, repeated sequences; two at a time, 100 waiting, 5 s; the same work for an account that does not exist, is disabled or is of a provider (FR-001, FR-005; SC-008, R-03)
- [X] T015 [P] [US1] Second factor tests in `internal/accounts/totp_test.go`: vectors of RFC 6238; previous and next period; a code never twice; 10 recovery codes, each once; the QR reads as the key (FR-002, R-04)
- [X] T016 [P] [US1] Waiting tests with the fake clock in `internal/accounts/lock_test.go`: five free attempts, 1, 2, 4 minutes up to the maximum; names that do not exist wait too; 10,000 invented names do not end the wait of an account; wrong codes count; open sessions go on; another person behind the address signs in (FR-005, R-06)
- [X] T017 [P] [US1] Command tests in `internal/cli/collector_user_test.go`: every command of [contracts/configuration.md](./contracts/configuration.md#commands) for users; the one-time password is printed once and is in no log, record or file; without the socket's rights it is refused; the record that cannot be written stops the command (FR-006, FR-012)
- [X] T018 [P] [US1] Rules of giving in `internal/accounts/rules_test.go`: every permission without those it needs; the last administrator by each way (disable, delete, limit, role removed, role changed, setup incomplete, new password or second factor removed by somebody else), and `recover` allowed; permissions one does not have; built-in roles not changed (FR-007, FR-008, FR-019)
- [X] T019 [P] [US1] Tests of signing in with a token in `internal/accounts/tokensignin_test.go`: the three states; the change when the first administrator is ready, once, with its record; full sessions end and monitoring ones go on; the API unchanged; restore without accounts (FR-016, R-14, D24)

### Implementation

- [X] T020 [P] [US1] Implement passwords, their bound and the embedded list in `internal/accounts/password.go` and `internal/accounts/common.txt.gz`, with the source and license of the list in `internal/accounts/doc.go`; `data-model.md` `User.password`, `User.must_change`, `User.password_until` (FR-001) (depends on T010, T014)
- [X] T021 [P] [US1] Implement the second factor, recovery codes and the QR as SVG in `internal/accounts/{totp,qr}.go`, with `data-model.md` `User.totp`, `User.recovery` (FR-002) (depends on T010, T015)
- [X] T022 [US1] Implement sign-in with its steps and waits in `internal/accounts/{signin,lock}.go`, with one answer for every refusal (FR-002, FR-004, FR-005, R-05, R-06) (depends on T012, T013, T016, T020, T021)
- [X] T023 [US1] Implement the rules of giving in `internal/accounts/rules.go` and use them in every change (FR-007, FR-008, FR-019) (depends on T010, T018)
- [X] T024 [US1] Add the commands `user create-admin`, `recover`, `unlock`, `list`, `disable` and `enable` to `internal/cli/collector_user.go` and `internal/collector/admin/users.go`, each with its record first (FR-006, FR-012, FR-019, FR-029) (depends on T017, T022, T023)
- [X] T025 [US1] Write the sign-in pages of [contracts/pages.md](./contracts/pages.md) in `internal/ui/{signin,setup}.go`: name and password, "Use a token" apart, the command when there are no users, code, password, enrollment, recovery codes once; without scripts, and with password managers (FR-002, FR-004, FR-005, FR-006) (depends on T022)
- [X] T026 [US1] Write "my account" in `internal/ui/account.go` and `GET /me`, `/me/sessions` in `internal/api/me.go`: password, second factor, own sessions (FR-002, FR-004, FR-027) (depends on T025)
- [X] T027 [US1] Write the list and page of users with creation, roles, new password, removal of the second factor, unlock and end of sessions in `internal/ui/users.go`, and the endpoints of [contracts/rest-api.md](./contracts/rest-api.md#users) in `internal/api/users.go`, `routes.go` and `openapi.json` (FR-006, FR-012, FR-026, FR-027) (depends on T024, T026)
- [X] T028 [US1] Implement who signs in with a token in `internal/accounts/tokensignin.go`, with `data-model.md` `TokenSignIn.state`, `internal/ui/signin.go` and the command `sign-in tokens` in `internal/cli/collector_sign_in.go`, with AZ-1712 and its explanation (FR-016) (depends on T025, T019)
- [X] T029 [US1] Sign-in abuse tests in `internal/ui/security/signin_test.go`: answers and times that reveal an account or factor, reused code, session secret from before the sign-in, `setup` used elsewhere, 1,000 attempts, another site, password typed as a name (FR-001, FR-002, FR-004, FR-005) (depends on T027)
- [X] T030 [US1] Browser tests in `internal/ui/e2e/accounts_test.go`: from the command to the live panel with an enrolled account in both languages and themes, keyboard only, without scripts, accessibility; recovery; from the first administrator on, a token opens only the monitoring screen and the API goes on (FR-002, FR-006, FR-016; SC-005) (depends on T027, T028)
- [X] T031 [US1] Integration test in `internal/collector/integration_accounts_test.go`: signing in, users and commands with the database down, in server and standalone; backup and restore on the same and on a new host, with disabled and deleted accounts; 50 sign-ins at once while calls arrive (FR-015, FR-026, FR-027; SC-008) (depends on T027)
- [X] T032 [P] [US1] Write `docs/{en,es}/administration/users-and-roles.md` (accounts, second factor), `docs/{en,es}/security/account-recovery.md` and the first administrator in `docs/{en,es}/installation/standalone.md` (FR-002, FR-006) (depends on T027)

**Checkpoint**: MVP. People sign in with their own account, tokens open only the monitoring screen, and the API works as before. Scenario 5 of the story, deleting an account, is completed in phase 4.

---

## Phase 4: User Story 2 – Roles with precise permissions (Priority: P1)

**Goal**: Roles are cloned, changed and given; what is withdrawn ends at once.

**Independent Test**: For each permission, every screen, endpoint, stream and action with it and without it.

### Tests (write first, see them fail)

- [X] T033 [P] [US2] Access matrix with one identity for each permission in `internal/api/matrix_test.go` and `internal/ui/access_test.go`, made from the tables: a row without its expected answer fails the build (FR-007, FR-027; SC-001, R-17)
- [X] T034 [P] [US2] Media key tests in `internal/calldetail/keys_test.go`: `a=crypto` with several keys and parameters, `k=`, folded lines, other case, SDP inside multipart; the rest of the text byte by byte the same; stored bytes unchanged; `FuzzHideKeys` never leaves a key (FR-010, R-15)

### Implementation

- [X] T035 [US2] Write the roles in `internal/ui/roles.go` and `internal/api/roles.go`: permissions with what each allows, who has the role, clone, second factor, version (FR-002, FR-008, FR-027) (depends on T027, T023)
- [X] T036 [US2] Hide media keys in `internal/calldetail/keys.go` for raw SIP, messages of live calls, comparison, whole call and deep search, with `keys_hidden` in the API and its mark on screen (FR-010, R-15) (depends on T011, T034)
- [X] T037 [US2] Disable, enable and delete accounts, with what is lost and what stays, shared searches passed on and tokens revoked, in `internal/accounts/leave.go`, `internal/search/saved/saved.go`, `internal/ui/users.go` and `internal/api/users.go`; tests in `internal/accounts/leave_test.go`, with the same name used again (FR-026, FR-029, R-16) (depends on T027, T023)
- [X] T038 [US2] Share saved searches with roles in `internal/search/saved/saved.go`, `internal/api/saved.go` and `internal/ui/saved.go`; those shared before stay so; `data-model.md` `SavedSearch.roles` (FR-023) (depends on T035)
- [X] T039 [US2] Test in `internal/collector/integration_accounts_test.go` that a permission, role or account withdrawn with a live panel and a deep search open is refused on the next request and ends both within 5 s (FR-026; SC-007) (depends on T035, T037)
- [X] T040 [US2] Browser tests in `internal/ui/e2e/roles_test.go`: the four scenarios of the story, two administrators at once, disable before delete, neutral colors (FR-008, FR-019, FR-029) (depends on T035, T036, T037)
- [X] T041 [P] [US2] Write the reference of permissions, roles and "when somebody leaves" in `docs/{en,es}/administration/users-and-roles.md`, and hidden keys in `docs/{en,es}/user-guide/call-detail.md` (FR-007, FR-010, FR-029) (depends on T037)

**Checkpoint**: the team works with roles; the matrix covers everything that exists.

---

## Phase 5: Review of the Look

- [X] T042 Take screenshots of sign-in, enrollment, my account, users, one user and roles with `tools/screenshots`, light and dark, en and es, into `docs/{en,es}/images/` (depends on T040)
- [X] T043 Review by the maintainer of those screenshots; corrections before the next screens (depends on T042)

---

## Phase 6: User Story 3 – Keep customers apart: limits and tenants (Priority: P1)

**Goal**: A limited person finds only their calls, by any path.

**Independent Test**: Traffic of two tenants, of both and of none; every path that returns data asked as a person of A, looking for anything of B.

### Tests (write first, see them fail)

- [X] T044 [P] [US3] Limit tests in `internal/access/scope_test.go`: tenants, trunks and nodes add up; two limits side by side must both allow; no limit; zero value; a name that no longer exists widens nothing (FR-009, R-07)
- [X] T045 [P] [US3] Tenant tests in `internal/definitions/tenants_test.go`: every field and limit of `Tenant`; a trunk or node in two; a trunk that does not exist or is removed; `since`; the permission of the section; `definitions.json` of 007 read unchanged (FR-014, R-08)
- [X] T046 [P] [US3] Tests of the tenant of a call in `internal/collector/assembly/tenant_test.go`: by incoming trunk, outgoing, both, the same twice, node when there is no trunk; several destinations tried; a definition changed during the call (FR-014, FR-020)
- [X] T047 [P] [US3] Storage tests in `internal/storage/contracttest/{scope,search}.go`, run by SQLite and PostgreSQL: migration of new and existing databases, days of before without value; each kind of limit in search, one call, findings, links and transactions; `trunk:` and `tenant:` with the name of another tenant find nothing, also inside NOT and OR (FR-009, FR-014, FR-020)
- [X] T048 [P] [US3] Isolation suite in `internal/securitytest/isolation_test.go` with data in `internal/testkit/tenants/`: every value of B has a mark; every row of the tables of API and pages asked as A, with streams, errors, headers, suggestions and exports; the mark never appears, and a row that is not covered fails (FR-009, FR-020, FR-023; SC-002, R-17)

### Implementation

- [X] T049 [US3] Change `internal/access/scope.go` to three lists, `Places` and two limits side by side, with `data-model.md` `Limits.tenants`, `Limits.trunks`, `Limits.nodes`, and adapt every user of `Allows`, `AllowsNode` and `List` in `internal/{api,search,storage,collector,quality,ui}`; what a trunk or tenant limit does not reach yet answers nothing (FR-009, R-07) (depends on T043, T044)
- [X] T050 [P] [US3] Add the section `tenants` to `internal/definitions/{document,validate,effective,diff}.go`, with `data-model.md` `Tenant.name`, `Tenant.label`, `Tenant.trunks`, `Tenant.nodes`, `Tenant.since`, and the permission `users.manage` for it (FR-014, R-08) (depends on T045)
- [X] T051 [US3] Write the migrations `internal/storage/postgres/migrations/0005_tenants.sql` and `internal/storage/sqlite/migrations/calls/0003_tenants.sql` with `data-model.md` `Call.tenant`, `Call.tenant_out` and its index, and carry both through `internal/collector/writeq/`, `internal/storage/{rows,archive,backup}/`; the columns of the statistics of T062 go in the same PostgreSQL migration (FR-014, FR-020) (depends on T047)
- [X] T052 [US3] Give each call its tenants at close and in the live index in `internal/collector/assembly/trunk.go` and `internal/collector/live/{index,hub}.go`; a call that leaves a tenant ends for its people (FR-009, FR-014, FR-020, R-08) (depends on T046, T049, T050, T051)
- [X] T053 [US3] Apply the limits in `internal/query/sqlgen/{sqlgen,columns}.go`, `internal/query/eval.go`, both engines, deep search, findings, links and groups; names of others neither match nor appear (`hidden`) (FR-009, FR-020) (depends on T049, T051)
- [X] T054 [US3] Answer `data_since`, `trunk_hidden`, `tenant_hidden` and lists, suggestions and nodes within the limit in `internal/api/{calls,live,trunks,nodes,meta}.go`, with `GET /tenants` in `internal/api/tenants.go`; adapt search, detail, live and trunks in `internal/ui/` (FR-009, FR-014, FR-020) (depends on T052, T053)
- [X] T055 [US3] Write the page of tenants with preview and the calls without a tenant in `internal/ui/tenants.go`, and the limits of a person in `internal/ui/users.go`, with the sentences of [contracts/pages.md](./contracts/pages.md#rules); permissions that cannot have a limit give AZ-1707 (FR-009, FR-014, FR-020, FR-022) (depends on T054)
- [X] T056 [US3] Limit who gets a shared search, so that one of a limited person reaches only those whose limits contain theirs, in `internal/search/saved/saved.go` (FR-023) (depends on T038, T049)
- [X] T057 [US3] Browser tests in `internal/ui/e2e/tenants_test.go`: the seven scenarios of the story with two people side by side, a limit changed with the panel open, and an installation without tenants that does not mention them (FR-009, FR-014, FR-020, FR-022; SC-007) (depends on T055)
- [X] T058 [P] [US3] Write `docs/{en,es}/administration/tenants.md` with an example of two customers, what a limit by node does not do and what shared calls show; correct `calls-legs-hops.md`, `search.md` and the reference of fields (FR-009, FR-014, FR-020) (depends on T055)

**Checkpoint**: calls of customers are kept apart. Views of totals still answer nothing to a person with a limit by tenant or trunk.

---

## Phase 7: User Story 3 – Statistics by tenant (Priority: P1)

**Goal**: Totals, rates and rules of each tenant.

**Independent Test**: The totals of each tenant equal those counted from its calls one by one.

### Tests (write first, see them fail)

- [X] T059 [P] [US3] Statistics tests in `internal/quality/tenant_test.go`: combinations of a call with none, one and two tenants; late corrections; most calls at once; a trunk that changed hands; over the limit of combinations; completed after a stop; recomputed days (FR-021, R-09)
- [X] T060 [P] [US3] Tests of the counts per minute in `internal/collector/aggregate/tenant_test.go` and `internal/storage/contracttest/{sums,quality}.go`: each call once whatever the mix of limits; rows of before; over the limit of combinations, and what a limited person is told; both engines (FR-009, FR-021)
- [X] T061 [P] [US3] Override tests in `internal/definitions/effective_test.go`: tenant after the installation and before node and trunk; a call with two tenants; origin of each value (FR-021)

### Implementation

- [X] T062 [US3] Keep statistics by tenant in `internal/quality/{collect,concurrency,complete}.go`, `internal/collector/aggregate/aggregate.go`, `internal/collector/writeq/records.go` and both engines, with `data-model.md` `MinuteAggregate.tenants`, `MinuteAggregate.trunks`, `Quality.tenant` and the SQLite migrations in `aggregates/` and `quality/` (FR-021, R-09) (depends on T051, T052, T059, T060)
- [X] T063 [US3] Read them by limit in `internal/quality/{view,history,weeks}.go`, `internal/api/{quality,concurrency,aggregates}.go` and `internal/ui/panel/`, with `by=tenant` and `counted_twice` said under the number; traffic outside calls only by node, and the screen says it (FR-009, FR-021) (depends on T053, T062)
- [X] T064 [US3] Accept overrides by tenant in `internal/definitions/effective.go`, `internal/analysis/` and `internal/ui/rules.go` (FR-021) (depends on T050, T061)
- [X] T065 [US3] Compare in `internal/collector/integration_tenants_test.go` the totals of each tenant with those of its calls, in both engines and modes, with a restart in between; extend the isolation suite of T048 to totals (FR-009, FR-021; SC-002) (depends on T063, T064)
- [X] T066 [P] [US3] Write statistics by tenant and overrides in `docs/{en,es}/administration/{tenants,analysis-rules}.md` and `docs/{en,es}/concepts/aggregates.md` (FR-021) (depends on T064)

**Checkpoint**: one installation serves several customers.

---

## Phase 8: User Story 6 – See who did what (Priority: P1)

**Goal**: Both records in one list, with filters and export.

**Independent Test**: Do every recorded action and find each one by person, action, object and time; alter a record and see it detected.

### Tests (write first, see them fail)

- [X] T067 [P] [US6] Reader tests in `internal/audit/read_test.go`: both records in order of time; each filter; files of the range only; cursor over a file that grows or is deleted; 10 s and `partial`; lines of 007; a damaged line does not stop the rest; `FuzzCursor` (FR-025, R-10)
- [X] T068 [P] [US6] Retention tests in `internal/collector/admin/audit_test.go`: files by month and size; deleted by age and by size with the period, the reason and the last hash; the chain verifies from the first one left; the oldest ones deleted by hand are found when the hash does not match; a command and the collector writing at once (FR-013, R-10)
- [X] T069 [P] [US6] Alteration tests in `internal/audit/verify_test.go`: a byte changed, a line removed, added, moved, a file missing, in both records; all of them found, and shown (FR-013; SC-003)
- [X] T070 [P] [US6] Syslog tests in `internal/audit/syslog_test.go`: RFC 5424 over UDP, TCP and TLS; a server that is slow, down or closes; nothing waits; 10,000 records and the count of those dropped; no line inside a line (FR-013)

### Implementation

- [X] T071 [US6] Divide and delete the files of the administrative record in `internal/collector/admin/audit.go`, by `storage.retention.audit` and `audit.max_bytes`, with event AZ-1722 (FR-013) (depends on T013, T068)
- [X] T072 [US6] Read, filter, verify daily and export both records in `internal/audit/{read,verify,export}.go`, with CSV safe for spreadsheets and event AZ-1721 (FR-013, FR-025) (depends on T067, T069, T071)
- [X] T073 [P] [US6] Forward to syslog in `internal/audit/syslog.go`, with event AZ-1723 (FR-013) (depends on T004, T070)
- [X] T074 [US6] Add `GET /audit` and `/audit/export` to `internal/api/audit.go`, `routes.go` and `openapi.json`, and `audit verify` to `internal/cli/collector_audit.go` (FR-012, FR-025, FR-027) (depends on T072)
- [X] T075 [US6] Write the viewer in `internal/ui/audit.go`: filters, list, record in full with a link to its call, state of the chain, export; from a call, "Who opened it" for those with the permission (FR-025; SC-009) (depends on T074)
- [X] T076 [US6] Test in `internal/collector/integration_audit_test.go` that every action of FR-012 and of 002 to 007 leaves exactly one record by UI, API and command, and that none takes place when it cannot be written; the list of actions is compared with the code (FR-012, FR-013; SC-003) (depends on T037, T055, T074)
- [X] T077 [US6] Browser tests in `internal/ui/e2e/audit_test.go`: the three scenarios, "who opened this call", old records, hostile texts in every field (FR-012, FR-025) (depends on T075)
- [X] T078 [P] [US6] Rewrite `docs/{en,es}/security/audit-log.md`: viewer, export, retention, syslog, verification; new keys in `docs/{en,es}/installation/collector-configuration.md` (FR-012, FR-013, FR-025) (depends on T075)

**Checkpoint**: the P1 scope is complete.

---

## Phase 9: User Story 5 – Tokens with an owner (Priority: P2)

**Goal**: People create their own tokens; those that exist get an owner.

**Independent Test**: Create, use, renew and revoke from UI and API; upgrade with tokens and see no difference in the API; disable an owner.

### Tests (write first, see them fail)

- [X] T079 [P] [US5] Token tests in `internal/access/owner_test.go`: permissions and limits of both at each request; owner disabled, deleted, changed, back; new limits by tenant and trunk; more than the owner has; 20 by person; `/me` with a token only reads (AZ-1716); owner of a provider whose groups were not confirmed for 30 days, and back; existing ones without an owner unchanged (FR-011, FR-017, FR-019, FR-024)

### Implementation

- [X] T080 [US5] Add owner and limits to `internal/access/tokens.go` and to the commands of `internal/cli/collector_api_token.go`, with `data-model.md` `Token.owner`, `Token.tenants`, `Token.trunks`, and the stop by `User.groups_checked_at` (FR-011, FR-017, FR-024) (depends on T049, T079)
- [X] T081 [US5] Pass saved searches and preferences to the new owner in `internal/search/saved/saved.go` and `internal/session/preferences.go`; repeated names get a number (FR-011, FR-024) (depends on T080)
- [X] T082 [US5] Add the endpoints of [contracts/rest-api.md](./contracts/rest-api.md#tokens) to `internal/api/tokens.go`, `routes.go` and `openapi.json` (FR-011, FR-016, FR-024, FR-027) (depends on T081, T028)
- [X] T083 [US5] Write own tokens in `internal/ui/account.go` and all of them in `internal/ui/tokens.go`, those without an owner first (FR-011, FR-016, FR-024) (depends on T082)
- [X] T084 [US5] Browser tests in `internal/ui/e2e/tokens_test.go`: the four scenarios, the secret once, the wall display after the first administrator, the notice of 14 days (FR-011, FR-016, FR-024; SC-006) (depends on T083)
- [X] T085 [P] [US5] Rewrite the tokens and add "Move a team from tokens to accounts" in `docs/{en,es}/administration/sso-and-tokens.md`, `integrations/api-guide.md` and `operations/upgrade.md`, with media keys (FR-011, FR-016, FR-024) (depends on T083)

**Checkpoint**: nobody needs the server to give a program access.

---

## Phase 10: User Story 4 – Sign in with the account of the organization (Priority: P2)

**Goal**: OIDC and LDAP, with groups that give roles and limits.

**Independent Test**: A test provider of each kind: groups that match, do not match and change; no answer; hostile answers.

### Tests (write first, see them fail)

- [X] T086 [P] [US4] Test provider of OIDC in `internal/testkit/oidc/` and tests in `internal/sso/oidc/oidc_test.go`: PKCE, `state`, `nonce`; wrong issuer, audience, signature, algorithm `none`, expired, changed keys; used twice; another browser; groups missing, too many, of another type; refresh; `FuzzGroups` (FR-003, FR-017, R-11)
- [X] T087 [P] [US4] Test directory in `internal/testkit/ldap/` and tests in `internal/sso/ldap/ldap_test.go`: `ldaps` and StartTLS, unknown certificate; empty password never sent; filter escaped; none and two results; `member_of`, `search`, nested; both identifiers; slow, huge and cut answers; `FuzzEntry` (FR-003, FR-017, R-12)
- [X] T088 [P] [US4] Mapping tests in `internal/accounts/mapping_test.go`: every field and limit of `Mapping`; none, one and several groups; one without limits; an administrator by group does not count as the last local one; same name as a local account; roles taken away; tokens of a withdrawn person end, also without a session (FR-003, FR-017, FR-019)

### Implementation

- [X] T089 [P] [US4] Implement OIDC in `internal/sso/oidc/oidc.go`, with its bounds and `sso.public_url` (FR-003, FR-018, R-11) (depends on T004, T086)
- [X] T090 [P] [US4] Implement LDAP in `internal/sso/ldap/ldap.go`, with its bounds (FR-003, FR-018, R-12) (depends on T004, T087)
- [X] T091 [US4] Implement mappings, creation at the first sign-in and the check during the session in `internal/accounts/{mapping,provider}.go`, with `data-model.md` `Mapping.id`, `Mapping.provider`, `Mapping.group`, `Mapping.roles`, `Mapping.limits`, `Mapping.version`; the hourly check of LDAP also for owners of tokens; the state of each provider and event AZ-1720 in `internal/collector/sso.go` (FR-003, FR-017, FR-018) (depends on T088, T089, T090)
- [X] T092 [US4] Add the providers to the sign-in page, `/sso/{name}` and its callback in `internal/ui/sso.go`, with the cookie and the page that goes on of R-11 (FR-003, FR-005, FR-018) (depends on T025, T091)
- [X] T093 [US4] Write mappings, state, test by name (LDAP) and trial sign-in (OIDC), which creates neither account nor session, in `internal/ui/ssosettings.go` and `internal/api/sso.go`, `routes.go`, `openapi.json` (FR-017, FR-018, FR-027) (depends on T091)
- [X] T094 [US4] Integration and browser tests in `internal/collector/integration_sso_test.go` and `internal/ui/e2e/sso_test.go`: the four scenarios with both kinds; the provider stops; the session ends at the next check and at `sso.session_max`; no secret in logs, records, metrics or bundle (FR-003, FR-012, FR-017, FR-018, FR-028) (depends on T092, T093)
- [X] T095 [US4] Write `tools/sso-lab/main.go`, which starts a real provider and a real directory in containers with a label, prints the configuration and removes them; run section 8 of [quickstart.md](./quickstart.md) and write the versions in [research.md](./research.md) (FR-003, R-17) (depends on T094)
- [X] T096 [P] [US4] Write SSO step by step with OIDC, LDAP and Active Directory in `docs/{en,es}/administration/sso-and-tokens.md`, and what goes out through the firewall in `docs/{en,es}/security/firewall.md` (FR-003, FR-017, FR-018) (depends on T093)

**Checkpoint**: every story works on its own.

---

## Phase 11: Polish & Cross-Cutting Concerns

- [X] T097 [P] Benchmark profile `access` in `tools/bench/access.go` and `bench/profiles/access.yaml`, with budgets in `bench/budgets.yaml`: time of the decision with 2,000 users, 50 sign-ins at once, audit of 256 MiB, search limited to a tenant with 0.1 % and with 30 % of the calls and with none (FR-001, FR-009, FR-025; SC-004, SC-008)
- [X] T098 Add tenants to `internal/synth`, `bench/profiles/{search,quality,collector-sustain}.yaml`; run `access`, `search`, `quality`, `collector-sustain`, `collector-idle`, `ui-panels` and `storage-size` one at a time against their budgets, with the space of the statistics and the rows of the counts per minute by tenants and trunks (FR-009, FR-021, FR-026; SC-004, SC-008) (depends on T063, T097)
- [X] T099 Complete the access matrix and the isolation suite with every row of 008 in `internal/api/matrix_test.go`, `internal/ui/access_test.go`, `internal/securitytest/isolation_test.go` and the script corpus of `internal/ui/security/xss_test.go` (FR-007, FR-009, FR-027; SC-001, SC-002) (depends on T077, T084, T094)
- [X] T100 Test in `internal/collector/integration_sso_test.go` that no name, group, password, code, secret or hash reaches logs, metrics or the diagnostic bundle, and that the warning of the backup names the new secrets (FR-018, FR-027, FR-028) (depends on T094)
- [X] T101 [P] Update `docs/{en,es}/reference/` with `tools/docgen`, `docs/speckit/terminology.md`, and `security/{threat-model,hardening}.md`, `operations/{backup-and-restore,monitoring,capacity,collector-limits,collector-troubleshooting}.md` (FR-013, FR-026, FR-027, FR-028) (depends on T096)
- [X] T102 Take the final screenshots with `tools/screenshots`; run every check, suite and fuzz target; walk through [quickstart.md](./quickstart.md) (depends on T066, T078, T085, T095, T098, T099, T100, T101)
- [X] T103 Review by the maintainer of the screenshots of T102 (depends on T102)
- [X] T104 Write the state of the success criteria in `specs/008-users-access-audit/tasks.md`, with what stays open; mark what 008 closes in `specs/012-quality-docs-testing/tasks.md` T091; update the status in `README.md` and `README.es.md` (depends on T102)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (1)** has no dependencies. **Foundational (2)** needs it and blocks every story.
- **US1 (3)** needs phase 2. **US2 (4)** needs the page of users of US1. **Review (5)** needs phase 4.
- **US3, limits (6)** needs phases 4 and 5. **US3, statistics (7)** needs phase 6; both are released together.
- **US6 (8)** needs phase 2; T076 also needs the actions of phases 4 and 6.
- **US5 (9)** needs phase 3 and the limits of T049. What signing in with a token opens is already in phase 3.
- **US4 (10)** needs phase 3, and the limits of T049 for mappings that have them.
- **Polish (11)** needs all stories. T097 can start after phase 6.

### Within Each User Story

- Tests are written first and fail before the implementation. Those of a browser come after the page.
- Functions without network or HTML first, then the collector, API, page and guide.
- Touched by several tasks, one after another: `internal/access/{decide,scope,tokens}.go`, `internal/accounts/store.go`, `internal/collector/run.go`, `internal/search/saved/saved.go`, `internal/api/routes.go`, `openapi.json`, `internal/ui/{table,signin,users,account}.go`, `app.css`, and `internal/i18n/catalog/{en,es}.yaml`.

### Parallel Opportunities

- Setup: T001, T002, T003 and T005. Foundational tests T006 to T009.
- US1 tests T014 to T017, T018 and T019, then T020 beside T021 and T023. US2 tests T033 and T034.
- US3 tests T044 to T048, then T050 beside T049; T059 to T061.
- US6 tests T067 to T070, then T073 beside T072. US4 tests T086 to T088, then T089 beside T090.
- US6 (T067 to T075) does not need US3: they can go side by side. Benchmarks run one at a time.

## Parallel Example: User Story 1

```text
Task: "Password tests in internal/accounts/password_test.go"
Task: "Second factor tests in internal/accounts/totp_test.go"
Task: "Waiting tests in internal/accounts/lock_test.go"
Task: "Command tests in internal/cli/collector_user_test.go"

Then:
Task: "Passwords in internal/accounts/password.go"
Task: "Second factor in internal/accounts/{totp,qr}.go"
```

## Implementation Strategy

### MVP First

1. Phases 1 and 2: users are identities.
2. US1: the first administrator and accounts for the team.
3. US2 and the review of the look.

### Incremental Delivery

1. US3 in its two parts: several customers on one installation.
2. US6: who did what. The P1 scope is complete.
3. US5: tokens with an owner.
4. US4: SSO.
5. Polish.

## Notes

- [P] tasks touch different files and do not depend on incomplete tasks.
- Commit after each phase; the maintainer commits.
- If a task shows that the spec or a contract is wrong, the document is corrected first, then the code.
- T043 and T103 wait for a person. No golden case needs a review. T095 needs Docker and downloads public images.
- Images and tests contain only fictitious data.

### State of the success criteria (2026-12-28)

Measured on the development machine, a virtual machine of 8 cores; the profiles are in `docs/en/testing/benchmarks.md`.

| Criterion | State |
|---|---|
| SC-001 | Met: every row of the tables of the API and the pages is asked with each permission present and absent, and by who is limited, signing in or on a monitoring screen |
| SC-002 | Met: the isolation suite finds no data of another tenant in the API, the pages and the live streams |
| SC-003 | Met: every action leaves one record, and every alteration made in the tests is found |
| SC-004 | Met: 0.2 ms on average for a whole small request with 2,000 accounts. Searches limited to a tenant: p95 17 ms with PostgreSQL (2.4 million calls) and 7 ms with SQLite, also for a tenant without calls. **Open**: the reference hardware |
| SC-005 | Met in the browser test of a new installation. **Open**: the time of a person who has never used Aztarn |
| SC-006 | Met: a state directory of the previous version gives the same answers, media keys apart |
| SC-007 | Met: the next request is refused, and live streams and deep searches end within 5 seconds |
| SC-008 | Met: 3 rounds of 50 sign-ins at more than 5,000 calls in progress and 50 new ones per second, nothing dropped, 816 MiB at most against 470 MiB without them; 16 MiB idle |
| SC-009 | Met in the browser test. **Open**: the time of an administrator who has never used the viewer |

Statistics: with 20 tenants they take 3.4 % (PostgreSQL) and 2.4 % (SQLite) of the space of the calls, beside the 4.2 % and 3.0 % of 006. Each part is within 5 %, and the total is not (research R-09). The first look at 30 days of concurrent calls of 50 trunks, with nothing in memory, can exceed the time of a search in SQLite; the next one takes 1.5 s.

Single sign-on was checked with a real provider and a real directory by `tools/sso-lab`. **Open**: other products, and Safari for the pages.

What the tests and the measurements found, corrected in the documents first where they said something else, and then in the code:

- `aztarn collector statistics recompute` and `sign-in tokens` lost some of their options on the way to the collector.
- `aztarn backup --with-secrets` left out the secret files of lists by name: those of the single sign-on providers, and those of the platforms of 007.
- To open a call without reading its SIP left no record. It is `call.open` now, once an hour for each person and call (FR-012).
- The newest record of the audit and of the access record could be changed, and the end of a file cut while the collector was stopped, without the check finding it. Each directory has a file `end` now (research R-10).
- The audit viewer showed names of groups with `<`, `>` or `&` in an escaped form.
