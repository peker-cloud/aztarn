# Implementation Plan: Quality Metrics, Call Diagnostics and Analytics

**Branch**: `006-quality-analytics` | **Date**: 2026-12-27 | **Spec**: [spec.md](./spec.md)

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

Aztarn measures the quality of each call, says which documented conditions it met, and shows both by trunk over time, during the calls and for months.

- **The agent does not change.** Series, early media, MOS and findings come from the counters and reports it already sends.
- **One analysis** for the close of a call, a re-evaluation and the golden cases, over the same block that is stored.
- **Absent is not the same as not seen.** A rule about missing media is evaluated only where a node has shown that it sees both directions.
- **Works without configuration.** Every rule has a default with its source. Rules, trunks and numbers live in one file with versions, changed from the UI, the API or a command.
- **Statistics are written once and read cheaply**: 12 hours of 50 trunks are 2,400 small rows, whatever the number of calls.

Decisions are in [research.md](./research.md) (R-01 to R-21).

## Technical Context

**Language/Version**: Go 1.27 (`CGO_ENABLED=0`); plain JavaScript modules and CSS of 005.

**Primary Dependencies**: No new module. The E-model and the distributions are ours.

**Storage**: One migration by engine: columns `trunk_out`, `mos_estimated`, `media_class`, `count_node`, `destination`, `findings`; tables `quality_minute`, `quality_quarter`, `finding_ack`; storage-day types `quality_minute` and `finding_ack`. Past days are not rewritten. `definitions.json` and `suppressions.json` in the state directory. Additive fields in the detail block.

**Testing**: Golden stages `measurements` and `findings` for three profiles; reference tests against the packets and against the tables of G.107; statistics compared with a direct sum in both engines; `integration`, `e2e` and `security` for each screen; benchmark profiles `analysis` and `quality`.

**Target Platform**: Linux amd64 and arm64, server and standalone.

**Project Type**: Part of the single binary: packages of the collector, commands and screens.

**Performance Goals**: Under 1 ms per call at close; quality views under 1 s at p95; a provisional finding within 5 s after its minimum duration; a change of definitions in use within 5 s.

**Constraints**: At 5,000 simultaneous calls, looking at calls in progress takes at most 3 % of a core, and series at most 96 MiB in the worst case (6 MiB expected at the sustained load). Statistics under 5 % of the space of the calls. The agent stays exactly as it is. Analysis gives way to receiving and storing.

**Scale/Scope**: 13 rules, 3 profiles, 500 trunks, 200 destination groups, 5,000 combinations per minute; about 10 screens in two languages and two themes.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | Unknown values are absent, with a reason. Raw numbers are kept beside the normalized ones. Estimated MOS says that it is estimated and with what delay (R-05). | Pass |
| II | Edge Processing / Minimal Footprint | No change in the agent, checked by its import test and a benchmark before and after (R-01, R-21). | Pass |
| III | Bounded Everything | Every table and list has a limit ([data-model.md](./data-model.md#bounds)); what exceeds it is joined under `other` or reported. | Pass |
| IV | Secure by Design | New permissions, given only by a command; audit before each change; no regular expressions from users; no numbers in metrics or logs. | Pass |
| V | Write Once, Read Cheap | Findings go in the row of the call; statistics are insert only, with differences for what arrives late (R-11, R-15). | Pass |
| VI | Test-First with Golden Captures | 22 new cases, reviewed by a person; each rule with positive and negative ones. | Pass |
| VII | One Language, One Binary | Go only, no new module. | Pass |
| VIII | English First, Localized Always | Names, descriptions and suggestions of rules by key, in en and es. | Pass |
| IX | Configurable with Safe Defaults | Works from the first call (FR-042). Everything can be changed and returned to its default (R-08). | Pass |
| X | Documentation Is Part of Done | Each part ends with its pages in en and es. | Pass |
| XI | Simplicity and Deferred Options | One MOS model, two tables, no plugin system. Wideband models wait for a need (R-05). | Pass |
| XII | Neutral and Independent | Standards are cited, not copied. No dependency to review. | Pass |
| XIII | Observable Itself | Time, results, reasons and limits as metrics ([configuration.md](./contracts/configuration.md#metrics)). | Pass |
| XIV | Measure, Explain, Never Decide | A finding carries its value, threshold and evidence, and starts nothing. Defaults are visible as defaults and have no color. | Pass |
| XV | Professional Vocabulary | "First observed after node X"; findings and measurements, never causes. | Pass |

**Gate result (pre-research)**: PASS. No exception needed.

**Gate result (post-design)**: PASS. Notes under Complexity Tracking.

## Project Structure

### Documentation (this feature)

```text
specs/006-quality-analytics/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-21
├── data-model.md        # Phase 1: block, row, statistics, definitions, bounds
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── rules.md              # rules, parameters, defaults by profile
│   ├── rest-api.md           # endpoints and errors AZ-15xx
│   ├── pages.md              # screens, assistance levels, colors
│   └── configuration.md      # keys, commands, metrics
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
internal/
├── analysis/                    # input, metrics, segments, outcomes; no storage, no HTML
│   ├── emodel/                  # G.107 and its codec table
│   └── rules/                   # one file and one test for each rule; catalog
├── definitions/                 # document, validation, profiles, effective values, file
│   ├── trunk/                   # matching
│   └── numbers/                 # normalization, destination groups
├── quality/                     # distributions, statistics, views, comparison with weeks
├── collector/
│   ├── assembly/                # series, snapshot at the answer, coverage, trunk, provisional findings
│   ├── closer/                  # analysis before the detail is encoded
│   ├── nodes/                   # intervals of drops
│   ├── writeq/, admin/, config/
├── storage/                     # migrations, new columns, statistics, acknowledgements
├── query/                       # trunk, trunk.in, trunk.out, destination, node.first, media, mos, finding, severity
├── access/                      # two permissions, change of the permissions of a token
├── api/, ui/, ui/panel/         # endpoints and screens
├── session/                     # assistance level
└── cli/                         # api-token set-permissions, definitions, statistics
proto/ (call/v1)                 # additive fields
testdata/golden/                 # new cases; measurements and findings
tools/bench/                     # analysis, quality
docs/{en,es}/
├── concepts/analysis.md, quality.md, aggregates.md
├── user-guide/call-detail.md, search.md, screens.md, quality.md, findings.md
├── administration/trunks.md, analysis-rules.md, sso-and-tokens.md
└── operations/capacity.md, monitoring.md, upgrade.md, backup-and-restore.md
```

**Structure Decision**: `analysis` and `definitions` know neither the storage nor HTML, so a golden case tests them alone. `quality` counts without them as well; its views and its recomputation read through the interface of `internal/storage`, never an engine. The agent reaches none of the three.

## Delivery order

1. **Measurements**: series, answer snapshot, coverage, drops; `analysis` with metrics and E-model; golden stage `measurements`.
2. **Media path** in the call detail, with series (User Story 1).
3. **Definitions** file, rules, findings at close, diagnostics panel, re-evaluation, permissions of a token (User Story 2). It is usable with defaults before the screens for changing rules exist, which come at the end of this step.
4. **Stop for a review of the look** with real screenshots of the diagnostics panel.
5. Findings during the call, live row and panel (User Story 2).
6. Trunks and numbers, with preview (User Story 4).
7. Statistics, quality map, trend, recomputing (User Story 3), and a **second stop for the look** with the map.
8. List of findings, acknowledgements, suppressions (User Story 5).
9. Concurrency history (User Story 6). Its counters are written from step 7, so that history does not start late.
10. Benchmarks, screenshots, documentation that was not written with its part.

New golden cases are reviewed and signed by the maintainer in steps 1, 3 and 6.

## Changes to other specifications

- **This spec**, FR-019 and FR-020: which combinations are kept; per minute 30 days, per quarter of an hour 13 months; completing quarters after a stop.
- **002** `contracts/live-events.md`: trunks and provisional findings in the live row and events.
- **003** `data-model.md`, `contracts/backup-format.md`: new columns, tables, type of day and files.
- **004** `contracts/query-language.md`, `contracts/cli.md`, `contracts/rest-api.md`, `data-model.md`: fields that become measured, `trunk.in`, `trunk.out` and `media`, new permissions and command.
- **005** `contracts/pages.md`, `contracts/live-panel.md`, `data-model.md`: pages, filters, assistance level.
- **012** `contracts/golden-case.md`: rule IDs with a hyphen and `outcomes`.
- **`docs/design/ui-reference.md`**: map, findings and concurrency without color until a threshold is set or confirmed.

## Complexity Tracking

No constitution violations. Notes, recorded so the gates are honest:

| Item | Why | Simpler alternative rejected because |
|---|---|---|
| Two resolutions of the statistics | 30 days of one trunk under 1 s, and less space over 13 months | One table by minute: 43,200 rows for that view, and 13 months of every minute |
| `media.none` needs an earlier call with media between the same addresses | Without it, a wrong port range or direct media would look like missing media (SC-006) | Fewer conditions give findings that are not true, which SC-001 forbids |
| Definitions in a file, not in the database | They are needed while the database is down, and the backup has them | Tables would need a copy in memory and on disk all the same |
| Reference hardware, Safari and SC-012 are not verified on the development machine | They are not available there | They stay open, stated in the state of the success criteria |
