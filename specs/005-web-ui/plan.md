# Implementation Plan: Web UI

**Branch**: `005-web-ui` | **Date**: 2026-12-24 | **Spec**: [spec.md](./spec.md)

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

People use Aztarn from a browser: sign in, find a call, open its flow, and see what happens now.

- **Same server as the API.** One address, one certificate, one access decision, one access record. Pages call the same functions as the API.
- **HTML from the server**, written by a small typed builder that can only escape. Scripts and one style sheet of our own, without a framework or a build step.
- **Sessions** opened with an API token, which can now be renewed without losing its identity.
- **Live panel** with one shared board per filter, so that twenty panels cost little more than one.
- **Call ladder** that draws only the rows on screen; raw SIP loads when a message is selected.

Decisions are in [research.md](./research.md) (R-01 to R-18).

## Technical Context

**Language/Version**: Go 1.27 (`CGO_ENABLED=0`); plain JavaScript modules and CSS, embedded.

**Primary Dependencies**: No new module in the product. For tests only: `chromedp` (MIT) and axe-core (MPL-2.0, pinned file).

**Storage**: No migration and no index. `sessions.json` and `preferences.json` in the state directory; `api-tokens.json` gains the renewal.

**Testing**: Suites `unit`, `integration`, and for the first time `e2e` and `security` in a headless browser; a fuzz target for the HTML builder; benchmark profiles `ui-panels` and `ui-open`.

**Target Platform**: Linux amd64 and arm64, server and standalone. Current Chromium, Firefox and Safari, and those of the previous year.

**Project Type**: Part of the single binary: packages of the collector, commands and embedded assets.

**Performance Goals**: First live data under 1 s; live changes on screen under 2 s at p95; a call of 5,000 messages under 1 s.

**Constraints**: 20 panels at 5,000 simultaneous calls within 25 % of a core and 64 MiB; idle collector under 100 MB; page weight under 300 KB. Strict content policy; nothing from other servers. The agent must not grow: it uses 30 to 31 MiB against a budget of 30 (001 T110, open), so this feature may not add to it. Reducing it is decided before 011.

**Scale/Scope**: About 15 screens in two languages and two themes; 1,000 sessions; 128 streams.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | Order and corrections as 004 gives them, each correction with source and size. What was not observed is named, never zero. Raw text exactly as captured, with its bytes on request. | Pass |
| II | Edge Processing / Minimal Footprint | Nothing on agents. The template package was rejected because it would add 2 MiB to the agent (R-03). | Pass |
| III | Bounded Everything | Sessions, panels, boards, rows, visits, comparisons and forms have limits ([data-model.md](./data-model.md#bounds)). | Pass |
| IV | Secure by Design | Only escaped text, strict policy, no other origins, checks on the server for every page, hashed session secrets, requests from other sites refused (R-03 to R-05). | Pass |
| V | Write Once, Read Cheap | The panel lives in memory; counts from the stored minutes; a call is one read. | Pass |
| VI | Test-First with Golden Captures | Screens are compared with the golden results and with the API; browser tests come with each story. | Pass |
| VII | One Language, One Binary | Go, plain JavaScript and CSS, no build step. axe-core and Chromium only in tests (D16). | Pass |
| VIII | English First, Localized Always | Every text by key; a test refuses constant texts. | Pass |
| IX | Configurable with Safe Defaults | Three keys, none needed. Settings stay in the file. | Pass |
| X | Documentation Is Part of Done | Pages below in en and es, with screenshots made by a tool from golden data. | Pass |
| XI | Simplicity and Deferred Options | No framework, no client router, no second listener. Screens of later features are not prepared. | Pass |
| XII | Neutral and Independent | Licenses above accepted. Source code link on every screen and before signing in. | Pass |
| XIII | Observable Itself | [contracts/metrics.md](./contracts/metrics.md), `ui` in the status. | Pass |
| XIV | Measure, Explain, Never Decide | Shows measurements; no action without a person. Deep searches are offered, never started. | Pass |
| XV | Professional Vocabulary | Terms of the glossary; the vocabulary check covers the catalogs. | Pass |

**Gate result (pre-research)**: PASS. No exception needed.

**Gate result (post-design)**: PASS. Notes under Complexity Tracking.

## Project Structure

### Documentation (this feature)

```text
specs/005-web-ui/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-18
├── data-model.md        # Phase 1: entities, states, bounds
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── pages.md              # every page and action, sessions in the API, keyboard
│   ├── live-panel.md         # stream of the panel; live row
│   ├── configuration.md      # ui.*; error codes
│   ├── cli.md                # api-token renew
│   └── metrics.md
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
internal/
├── ui/                          # page table, server part, handlers of each screen
│   ├── html/                    # typed builder, escaping, addresses
│   ├── format/                  # numbers, durations and times in en and es
│   ├── panel/                   # boards, counts of the day
│   └── assets/                  # css, js, icons; embedded
├── session/                     # sessions and preferences
├── calldiff/                    # alignment of two calls
├── access/                      # renewal, generation of a token
├── api/                         # session as identity; functions shared with ui
├── query/                       # parts of a text with positions, plain numbers and Call-IDs
├── collector/
│   ├── live/, assembly/         # totals by direction in the live row
│   ├── closer/                  # its totals become the shared function
│   └── admin/, config/, api.go
├── cli/collector_api_token.go   # renew
└── testkit/browser/             # chromedp harness, axe, script corpus
tools/
├── bench/                       # ui-panels, ui-open
└── screenshots/                 # images of the guide, from golden data
docs/{en,es}/
├── user-guide/screens.md, search.md, call-detail.md, deep-search.md
├── administration/sso-and-tokens.md, nodes.md
├── installation/collector-configuration.md, hep-sources.md
├── security/hardening.md, threat-model.md, audit-log.md
└── operations/monitoring.md, capacity.md, troubleshooting.md, backup-and-restore.md
```

**Structure Decision**: `ui` knows HTML and no storage; `panel`, `session` and `calldiff` know no HTML, so they are tested without a browser. `api` and `ui` share functions and not handlers.

## Delivery order

1. Foundation: HTML builder, assets, page table, sessions, renewal, access tests (User Story 1). Nothing answers before the access check exists.
2. Frame with navigation, both themes and languages; search (User Story 2).
3. Call detail (User Story 3).
4. **Stop for a review of the look**: screenshots of sign-in, search and call detail, in both themes, for the maintainer. Corrections go to `docs/design/ui-reference.md` first.
5. Live panel (User Story 4).
6. Saved and deep searches (User Story 5); nodes and state of the system (User Story 6); preferences (User Story 7).
7. Comparison (User Story 8) and About (User Story 9). The source code link and the license are in the frame from step 1.
8. Benchmarks, screenshots, documentation that was not written with its part.

## Changes to other specifications

- **002** `contracts/live-events.md`: totals by direction in the live row.
- **003** `contracts/backup-format.md`: preferences inside, sessions outside, renewed tokens in a restore.
- **004** `contracts/cli.md`, `rest-api.md`, `data-model.md`: renewal, what an expiry deletes, session cookie, new fields of a live call, new access actions.
- **003**, **004**: a restored token that the server does not know comes back expired (R-06).
- **008** FR-004: the cookie without `Secure` on a local address without encryption.
- **`docs/design/ui-reference.md`**: five colors that did not reach the contrast that the same document requires (R-14); neutral RTP bars until 006; date of the commit in About.

## Complexity Tracking

No constitution violations. Notes, recorded so the gates are honest:

| Item | Why | Simpler alternative rejected because |
|---|---|---|
| Our own HTML builder instead of `html/template` | The package costs every command 3.4 MB of file and 2 MiB of memory, measured; the agent is already at its limit | The limit of the agent is a requirement (Principle II). Two escaping contexts, a fuzz target and the policy cover the risk |
| The panel works 4 times per second, not once | Once per second would exceed 2 s at p95 | Its work is shared by filter, and a call still changes at most once per second |
| Safari, the reference laptop and SC-007 are not verified on the development machine | They are not available there | They stay open, stated in the state of the success criteria |
