# Implementation Plan: Users, Access Control and Audit

**Branch**: `008-users-access-audit` | **Date**: 2026-12-28 | **Spec**: [spec.md](./spec.md)

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

People get accounts, roles and limits, customers are kept apart, and an administrator sees who did what.

- **Nothing is built twice.** A user is another identity in the decision of 004, in the sessions of 005. The audit is the two records that exist, now with a screen.
- **It works without the database**: accounts are in the state directory, beside the tokens.
- **A limit cannot be forgotten**: every reading function requires it, and its type changes, so what is not adapted does not compile.
- **Tenants are definitions**, like the trunks they are made of. A call has up to two, and statistics are kept for each one.
- **One command to begin**, no configuration.

Decisions are in [research.md](./research.md) (R-01 to R-17).

## Technical Context

**Language/Version**: Go 1.27 (`CGO_ENABLED=0`); plain JavaScript modules and CSS of 005.

**Primary Dependencies**: New: `golang.org/x/crypto` (argon2id), `golang.org/x/oauth2` and `coreos/go-oidc/v3`, `go-ldap/ldap/v3`, `rsc.io/qr`. Licenses reviewed (R-13).

**Storage**: Files `accounts.json` and `account-use.json`; additive fields in tokens and sessions; section `tenants` in `definitions.json`. One migration by engine: `tenant_out` in calls, `tenant` in the statistics of 006, `tenants` and `trunks` in the counts per minute. Stored days are not rewritten.

**Testing**: Matrix and isolation suites made from the tables of API and pages; test servers of OIDC and LDAP; state directory of the previous version as test data; `integration`, `storage`, `e2e` and `security` for each part; four fuzz targets; benchmark profile `access`.

**Target Platform**: Linux amd64 and arm64, server and standalone.

**Project Type**: Part of the single binary: packages of the collector, and screens.

**Performance Goals**: Under 5 ms on average for the access decision; a search limited to a tenant under 500 ms at p95; a change of rights ends live streams within 5 s.

**Constraints**: At most 38 MiB for password checks. No drops at the sustained load with 50 sign-ins at once. The database is not needed to sign in.

**Scale/Scope**: 2,000 users, 100 roles, 200 tenants, 8 providers; 12 permissions; 14 pages in two languages and two themes.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | The stored message does not change; a hidden key is shown as hidden (R-15). Totals that can count twice say so (R-09). | Pass |
| II | Edge Processing / Minimal Footprint | The agent does not change. | Pass |
| III | Bounded Everything | Every list, wait, request and record has a limit ([data-model.md](./data-model.md#bounds)). | Pass |
| IV | Secure by Design | One decision on the server. The records are append-only and chained. New outgoing connections go only to the providers and the syslog that the operator configures. | Pass |
| V | Write Once, Read Cheap | A tenant is written with the call, at close. Statistics by tenant are additional rows, not queries over calls. | Pass |
| VI | Test-First with Golden Captures | No new golden case: how calls are read does not change. The suites of R-17 come before the code. | Pass |
| VII | One Language, One Binary | Go only; the QR is drawn on the server. | Pass |
| VIII | English First, Localized Always | Permissions, reasons and pages by key, in en and es. | Pass |
| IX | Configurable with Safe Defaults | Local accounts need no setting. Addresses and secrets in the file; accounts, roles, tenants, tokens and mappings are changed in the UI and the API, by the exception of 1.0.7 (D25), with one home. | Pass |
| X | Documentation Is Part of Done | Each part ends with its pages in en and es. | Pass |
| XI | Simplicity and Deferred Options | No table of audit, no administrators by tenant, no mail, no SAML. | Pass |
| XII | Neutral and Independent | Licenses in R-13, all accepted. Public images only in `tools/sso-lab`, never in `make test` nor shipped. | Pass |
| XIII | Observable Itself | Sign-ins, providers and records as metrics and events, without names. | Pass |
| XIV | Measure, Explain, Never Decide | Nothing acts on calls or on the network. Waits only protect the sign-in of Aztarn. | Pass |
| XV | Professional Vocabulary | "Tenant", "limit", "administrative record", "access record". | Pass |

**Gate result (pre-research)**: PASS, after the constitution PATCH 1.0.7: Principle IX did not name accounts, roles, tenants and mappings among what is changed in the interface.

**Gate result (post-design)**: PASS. Notes under Complexity Tracking.

## Project Structure

### Documentation (this feature)

```text
specs/008-users-access-audit/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-17
├── data-model.md        # Phase 1: accounts, tenants, records, bounds
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── permissions.md        # permissions, roles, what a limit reaches
│   ├── rest-api.md           # endpoints and errors AZ-17xx
│   ├── pages.md              # screens
│   └── configuration.md      # keys, commands, metrics, backup
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
internal/
├── access/                      # kind user, limits, owner of a token, rules "any user"
├── accounts/ (new)              # users, roles, mappings, passwords, second factor, waits; no network, no HTML
├── sso/ (new)                   # oidc/, ldap/: who the person is and their groups
├── audit/ (new)                 # reading both records, export, syslog
├── accesslog/, session/         # additive
├── definitions/                 # section tenants, overrides by tenant
├── collector/
│   ├── admin/                   # commands, retention of the record
│   ├── assembly/, live/, writeq/  # tenants of a call
│   └── aggregate/, config/
├── quality/, storage/, query/, search/   # limits, statistics by tenant, migration
├── api/, ui/, cli/
└── testkit/                     # providers of test, isolation data
tools/bench/, tools/sso-lab/
docs/{en,es}/
├── administration/users-and-roles.md, tenants.md (new), sso-and-tokens.md
├── security/audit-log.md, threat-model.md, account-recovery.md (new)
├── installation/standalone.md, collector-configuration.md
└── operations/backup-and-restore.md, monitoring.md, upgrade.md
```

**Structure Decision**: `accounts` does not know how somebody proved who they are, and `sso` does not know what they may do. Only `access` decides, so it is the one package to review for security.

## Delivery order

1. **Accounts**: file, passwords, first administrator and protection of the last one, sign-in, second factor, waits, own account, and what a token opens from then on (User Story 1).
2. **Roles** and administration of users; disable and delete; media keys (User Story 2).
3. **Stop for a review of the look** with real screenshots.
4. **Limits and tenants**: type of the limit, definitions, calls, live, search, isolation suite (User Story 3).
5. **Statistics by tenant**, overrides of rules.
6. **Audit**: retention of the administrative record, viewer, export, syslog (User Story 6).
7. **Tokens** with owner, from the screens (User Story 5).
8. **SSO**: OIDC, then LDAP, mappings (User Story 4).
9. Benchmarks, screenshots, documentation that was not written with its part.

Steps 4 and 5 are released together: between them, a person limited by tenant or trunk sees no totals.

## Changes to other specifications

- **Constitution** 1.0.7, Principle IX, and decision D25 (already changed).
- **This spec**: the assumption about the records; and, after the analysis, FR-010, FR-011, FR-017 to FR-019, FR-024, FR-027 and SC-006.
- **003** FR-005 (accounts and records of users in the state directory; already changed with this plan), `data-model.md` (`tenant_out`, statistics).
- **004** `contracts/rest-api.md`, `contracts/query-language.md` (`tenant`), `contracts/cli.md`, `data-model.md` (scope, access record).
- **002** `data-model.md` (administrative record and its retention; counts per minute), `contracts/live-events.md`.
- **005** `contracts/pages.md`, `data-model.md` (session `setup`).
- **006** `data-model.md` (section `tenants`, statistics, overrides).

The others are changed with the task that implements each one, before its code.

## Complexity Tracking

No constitution violations. Notes, recorded so the gates are honest:

| Item | Why | Simpler alternative rejected because |
|---|---|---|
| Statistics by tenant are additional rows | A customer's totals cannot come from everybody's rows, and the most calls at once cannot be added | Filtering by trunk: a trunk that changes hands shows the past of another customer |
| Limits by several trunks can count a call twice | Exact totals need rows for each mix of trunks | Accepted in the review of the plan; the screen says it |
| Five new direct dependencies | Signatures of identity, directory protocol | Our own: a mistake lets anybody in |
| Two limits kept side by side for a token and its owner | A tenant and a node cannot be compared | Calculating one: it would be wider or narrower than both |
| Search by tenant was measured with narrow rows in memory | The real rows and disk are in the benchmark | Step 9 measures it before the feature is accepted (SC-004) |
| Reference hardware, Safari, SC-005 and SC-009 with people are not verified yet | Not available here | They stay open, stated in the state of the success criteria |
