# Contract: API

Additions to [004](../../004-search-api/contracts/rest-api.md), with its rules. *Nodes*: whether a token limited to nodes may use it.

| Method and path | Permission | Nodes | Record |
|---|---|---|---|
| `GET /calls/{uuid}/group` | `calls.view` | yes | `call.open`, once an hour (008) |
| `GET /calls/{uuid}/group/flow` | `calls.view` | yes | `call.open` of each leg, once an hour (008) |
| `PUT /calls/{uuid}/links/{other}/review` | `correlation.manage` | yes, with both legs | audit |
| `DELETE /calls/{uuid}/links/{other}/review` | `correlation.manage` | yes, with both legs | audit |
| `GET /correlation/links` | `calls.view` | yes | access, first page |
| `POST /correlation/pairs` | `correlation.send` | no | access |
| `GET /correlation/status` | `correlation.manage` | no | – |
| `POST /correlation/recalibration` | `correlation.manage` | no | access |

## `GET /calls/{uuid}/group`

```json
{"group": {"id": "…", "more": false, "legs_hidden": 0, "legs_expired": 0,
  "legs": [{"call_uuid": "…", "open": true, "caller": "15550001", "callee": "15550002", "src": "192.0.2.10", "dst": "198.51.100.20",
            "started_at": "…", "duration_ms": 41200, "final_status": 200, "kind": null, "confidence": null, "transfer": false}],
  "links": [{"legs": ["…", "…"], "method": "media_fingerprint", "kind": "probable", "confidence": 97, "state": "automatic",
             "evidence": [{"method": "media_fingerprint", "host": "198.51.100.30", "equal": 18, "compared": 18, "delay_ms": 21, "in_progress": true}],
             "found_at": "…", "review": null}]},
 "methods": [{"method": "similarity", "result": "not_evaluated", "reason": "disabled"}]}
```

- `group` is `null` without links. `kind` and `confidence` of a leg are by its best path from `{uuid}`, and `null` for that one.
- Of the evidence, the fields that its method does not have are `null`, and the lists empty. `withdrawn` is the reason when the state is `withdrawn`: `shared_value`, `ambiguous`, `lower_score` or `not_enough_signals`.
- `rejected=true` adds the rejected and withdrawn links; their legs are not in `legs`.
- `id` is the first leg within reach of the caller; a leg out of reach is never named.
- `methods` says what was known when the call closed; a method with a link says `linked`. It is `null` when the detail has expired. It works for calls in progress.

## `GET /calls/{uuid}/group/flow`

`legs` (up to 16 UUIDs; by default the call and those linked to it), `cursor`, `limit` (≤ 200). The legs have to be of that whole call; any other gives 404, as one out of reach. Gives `messages` without raw SIP, each with `leg`, `at` (the time of its place) and the fields of `GET /calls/{uuid}`, whose `seq` is the position in its leg; `next`; `corrections` of the clocks, by leg; `order_between_legs`: `corrected_time`; `largest_correction_us`; and `without_detail`, the legs whose detail has expired.

## Review

`PUT` takes `state` (`confirmed`, `rejected`) and `note` (≤ 500, can be absent); `DELETE` returns it to `automatic`. Both give the link. The last person counts. The audit is written first; without it nothing changes.

## `GET /correlation/links`

Range as in 004; `state`: `pending` (default: probable and `automatic`), `confirmed`, `rejected`, `withdrawn`, `all`; `method`; `confidence_below`; `limit` (100 by default, ≤ 1000); `cursor`. The range is that of when the links were found. One element per link: `link`, and `legs` with both as above. Links with a leg out of reach are not listed, so a page can have fewer than `limit` while another one follows.

## `POST /correlation/pairs`

`{"pairs": [{"a": "call-id-1", "b": "call-id-2"}]}`. 200 with `accepted` (a number) and `refused` (`index`, `reason`: `empty`, `too_long` over 256 bytes, `equal`). More than 500 pairs give 413. It never says whether a call exists. Sending a pair again has no effect.

## `GET /correlation/status`

`enabled`, `memory_bytes`, `max_bytes`, `legs`, `queue`, `set_aside`; `sources`: `name`, `kind` (`asterisk`, or `pairs` for each token that sent some since the start), `state` (`connected`, `connecting`, `refused`, `off`; `sends` for `pairs`), `since`, `last_data_at`, `linked`, `unmatched`, `error`; `values_set_aside`: `header`, `trunk`, `value`, `reason` (`many_legs`, `returned`), `at`; `links` found since the start, by method, and `pending`: the probable ones of the last 24 hours without a review, counted every 5 minutes.

## `POST /correlation/recalibration`

Without a body. Gives `current` and `proposed`, each with `weights`, `threshold`, `precision`, `found` (percent, `null` when nothing can be divided); `reviewed`, with `confirmed` and `rejected`; and `measured`, the part of them that did not serve to propose and gives those figures. The access record is a `search`. Changes nothing: the proposal is applied with `PUT /definitions`.

## Changes to what exists

- `/definitions` gains the section `correlation`. `GET` also accepts `correlation.manage`.
- Rows of `GET /calls` and `/live/calls`, and `GET /calls/{uuid}`, gain `legs` (number, `null` without links) and `legs_more`.
- The event `call_linked` has `other`, `method`, `kind`, `confidence`, `state`, only for those who may see both legs.
- `group:` in the search language takes a call identifier; `group:none` gives AZ-1302.

## Errors

| Code | Status | Meaning |
|---|---|---|
| AZ-1601 | 404 | These two calls are not linked |
| AZ-1602 | 409 | One of the calls is in progress: review it when it ends |
| AZ-1603 | 409 | Not enough reviewed links to recalibrate |
| AZ-1604 | 429 | Too many pairs waiting |
| AZ-1605 | 400 | Too many legs for one flow |
| AZ-1610 | event | A platform refused the account or its certificate is not valid |
| AZ-1611 | event | A platform is not answering |
| AZ-1612 | event | A platform sends channels without their Call-ID |
| AZ-1613 | event | A header value was set aside |
| AZ-1614 | event | Limit of memory reached |
