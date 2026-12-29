# Data Model: Quality Metrics, Call Diagnostics and Analytics

Values that are not known are absent, never 0 (Principle I). Reasons and decisions: [research.md](./research.md).

## Detail block (`call.v1.CallDetail`, additive)

| Field | Type | Rule |
|---|---|---|
| `Flow.at_answer` | `RtpStats` | Last snapshot before the answer; absent without early media |
| `Flow.series` | `StreamSeries` | Absent when it was not kept |
| `CallDetail.coverage` | list ≤ 64 | `node_id`, `address`, `peer`, `basis`: `rtp`, `sip` |
| `CallDetail.node_drops` | list ≤ 64 | `node_id`, `from_ns`, `to_ns`, `reason` |
| `CallDetail.outcomes` | list ≤ 64 | Rule outcomes, below |
| `CallDetail.coverage_cut`, `CallDetail.flows_cut` | bool | More coverage than 64, or a flow beyond `limits.flows_per_call`: rules about absent media are not evaluated (`overflow`) |

The schema stays 1: older readers ignore the new fields, and an older block has none.

### Stream series

`start_ns`, `step_ms` (5,000 × 2ⁿ), and columns of equal length ≤ 240: `packets`, `bytes`, `lost`, `jitter_us` (largest of the step; −1: unknown), `gap` (positions that cover a jump of the counters).

## Call row (`calls.call`)

| Column | Type | Null | Rule |
|---|---|---|---|
| `trunk` | text ≤ 64 | yes | Existing. The **incoming** trunk |
| `trunk_out` | text ≤ 64 | yes | New. The outgoing trunk |
| `mos_x100` | int 100–500 | yes | Existing. Lowest of both directions |
| `mos_estimated` | bool | yes | New. False when reported by RTCP-XR |
| `media_class` | text | yes | New. `both`, `one_way`, `no_media`; absent when it could not be observed or was not answered. A metric and not a rule: always computed, also under pressure or with the rules disabled |
| `count_node` | text ≤ 128 | yes | New. The node under which statistics count the call |
| `destination` | text ≤ 64 | yes | New. Destination group when the call was stored |
| `finding_rules` | text[] ≤ 32 | yes | Existing. All, suppressed ones included |
| `finding_severity` | int 1–4 | yes | Existing. Highest that is not suppressed: 1 Info, 2 Notice, 3 Warning, 4 Critical |
| `findings` | json ≤ 8 KiB | yes | New. List of Finding |
| `analysis_ref` | text ≤ 128 | yes | Existing. `profile@version`; absent: not analyzed |

Indexes: `trunk` (existing), `trunk_out` where not null, `(start_at, call_uuid)` where `finding_severity` is not null. SQLite the same. Added by migration; past days get empty columns, are not rewritten and do not get the two new indexes, because they have no value to find. The archive of a day has the new columns; an archive written before is read with them absent.

### Finding

`rule`, `version` (int ≥ 1), `severity`, `measured` (value, unit), `threshold` (value, unit, `origin`: `default`, `set`), `parameters`, `direction` (`from_caller`, `from_callee`, absent), `node` (absent when several), `from`, `to`, `evidence` (≤ 8), `confidence` (0–1, absent when it does not apply), `suppressed_by` (absent when active).

`evidence`: `message:<seq>`, `stream:<node>:<index>`, `report:<index>`, `range:<from>:<to>`. When findings exceed 8 KiB, evidence is shortened first and `evidence_cut` is true.

### Rule outcome

`rule`, `version`, `result`: `finding`, `not_met`, `not_evaluated`; `reason` (list of [R-04](./research.md)) only for the last.

### Provisional finding (live row, memory only)

`rule` (`media.one-way`, `media.none`), `severity`, `direction`, `since`, `until` (absent while it lasts), `threshold` (value, unit, `origin`), `suppressed_by` (absent when active; then it does not count in `finding_max` nor in the severity). At most three for a call: one for each direction and one without media. The row has an empty list when there are none.

## Quality rows

Tables `calls.quality_minute` (30 days, storage-day type `quality_minute`) and `calls.quality_quarter` (13 months, dropped with `minute`). In standalone mode: a file per day for the minutes, and the quarters in the file of the aggregates; both tables are kept in the order `(scope, trunk, at, row_id)`, which is their primary key there, so that a view of every trunk reads only its rows. Since 008 both begin with `tenant`, in both backends; the files and tables of before get the column and keep their order.

| Column | Rule |
|---|---|
| `day`, `row_id` | Primary key. `row_id` has 16 bytes: `at` in seconds (4), then a hash of the row and of when it was written. A repeated write is skipped, and the rows of a minute are together in the index |
| `at` | Start of the minute or quarter. Index `(tenant, scope, trunk, at)` |
| `tenant` | Since 008. Empty in the rows that count every call. A call with a tenant also counts in rows of that tenant, with the scopes `total`, `node`, `trunk` and `destination`; of two tenants, each one has only its own trunk |
| `scope` | `total`, `node`, `trunk`, `node_trunk`, `destination`, `node_destination` |
| `node_id`, `trunk`, `destination` | Empty text when the scope does not have it; `none`: without a trunk or group; `other`: over the limit |
| `values` | Block, version 1 |
| `correction` | bool |

The block has, each absent when it is 0 or unknown:

| Part | Content |
|---|---|
| Counts (signed: a correction can be negative) | `calls` (all, as a search finds them), `attempts` (those whose initial INVITE was observed and whose result is known: not the ones without an answer that the stop of the collector or the limit of active calls ended), `answered`, `effective`, `redirected`, `seer_ok`, `ineffective`, `duration_ms` |
| Media | `media_known`, `media_one_way`, `media_none`, `packets_expected`, `packets_lost`. The calls with known loss or MOS are the total of that distribution |
| Codes, findings | Final status of the attempts without an answer (0: none) and count; rule, severity and count, suppressed ones apart; `finding_calls` |
| Distributions | Setup time of successful and of failed calls, jitter, loss, MOS. Of the two directions of a call, the higher loss and jitter |
| Concurrency (not for destinations) | `max`, `sum` (calls × milliseconds), `observed` (milliseconds, 0–60,000 or 0–900,000), `finding_max`, `finding_sum` |

The value of a cell is the sum of its rows, and the largest of the maxima. The row of `total` always exists while the collector runs. Over the limit, trunks and destinations go to `other`; the rows of `total` and `node` never do, so that nobody who is limited to nodes sees the calls of another one. `none` and `other` cannot be names of a trunk or group.

## Acknowledgement

`calls.finding_ack`, partitioned by `call_day`, insert only: `id` (a UUID that grows with time), `call_day`, `call_uuid`, `rule`, `state` (`acknowledged`, `pending`), `by_id`, `by_name`, `at`, `note` ≤ 500 characters. Index `(call_uuid, rule, id)`. The latest row counts. Its storage-day type `finding_ack` has the retention of `call`: the whole partition is dropped, and never single rows. In standalone mode, a file per day, created with its first row. It is neither frozen nor archived, because a call can be acknowledged on any day. In the backup.

```text
pending ──acknowledge──> acknowledged ──undo──> pending
```

## Definitions (`definitions.json`, state directory)

`format` (1), `version` (int), `changed_at`, `changed_by`, and:

| Section | Content | Permission |
|---|---|---|
| `trunks` | Trunk | `settings.manage` |
| `destinations` | `name` (as that of a trunk), `prefixes` (1–200, digits) | `settings.manage` |
| `numbers` | Normalization rules, general | `settings.manage` |
| `profile` | Name of the active one | `rules.manage` |
| `profiles` | Those that were cloned: `name`, `base`, rule changes | `rules.manage` |
| `rules` | Changes for the whole installation | `rules.manage` |
| `overrides` | `scope` (`node`, `trunk` or, since 008, `tenant`, with its name), rule changes | `rules.manage` |
| `metrics` | Thresholds of the views, for all or by trunk: `warning`, `critical`, `minimum_calls` (20) | `rules.manage` |
| `assistance` | `default` (`findings`), `maximum` (`suggestions`), `suggestions` (true) | `rules.manage` |

> **Added by 009**: the section `alerts`, with the permission `alerts.manage` ([data model](../009-alerts-integrations/data-model.md#rule-definitionsjson-section-alertsrules)). It has at most 512 KiB, and the whole document 1.5 MiB instead of 1 MiB.

> **Added by 007**: the section `correlation`, with the permission `correlation.manage` ([data model](../007-leg-correlation/data-model.md#definitions-006-section-correlation)).

- **Rule change**: `enabled`, `severity`, `parameters`; each optional. Only what differs from the default or was confirmed is present.
- **Trunk**: `name` (`[a-z0-9][a-z0-9._-]{0,63}`, never changes; `none` and `other` are reserved), `label` ≤ 100, `priority` (0–1000, 100; the highest wins), `enabled`, `matches` (1–64: `network`, `ports`, `nodes`, `header` {`name`, `equals` or `prefix`}), `numbers`, `early_media_expected` (bool).
- **Normalization rule**: `side` (`caller`, `callee`, `both`), `prefix` (digits), `min_length`, `max_length` (1–32), `remove` (0–16), `add` (≤ 16 digits).
- **Values**: durations are numbers of seconds; every other number has the unit of its name. `parameters` is an object by name. `rules` is an object by rule. `metrics` has `all`, an object by metric, and `trunks`, an object by trunk with one by metric.
- **Header, ports, nodes**: `ports` are texts, `5060` or `10000-20000` (at most 16); `nodes` at most 64; the value of a header at most 256 characters. A match without them accepts any.
- **Cloned profile**: its name follows the rule of a trunk and is not that of a profile of the product; `base` is one of those three.
- **Origin of a value**: `default` (the product), `profile` (one that was cloned), `installation`, `tenant` (008), `node`, `trunk`. All but the first count as set.
- A trunk or tenant that an override names cannot be deleted without it. Calls keep the name of a deleted trunk.

## Suppression (`suppressions.json`, state directory)

`id`, `rule`, `scope` (all, `node` or `trunk`), `from`, `until` (at most 1 year), `reason` ≤ 500, `by_id`, `by_name`, `created_at`, `ended_at`. Kept 30 days after its end.

```text
planned ──from──> active ──until──> expired
   └────────────── end ──────────────> ended
```

## Token (004)

`permissions` can change; `rights_generation` grows. New values: `rules.manage`, `findings.acknowledge`; both need `calls.view`.

## Preference (005)

`assistance`: `off`, `metrics`, `findings`, `suggestions`; absent: the default of the definitions.

## Bounds

| What | Limit | When reached |
|---|---|---|
| Points of a stream | 240 | Neighbors join and the step doubles |
| Memory of all series | 96 MiB (`analysis.series_max_bytes`) | New streams have none; `collector_series_refused_total` |
| Coverage table | 65,536 pairs, 24 h | The oldest leaves; `collector_coverage_evicted_total`. Its calls give `not_covered` |
| Drops kept per node | the latest 64 intervals | The two oldest join in one that covers both; `collector_node_drop_intervals_joined_total` |
| Coverage, drops, outcomes in a block | 64 each | Drops join; the others are marked as cut, and the rules that need them are not evaluated (`overflow`) |
| Findings of a call | 32, 8 KiB | Evidence is shortened, then the lowest severities are left out and counted in the outcome |
| `definitions.json`, `suppressions.json` | 1.5 MiB (since 009; the section `alerts` 512 KiB); 1 MiB | Refused (AZ-1503) |
| Trunks, matches of one, destination groups, prefixes of one | 500, 64, 200, 200 | Refused (AZ-1503) |
| Normalization rules, general and by trunk | 100, 50 | Refused (AZ-1503) |
| Cloned profiles, overrides | 20, 1,000 | Refused (AZ-1503) |
| Suppressions, those that are over included | 500 | The oldest that is over leaves; without one, refused (AZ-1503) |
| Quality combinations per minute, concurrency included | 5,000 (`limits.quality_keys`) | Joined under `other`; `collector_quality_folded_total`, AZ-1511 |
| Rows of a map | 100 trunks per page | Next page |
| Re-evaluations at the same time | 2, within the limits of searches | Waits, then refused as a search |
| Preview | 1,000 calls, 200 details | The answer says how many were looked at |
