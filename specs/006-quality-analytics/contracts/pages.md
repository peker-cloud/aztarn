# Contract: Pages

Rows for the page table of [005](../../005-web-ui/contracts/pages.md). None is open to a monitoring screen except the strip of the live panel.

| Method and path | Permission | Whole | Record | What |
|---|---|---|---|---|
| `GET /quality` | `calls.view` | no | – | Map: `metric`, `by`, range, `step`, `compare`; a cell leads to the search |
| `GET /quality/trend` | `calls.view` | no | – | One trunk, node or destination: every metric over time; failures by code, findings by rule and distribution of the setup time, each value leading to its calls |
| `GET /concurrency` | `calls.view` | no | – | Maximum with its time, and mean, with the week before: of all the calls, by trunk or by node (`by`), or of one `trunk` or `node`. Reached from the quality views |
| `GET /findings` | `calls.view` | no | `search` | List: `q`, range, `state`, `rule`, `severity`. In the navigation (`g f`) |
| `POST /calls/{uuid}/acknowledge` | `findings.acknowledge` | no | `finding.acknowledge`, `finding.undo` | `rule`, `note`, `state` |
| `GET /calls/{uuid}/analysis` | `calls.view` | no | `call.open`, once an hour (008) | `profile`: re-evaluation beside what was stored |
| `GET /trunks` | `calls.view` | no | – | Trunks with present calls and last hour; with `settings.manage`, also candidates and changes |
| `GET /trunks/edit`, `POST /trunks` | `settings.manage` | yes | audit | One trunk, with its numbers. "Preview" before "Save". Deleting a trunk deletes its overrides and thresholds, which needs `rules.manage` too |
| `POST /trunks/preview` | `settings.manage` | yes | `search` | The form again, with what it would do. Nothing is saved. The record is written when it shows numbers |
| `GET /numbers`, `POST /numbers` | `settings.manage` | yes | audit | General normalization, destination groups. "Preview" before "Save" |
| `GET /rules` | `calls.view` | no | – | Rules and thresholds of the views with their effective values and origin, by scope; suppressions. In the navigation (`g r`) |
| `GET /rules/{rule}`, `POST /rules/{rule}` | `rules.manage` | yes | audit | `{rule}` is a rule, or `metric.` and a metric of the views. `scope`: none for the whole installation, `profile:NAME`, `node:NAME` or `trunk:NAME`; "Return to default" |
| `POST /rules/confirm` | `rules.manage` | yes | audit | One, or all |
| `GET /rules/profiles`, `POST /rules/profiles` | `rules.manage` | yes | audit | Clone, delete, choose the active one, and the way to the rules of one; assistance limits |
| `POST /suppressions`, `POST /suppressions/{id}/end` | `rules.manage` | yes | audit | `rule`, `scope` (empty, `node:…` or `trunk:…`), `from` (now when empty), `for` (from one hour to one year), `reason`. From the panel, with the nodes and trunks of the call, and from the rules |

Every form carries the version of the definitions that it showed. After another change, the page shows what is saved now beside what was typed. After a change that was saved, `saved=1` says so.

## What each screen says

- **Map**: value as text in every cell, number of calls, what it is a share of, "few calls", "no data", and that a call through two trunks counts in both. Without trunks, by node, with a link to define them.
- **Diagnostics panel** in the call detail, by assistance level:

| Level | Shows |
|---|---|
| `off` | Measurements |
| `metrics` | and thresholds beside the values |
| `findings` | and findings, first segment, rules that were not evaluated with their reason |
| `suggestions` | and suggestions, in a section of its own that can be folded |

- **Media table**: 12 columns, readable at 1440 px without moving it sideways: direction (with SSRC and CNAME), node, addresses (from, to and what the SDP announced), packets, loss (with the most lost in a row), jitter, longest gap, MOS; reported in RTCP: lost (with what was sent), jitter, round trip, MOS.
- **Sections of the panel**: findings, by severity; "Evaluated, condition not met"; "Not evaluated", with reasons. The last two are closed at first and show how many rules they have. A provisional finding says "so far" and since when.
- **Colors**: only for thresholds set or confirmed (spec FR-034). A default one that was crossed has an outline and ▲. The name of the severity is always written.
- **Live panel** gains: calls in progress, ASR, NER and share of one-way media by trunk (last hour), the strip of the last 12 hours, the findings so far in each row, and the filters `finding:` and `trunk:`.
- **When calls expired** and statistics remain, a cell says so in place of its link.

## Preferences

`POST /preferences` gains `assistance`. Levels over the maximum are not offered, and refused.
