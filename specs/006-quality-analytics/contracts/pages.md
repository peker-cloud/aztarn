# Contract: Pages

Rows for the page table of [005](../../005-web-ui/contracts/pages.md). None is open to a monitoring screen except the strip of the live panel.

| Method and path | Permission | Whole | Record | What |
|---|---|---|---|---|
| `GET /quality` | `calls.view` | no | – | Map: `metric`, `by`, range, `step`, `compare`; a cell leads to the search |
| `GET /quality/trend` | `calls.view` | no | – | One trunk, node or destination: every metric over time; failures by code, findings by rule and distribution of the setup time, each value leading to its calls |
| `GET /concurrency` | `calls.view` | no | – | Maximum and mean, with the week before |
| `GET /findings` | `calls.view` | no | `search` | List: `q`, range, `state`, `rule`, `severity` |
| `POST /calls/{uuid}/acknowledge` | `findings.acknowledge` | no | access | `rule`, `note`, `state` |
| `GET /calls/{uuid}/analysis` | `calls.view` | no | – | `profile`: re-evaluation beside what was stored |
| `GET /trunks` | `calls.view` | no | – | Trunks with present calls and last hour; with `settings.manage`, also candidates and changes |
| `GET /trunks/edit`, `POST /trunks` | `settings.manage` | yes | audit | One trunk, with its numbers. "Preview" before "Save" |
| `POST /trunks/preview` | `settings.manage` | yes | – | |
| `GET /numbers`, `POST /numbers` | `settings.manage` | yes | audit | General normalization, destination groups |
| `GET /rules` | `calls.view` | no | – | Rules with effective values and origin, by scope; profiles; suppressions |
| `GET /rules/{rule}`, `POST /rules/{rule}` | `rules.manage` | yes | audit | Whole installation or a scope; "Return to default" |
| `POST /rules/confirm` | `rules.manage` | yes | audit | One, or all |
| `GET /rules/profiles`, `POST /rules/profiles` | `rules.manage` | yes | audit | Clone, edit, choose the active one; assistance limits |
| `POST /suppressions`, `POST /suppressions/{id}/end` | `rules.manage` | yes | audit | |

Every form carries the version of the definitions that it showed. After another change, the page shows what is saved now beside what was typed.

## What each screen says

- **Map**: value as text in every cell, number of calls, what it is a share of, "few calls", "no data", and that a call through two trunks counts in both. Without trunks, by node, with a link to define them.
- **Diagnostics panel** in the call detail, by assistance level:

| Level | Shows |
|---|---|
| `off` | Measurements |
| `metrics` | and thresholds beside the values |
| `findings` | and findings, first segment, rules that were not evaluated with their reason |
| `suggestions` | and suggestions, in a section of its own that can be folded |

- **Sections of the panel**: findings, by severity; "Evaluated, condition not met"; "Not evaluated", with reasons. A provisional finding says "so far" and since when.
- **Colors**: only for thresholds set or confirmed (spec FR-034). A default one that was crossed has an outline and ▲. The name of the severity is always written.
- **Live panel** gains: calls in progress, ASR, NER and share of one-way media by trunk (last hour), the strip of the last 12 hours, the findings so far in each row, and the filters `finding:` and `trunk:`.
- **When calls expired** and statistics remain, a cell says so in place of its link.

## Preferences

`POST /preferences` gains `assistance`. Levels over the maximum are not offered, and refused.
