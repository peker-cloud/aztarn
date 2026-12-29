# Implementation Plan: Alerts and Integrations

**Branch**: `spec009-plan` | **Date**: 2026-12-29 | **Spec**: [spec.md](./spec.md)

## Summary

An engine inside the collector evaluates rules in memory every 15 seconds, over the calls that end, start and are in progress, and over the state of the collector. Rules are definitions (006). Active alerts, silences and history are files of the state directory, so they work without the database. Alertmanager, Zabbix and webhooks each have a queue of their own. The metrics gain calls by trunk, node and tenant, and the dashboards and the Zabbix template are generated from the same list.

Decisions: [research.md](./research.md). Data: [data-model.md](./data-model.md). Contracts: [rules](./contracts/rules.md), [notifications](./contracts/notifications.md), [metrics](./contracts/metrics.md), [API](./contracts/rest-api.md), [pages](./contracts/pages.md), [configuration](./contracts/configuration.md). Validation: [quickstart.md](./quickstart.md).

## Technical Context

**Language/Version**: Go 1.27 (`CGO_ENABLED=0`); plain JavaScript modules and CSS of 005.

**Primary Dependencies**: None new (R-18).

**Storage**: Section `alerts` in `definitions.json`; `alerts/state.json` and `alerts/history-*.jsonl`. No migration: the search by end uses a column that exists.

**Testing**: Simulated clock; receivers of test; matrix and isolation suites of 008 with the new paths; four fuzz targets; benchmark profile `alerts`; real tools in `tools/alerts-lab`, by hand.

**Target Platform**: Linux amd64 and arm64, server and standalone.

**Project Type**: Part of the single binary: packages of the collector, and screens.

**Performance Goals**: 100 rules × 200 trunks under 50 ms (prototype: 12 ms); metrics of 200 trunks and 50 nodes under 1 s; alert on screen and at the destination within duration + interval + 5 s.

**Constraints**: 64 MiB for the engine, 0 without rules; 16 MiB for the metrics of calls, which are always counted. No query during an evaluation. No drops at the sustained load.

**Scale/Scope**: 500 rules, 2,000 active alerts, 16 destinations, 25,000 series; 2 permissions; 8 pages in two languages and two themes.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | Values name their basis and number of calls; the preview says that it is approximate (R-01, R-16). | Pass |
| II | Edge Processing / Minimal Footprint | The agent does not change. | Pass |
| III | Bounded Everything | Rules, objects, memory, alerts, queues, history and series have limits and counters ([data-model.md](./data-model.md#bounds)). | Pass |
| IV | Secure by Design | Addresses and secrets only in the file; signed webhooks, no redirections; names in metrics only for the server itself or with a token; its limit is documented (R-13). | Pass |
| V | Write Once, Read Cheap | Evaluation reads no storage. Previous weeks come from the stored statistics, in the background. | Pass |
| VI | Test-First with Golden Captures | No new golden case: how calls are read does not change. The suites of R-19 come before the code. | Pass |
| VII | One Language, One Binary | Go only; dashboards and template embedded. | Pass |
| VIII | English First, Localized Always | Screens and notification texts by key, in en and es. | Pass |
| IX | Configurable with Safe Defaults | Works without configuration. Destinations in the file; rules and silences in the UI and the API, by the exception of 1.0.8 (D26), with one home. | Pass |
| X | Documentation Is Part of Done | Each part ends with its pages in en and es. | Pass |
| XI | Simplicity and Deferred Options | No email, no escalation, no table of history, no windows longer than one hour. | Pass |
| XII | Neutral and Independent | No new dependency. Images of the real tools only in `tools/alerts-lab`, never shipped. | Pass |
| XIII | Observable Itself | Evaluation, deliveries, queues and series as metrics and events. | Pass |
| XIV | Measure, Explain, Never Decide | Nothing is active after installation; an alert shows value, threshold and calls, and acts on nothing. | Pass |
| XV | Professional Vocabulary | "Alert", "silence", "destination", "end reason" added to the terminology. | Pass |

**Gate result (pre-research)**: PASS, after the constitution PATCH 1.0.8: Principle IX named alert rules as configurable but not among what is changed in the interface.

**Gate result (post-design)**: PASS. Notes under Complexity Tracking.

## Project Structure

### Documentation (this feature)

```text
specs/009-alerts-integrations/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-19
├── data-model.md        # Phase 1: rules, alerts, silences, bounds
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── rules.md              # types, templates, evaluation
│   ├── notifications.md      # webhook, Alertmanager, Zabbix
│   ├── metrics.md            # families, dashboards
│   ├── rest-api.md           # endpoints, field "ended", errors AZ-18xx
│   ├── pages.md              # screens
│   └── configuration.md      # keys, commands, backup
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
internal/
├── alerts/ (new)                # engine, states, silences, history; no network, no HTML
│   └── notify/                  # queues; alertmanager/, zabbix/, webhook/
├── integrations/ (new)          # dashboards and template, generated and embedded
├── definitions/                 # section alerts, templates
├── quality/                     # notice of closed and moved calls; previous weeks; preview
├── query/, search/, storage/    # field ended
├── access/, accounts/           # two permissions, roles
├── collector/
│   ├── metrics/, observe/       # families by trunk, token, limit of series
│   ├── admin/, config/, statusview/
├── api/, ui/, cli/, errcode/
└── testkit/receivers/ (new)
tools/bench/, tools/docgen/, tools/check/, tools/alerts-lab/ (new)
docs/{en,es}/
├── administration/alerts.md
├── integrations/alerting.md, prometheus-grafana.md
└── operations/monitoring.md, backup-and-restore.md
```

**Structure Decision**: `alerts` decides what is true and does not know who is told. `notify` delivers and does not know why. Only `access` decides who sees what.

## Delivery order

1. **Engine, rules and first delivery**: definitions, types about calls, states, state file, schedule, field `ended`, queues, webhook (User Story 1).
2. **Screens**: active alerts, rules, preview, destinations with their test. **Stop for a review of the look** with real screenshots.
3. **State of Aztarn** and its group action, periodic signal (User Story 3).
4. **Metrics and dashboards**, token (User Story 2).
5. **Alertmanager, and Zabbix** with its template; the real tools (User Story 2).
6. **Silences, history**, reminders (User Story 4).
7. **Tenants**: limits, reserved destinations, isolation suite (User Story 5).
8. Benchmarks, screenshots, documentation that was not written with its part.

Until step 7, the pages and endpoints of alerts are refused to somebody with a limit.

## Changes to other specifications

- **Constitution** 1.0.8, Principle IX; terminology; **003** FR-005 (rules, alerts and silences in the state directory). Changed with this plan.
- **006** `definitions` document: from 1 MiB to 1.5 MiB (`data-model.md`), changed with its task.
- **This spec**: after the analysis, FR-001, FR-012, FR-013, FR-023, FR-024, SC-007 and SC-010; and before it, the Context, User Story 2 scenario 3, FR-001, FR-006, FR-009, FR-010, FR-014, FR-015 and SC-007, after R-01, R-03, R-11 and R-13. Changed with this plan.
- **001**, **002** `contracts/metrics.md` (agents by node; who sees names).
- **004** `contracts/query-language.md` (`ended`), `contracts/rest-api.md`.
- **005** `contracts/pages.md`; **006** `data-model.md` (section `alerts`), `contracts/configuration.md`.
- **008** `contracts/permissions.md` (two permissions).

Those without "Changed with this plan" are changed with the task that implements each one, before its code.

## Complexity Tracking

No constitution violations. Notes, recorded so the gates are honest:

| Item | Why | Simpler alternative rejected because |
|---|---|---|
| Alerts and the quality view count a call at different times | The last minutes of the view have only the calls that failed quickly | One basis: ASR alerts that are false, or an hour late |
| After a restart, a rule waits for one window | What is stored counts by start | Filling it from there: false values at every restart |
| A local proxy without its usual headers looks like the server itself | It cannot be detected | Asking always for a token: today's local collection would need a change to get names |
| Zabbix with encryption needs certificates | The library of Go has no shared keys | A third-party TLS implementation, for one destination |
| The prototype used synthetic series | The engine does not exist yet | The benchmark measures it with real calls before the feature is accepted (SC-002) |
| Reference hardware, Safari and SC-006 with people are not verified yet | Not available here | They stay open, stated in the state of the success criteria |
