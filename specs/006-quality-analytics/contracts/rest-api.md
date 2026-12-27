# Contract: API

Additions to [004](../../004-search-api/contracts/rest-api.md), with its rules. *Nodes*: whether a token limited to nodes may use it.

| Method and path | Permission | Nodes | Record |
|---|---|---|---|
| `GET /quality` | `calls.view` | yes | – |
| `GET /quality/breakdown` | `calls.view` | yes | – |
| `GET /concurrency` | `calls.view` | yes | – |
| `GET /findings` | `calls.view` | yes | access, first page |
| `GET /calls/{uuid}/analysis` | `calls.view` | yes | – |
| `PUT /calls/{uuid}/findings/{rule}/acknowledgement` | `findings.acknowledge` | yes | access |
| `DELETE /calls/{uuid}/findings/{rule}/acknowledgement` | `findings.acknowledge` | yes | access |
| `GET /rules` | `calls.view` | yes | – |
| `GET /trunks` | `calls.view` | yes | – |
| `GET /trunks/candidates` | `settings.manage` | no | – |
| `GET /definitions` | `rules.manage` or `settings.manage` | no | – |
| `PUT /definitions` | that of each section that changes | no | audit |
| `POST /definitions/preview` | `settings.manage` | no | access, with samples |
| `POST /definitions/confirm` | `rules.manage` | no | audit |
| `GET /suppressions` | `calls.view` | yes | – |
| `POST /suppressions`, `POST /suppressions/{id}/end` | `rules.manage` | no | audit |

## `GET /quality`

Range and `tz` as in 004. `metric` (one or more of [rules.md](./rules.md#thresholds-of-the-views)), `by`: `trunk`, `node`, `destination`, or none; `step`: `1m`, `15m`, `30m`, `1h`, `1d`; filters `trunk`, `node`, `destination`; `weeks` 0–8 (0; the screens ask for 4).

```json
{"range": {}, "step": "30m", "by": "trunk", "counted_by": "every_trunk", "sum_exceeds_total": true,
 "groups": [{"trunk": "carrier-a", "label": "Carrier A"}], "partial": false, "next": null,
 "cells": [{"at": "2026-12-26T15:30:00Z", "group": 0, "calls": 212, "observed": "full",
   "values": {"ner": {"value": 87.3, "of": 212, "few": false, "threshold": {"level": "warning", "value": 90, "origin": "default"},
              "base": {"value": 95.1, "weeks": 3}}}}]}
```

- The calls of a cell: `trunk:`, `destination:` or `node.first:` with the range of the cell; `none` finds those without a value.
- `observed`: `full`, `part`, `none`. A cell with `none` has no values; one with `calls: 0` was observed and had no calls.
- `of` is the denominator. `few`: under the fewest calls; then there is no `threshold`.
- `trunk=none` gives the calls without a trunk. `trunk` with `destination` is refused (AZ-1308).
- `threshold`: the highest one that the value crosses, `warning` or `critical`; `null` when it crosses none.
- `1m` exists for the last 30 days; an older range is refused with the finest step available.
- At most 1,500 steps, and 100 groups per page or as many as make 20,000 cells, `cursor` for more. The cursor keeps the range of the first page; the other parameters are repeated.
- `range` is in whole steps. `counted_by` is `every_trunk` by trunk, where a call can count in two (`sum_exceeds_total`), and `first_node` otherwise.

## `GET /quality/breakdown`

Range and the filters of `/quality`, for one trunk, node, destination or the total. No steps: the whole range. `calls`, and:

- `codes`: `code`, `class` (`3xx` to `6xx`, `none`: ended without an answer), `calls`;
- `findings`: `rule`, `severity`, `calls`, `suppressed`;
- `setup_time`: `successful` and `failed`, each a list of `from_ms`, `to_ms`, `calls`.

## `GET /concurrency`

Range, `step`, `by`: `trunk`, `node`, none; `weeks` 0–1. Points: `at`, `max`, `max_at_most` (true when only an upper limit is known), `mean`, `finding_max`, `observed_seconds`.

## `GET /findings`

As `GET /calls`, with `q`; `state`: `pending` (default), `acknowledged`, `suppressed`, `all`; `rule`, `severity` (at least). One element per call, with `findings`, each with `acknowledgement` (`by`, `at`, `note`) or `null`.

## `GET /calls/{uuid}/analysis`

Without parameters: what was stored. With `profile`: evaluated now, `stored: false`, and nothing changes; it needs the detail, otherwise 409 with AZ-1505. Gives:

- `analyzed`, `stored`, `profile`, `version`, `media_class`, and `late_messages`: messages that arrived after the analysis, which it does not count;
- `session`: the times of the call; `scores`: the MOS that each side heard, reported and estimated;
- `streams`: values in total, before the answer and after it, `mos` with `estimated`, `delay`, `reason`, and `thresholds`: the ones in use for that node, with `origin`, `active` and `severity`;
- `reports`: what the ends said in RTCP and RTCP-XR; `segments`; `series`;
- `outcomes`: every rule with its result and reasons; `findings`, complete; `provisional`: the findings so far of a call in progress ([data-model](../data-model.md)), empty once it ended.

`outcomes` and `findings` are those of the close of the call. `streams`, `scores`, `reports`, `segments` and `series` are measured from the stored detail when they are asked for, against the thresholds in use at that moment. A call in progress has them too, with `analyzed: false`. A list without elements is an empty list, never `null`.

`GET /calls/{uuid}` and the rows of a search gain `trunk_in`, `trunk_out`, `mos`, `mos_estimated`, `media_class`, `destination`, `count_node`, `findings`, `finding_severity`, `analysis_ref`. `findings` are there the names of the rules; `/analysis` has them complete. Live rows and events: `trunk_in`, `trunk_out`, `provisional`.

## `/definitions`

- `GET` gives the document and `ETag: "<version>"`. `effective=true` adds the value of every rule and scope with its origin. A token that has only one of the two permissions sees everything and can change its part. 503 with AZ-1507 while the saved definitions cannot be read.
- `PUT` takes the whole document and needs `If-Match`; without it, 428. Another version: 412 with AZ-1502. Not valid: 400 with AZ-1501 and all the errors in `error.values`, each with its `path` and `message`. `dry_run=true` only validates.
- `preview`: body with `definitions`, the document, and `last` (24 h at most). Per trunk: calls, share, those that have it now, and samples of numbers before and after; and `without`, `overlaps` and `destinations`. The samples need `calls.view` too: without it, `withheld: true`. `details` and `not_read` say how many calls had their header compared or not.
- `confirm`: `rule` or `metric`, or `all: true`, with `version` in the body: the one that was read. Writes the values in use.

## `/trunks`

- `GET /trunks`: every trunk with `name`, `label`, `enabled`, `priority` and its calls in progress that the caller may see: `incoming`, `outgoing` and `calls`, where one that has it on both sides counts once; `without` counts those without a trunk. Its addresses are in `/definitions`.
- `GET /trunks/candidates`: up to 20 addresses in no network of a trunk, with the calls that came `from` them in the last 24 h and those of the last hour that went `to` them.

## Errors

| Code | Status | Meaning |
|---|---|---|
| AZ-1501 | 400 | The definitions are not valid |
| AZ-1502 | 412 | Somebody else changed them first |
| AZ-1503 | 409 | A limit was reached |
| AZ-1504 | 404 | Unknown rule, profile or suppression |
| AZ-1505 | 409 | The call has no detail to evaluate |
| AZ-1506 | 409 | The call has no such finding |
| AZ-1507 | 503 | The saved definitions cannot be read; changes are refused |
| AZ-1510 | event | Definitions unreadable, defaults in use |
| AZ-1511 | event | Combinations over the limit, joined under `other` |
| AZ-1512 | event | A rule failed |
| AZ-1513 | event | Rules skipped under pressure |
