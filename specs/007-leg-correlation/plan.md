# Implementation Plan: Leg Correlation

**Branch**: `007-leg-correlation` | **Date**: 2026-12-28 | **Spec**: [spec.md](./spec.md)

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

Aztarn finds the legs of a call, says how it knows, and shows them as one, also while they are in progress.

- **One step beside reception.** It receives the summaries that 002 already publishes. If it cannot keep up it loses links, never calls.
- **Identifiers first**: headers and `Replaces` are in messages that the collector already has, so they cost almost nothing and need no setting.
- **Media when there is no identifier**, also for callers who waited in a queue: the agent looks at up to 64 streams in progress for one second, within the places it already has.
- **The group is calculated, not stored.** Links are only added, so nothing is rewritten and old identifiers keep working.
- **Tested against a real PBX**: Asterisk 16 and 22 give what is needed to an account that can only read.

Decisions are in [research.md](./research.md) (R-01 to R-20).

## Technical Context

**Language/Version**: Go 1.27 (`CGO_ENABLED=0`); plain JavaScript modules and CSS of 005.

**Primary Dependencies**: No new module.

**Storage**: One migration by engine: table `leg_link` and its storage-day type. Past days are not rewritten. Section `correlation` in `definitions.json`. Additive fields in the detail block and in the agent protocol, version 1.

**Testing**: Golden stage `correlation` with about 18 cases; a synthetic labeled set for similarity; a simulated platform; fuzz targets for four parsers; `integration`, `storage`, `e2e` and `security` for each part; benchmark profile `correlation`, and the agent before and after.

**Target Platform**: Linux amd64 and arm64, server and standalone.

**Project Type**: Part of the single binary: packages of the collector and the agent, and screens.

**Performance Goals**: A link visible within 5 s of its evidence; the whole call of 4 legs and 200 messages under 500 ms at p95; pairs of older calls within 1 minute.

**Constraints**: At most 64 MiB for correlation; no drops at the sustained load; storing a call never waits. The agent stays within 1 % of a core and 30 MB in its reference profile: calculated 0.07 % more, and 0.13 % at most (R-05), to be confirmed by the benchmark.

**Scale/Scope**: 6 methods, 64 legs per group, 16 platforms, 20,000 legs in memory; 5 pages in two languages and two themes.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | Probable links always say so, also through a chain (R-09). The order between legs is stated as by time (R-13). What could not be compared says why (R-17). | Pass |
| II | Edge Processing / Minimal Footprint | Streams in progress are the exception of 1.0.6: selected in the kernel filter, at most 64 for 3 s, hashed in place, never kept (R-05). | Pass |
| III | Bounded Everything | Every table, queue, group and request has a limit ([data-model.md](./data-model.md#bounds)). | Pass |
| IV | Secure by Design | The agent opens no new connection and accepts no new instruction. The account of the PBX can only read; TLS unless it is turned off in writing. A token that sends pairs learns nothing (R-07). | Pass |
| V | Write Once, Read Cheap | Insert only, by day, dropped whole. A list adds one read by page, not by row (R-08, R-14). | Pass |
| VI | Test-First with Golden Captures | About 18 new cases, reviewed by a person. | Pass |
| VII | One Language, One Binary | Go only, the lab for the test by hand with Asterisk included. | Pass |
| VIII | English First, Localized Always | Methods, reasons and texts by key, in en and es. | Pass |
| IX | Configurable with Safe Defaults | Works without configuration (FR-012). One home by setting: definitions, or the file for addresses and secrets (1.0.6). | Pass |
| X | Documentation Is Part of Done | Each part ends with its pages in en and es. | Pass |
| XI | Simplicity and Deferred Options | No table of groups, no database drivers, no trained model. | Pass |
| XII | Neutral and Independent | No dependency to review. Public images are only used in `tools/asterisk-lab`, never in `make test` nor shipped. | Pass |
| XIII | Observable Itself | Links, reasons, memory and sources as metrics and in the status. | Pass |
| XIV | Measure, Explain, Never Decide | A link starts nothing. Recalibration only proposes. | Pass |
| XV | Professional Vocabulary | "Deterministic link", "probable link", "correlation group". | Pass |

**Gate result (pre-research)**: PASS. No exception needed.

**Gate result (post-design)**: PASS. Notes under Complexity Tracking.

## Project Structure

### Documentation (this feature)

```text
specs/007-leg-correlation/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-20
├── data-model.md        # Phase 1: links, groups, protocol, definitions, bounds
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── methods.md            # what each method needs, golden cases
│   ├── rest-api.md           # endpoints and errors AZ-16xx
│   ├── pages.md              # screens
│   └── configuration.md      # keys, the side of Asterisk, metrics
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
internal/
├── correlation/                 # legs, methods, groups, similarity; no storage, no network, no HTML
│   ├── platform/                # reader of Asterisk events
│   └── goldenstage/
├── agent/
│   ├── flow/                    # different payloads, window of streams in progress, local comparison
│   └── pipeline/, batch/, config/
├── collector/
│   ├── assembly/                # larger summary
│   ├── agentsrv/                # addresses of a node
│   ├── correlate.go             # queue, pairs, sources, writing of links
│   └── config/, writeq/
├── definitions/                 # section correlation
├── storage/                     # migration, links in both engines, backup
├── query/, search/              # group
├── ladder/                      # flow of several legs
├── access/, api/, ui/
└── synth/                       # labeled pairs
proto/                           # additive fields (agent/v1, call/v1)
testdata/golden/legs-*/          # new cases
tools/bench/, tools/asterisk-lab/
docs/{en,es}/
├── concepts/correlation.md, calls-legs-hops.md
├── user-guide/call-detail.md, search.md, screens.md, correlation.md (new)
├── administration/correlation-settings.md, sso-and-tokens.md
├── integrations/correlation-sources.md, api-guide.md
└── operations/capacity.md, agent-limits.md, monitoring.md, upgrade.md
```

**Structure Decision**: `correlation` receives legs and gives links, so the golden cases test exactly what the collector runs. The agent does not reach it.

## Delivery order

1. **Links**: summary, `header` and `replaces`, storage, backup, group (User Story 2).
2. **Whole call**: legs in the call detail, one flow, media of each leg, live (User Story 1).
3. **Stop for a review of the look** with real screenshots.
4. **Media fingerprints** in the collector, and different payloads in the agent (User Story 3).
5. **Streams in progress** in the agent, with its benchmark before and after. If the budget is missed, D22 says what happens: the agent returns to the first packets.
6. Marks in lists, `group:`, settings in the UI and the API.
7. Asterisk and pairs (User Story 4).
8. Review of links (User Story 5).
9. Similarity and recalibration (User Story 5).
10. Benchmarks, screenshots, documentation that was not written with its part.

New golden cases are reviewed and signed by the maintainer after steps 1, 4, 5 and 9.

## Changes to other specifications

- **This spec**: FR-006 (review once both calls are stored), FR-011 (one node sees both legs), FR-014 (a value that returns), FR-015 (hosts with several addresses), FR-025 (`group:none`).
- **001** `research.md` R-03, `data-model.md`, `contracts/agent-protocol.md`, `contracts/configuration.md`.
- **002** `research.md` R-13 (summary), `contracts/live-events.md`.
- **003** `data-model.md`: type of day, `correlation_group`.
- **004** `contracts/query-language.md`, `contracts/rest-api.md`, `data-model.md`.
- **005** `contracts/pages.md`, `contracts/live-panel.md`.
- **006** `data-model.md`: section of the definitions.
- **012** `contracts/golden-case.md`: names of methods.

## Complexity Tracking

No constitution violations. Notes, recorded so the gates are honest:

| Item | Why | Simpler alternative rejected because |
|---|---|---|
| Two rows for each link | Each leg finds its links, and days are dropped whole | One row: a link is lost with the day of one leg, or found only from one side |
| The agent compares before it sends | A caller waiting in a busy queue would send hundreds of lists | Sending all of them goes over the network budget of a call |
| Cost of streams in progress is calculated, not measured as a whole | The agent does not have it yet | Step 5 measures it before the feature is accepted (FR-029) |
| `chan_sip`, reference hardware, Safari and SC-009 are not verified yet | `chan_sip` is a task; the others are not available here | They stay open, stated in the state of the success criteria |
