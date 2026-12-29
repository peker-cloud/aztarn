# Contract: REST API v1

Base `/api/v1`. The OpenAPI document generated from the code is authoritative once it exists; this contract is what it is checked against in review. English only.

## Rules

- **Identity**: `Authorization: Bearer aztapi_…`. Tokens in the address are not accepted.
- **Times**: RFC 3339 in UTC in every answer. In requests: RFC 3339 with offset; a local time with `tz` (IANA name); or without either, UTC. A local time that happens twice means the first one; one that does not exist is refused.
- **Range**: `from` and `to`, or `last` (`15m`, `24h`, `7d`). Default: `search.default_range`.
- **Pages**: `limit` and `cursor`; the answer has `next` when there is more. A cursor belongs to its query, range and token, and is signed by the collector.
- **Absent values** are `null`, never 0 or an empty text.
- **Lists and objects** without elements are `[]` and `{}`, not `null`. **Bytes that are not text** in a header field are replaced with U+FFFD; the captured message itself is never changed.
- **Unknown parameters** and JSON fields are refused, so that a misspelled filter never widens a result.
- **Compression** with gzip when the client asks for it.
- **Request ID**: in `X-Request-Id` of every answer, and in errors.
- **Later versions** may add fields, endpoints and enum values. Clients must ignore what they do not know.

## Errors

```json
{"error": {"code": "AZ-1300", "message": "the query is not valid at 12: …", "request_id": "01J…", "details": {"position": 12, "length": 4}}}
```

| Status | Used for |
|---|---|
| 400 | Request, query, range or cursor not valid; a proxy that does not state HTTPS (AZ-1310) |
| 401 | No token, or not valid, expired or revoked (AZ-1320, the same answer for all four) |
| 403 | Permission missing (AZ-1321, names it), or not available to a token limited to nodes (AZ-1322) |
| 404 | Unknown, or outside the scope of the token (AZ-1323) |
| 405 | Method not accepted for the path (AZ-1308), with `Allow` |
| 409 | Changed meanwhile (AZ-1333), a limit is reached (AZ-1334, AZ-1112), or not possible in this state |
| 413, 431 | Request too large |
| 429 | Rate (AZ-1324, with `Retry-After`) or number of live streams (AZ-1327) |
| 503 | Storage not available (AZ-1325), access or audit record not writable (AZ-1341, AZ-1152), too many searches (AZ-1307), a search that cannot cover even one minute in its time (AZ-1309); with `Retry-After` |

An error of the server is 500 with AZ-1326 and the request ID; the cause is only in the log.

## Endpoints

`deep_search` is only given together with `calls.view_raw` and `calls.view`. *Nodes*: whether a token limited to nodes may use it. *Record*: it leaves an access or audit record.

| Method and path | Permission | Nodes | Record |
|---|---|---|---|
| `GET /version` | none | – | – |
| `GET /openapi.json` | none | – | – |
| `GET /fields` | `calls.view` | yes | – |
| `GET /calls` | `calls.view` | yes | access, first page |
| `GET /calls/{uuid}` | `calls.view` | yes | access: `call.read_raw` with raw SIP, and without it `call.open` once an hour (008) |
| `GET /live/calls` | `calls.view` | yes | access |
| `GET /live/events` | `calls.view` | yes | access, start and end |
| `GET /aggregates/calls` | `calls.view` | yes | – |
| `GET /aggregates/outside-calls` | `calls.view` | yes | – |
| `GET /transactions` | `calls.view` | yes | access, first page |
| `GET /transactions/{uuid}` | `calls.view` | yes | access, when raw SIP is included |
| `POST /deep-searches` | `deep_search` | yes | access |
| `GET /deep-searches`, `GET /deep-searches/{id}` | `deep_search` | yes | – |
| `GET /deep-searches/{id}/matches` | `deep_search` | yes | access, first page |
| `POST /deep-searches/{id}/cancel` | `deep_search` | yes | access |
| `GET`, `POST /saved-searches` | `calls.view` | yes | – |
| `GET /saved-searches/{id}`, `PUT /saved-searches/{id}`, `DELETE /saved-searches/{id}` | `calls.view` | yes | – |
| `GET /nodes` | `calls.view` | yes, its nodes | – |
| `POST /enrollment-tokens` | `nodes.manage` | no | audit |
| `POST /nodes/{id}/revoke` | `nodes.manage` | no | audit |
| `GET /collector/status` | `settings.manage` | no | – |
| `GET /collector/events` | `settings.manage` | no | – |
| `GET /collector/storage` | `settings.manage` | no | – |

## Search: `GET /calls`

Parameters: `q`, range, `tz`, `limit`, `cursor`, `saved` (ID of a saved search, instead of `q` and range).

```json
{
  "calls": [{"call_uuid": "…", "call_id": "…", "first_at": "2026-12-22T15:41:07.120Z", "answered_at": null, "ended_at": "…",
             "caller": "1144440000", "callee": "1144448888", "final_status": 486, "duration_ms": null, "srd_ms": 912,
             "released_by": "callee", "src": "192.0.2.10:5060", "dst": "198.51.100.7:5060", "node_ids": ["sbc-1"],
             "detail": "stored", "rehydrated": false}],
  "range": {"from": "2026-12-22T15:30:00Z", "to": "2026-12-22T16:00:00Z", "default": false},
  "partial": false, "complete_from": "2026-12-22T15:30:00Z", "not_measured": [], "next": null, "took_ms": 14
}
```

- Every column of the row is included; the OpenAPI document lists them. `detail` is `stored` or `expired`.
- When `partial` is true, `reason` is `timeout` or `day_dropped`, and `next` continues at `complete_from`. A partial page can be empty, but it always covers more than the one before. A page that is not partial can have a `next` that leads to an empty last page.
- `oldest_stored` is not `null` when the range starts before it.
- A search leaves one access record, before its answer: also when it is refused or fails, with its code. The pages that a cursor continues leave none.
- Times of the row: `first_at`, `answered_at` and `ended_at`, which is `null` while the call goes on. `srd_ms` is the time from the INVITE to 180, 183 or 200. `rtp_from_caller` and `rtp_from_callee` have the totals of each direction, from the node that saw most of it.
- There is no total number of matches: counting them would read them all.

## Call: `GET /calls/{uuid}`

- `state`: `live`, `closing` (waiting to be stored), `stored`.
- `call`: the row. `detail_state`: `found`, `detail_expired`, `detail_unreadable`, `detail_too_large`.
- `messages`: in causal order, with `seq` (the position in the answer, from 1), `method` or `status`, `cseq`, `cseq_method`, `retransmission`, `late`, and `observations`: node, captured and corrected time, `src`, `dst`, transport, `raw`, `raw_encoding` (`utf8` or `base64`).
- `flows` and `rtcp`, each once for every node that saw it, `corrections` (`node`, `offset_ns`: the clock of the node minus that of the collector, `source`, `confidence`), `overflow`, `order_conflict`, `archived`, `rehydrated`.
- Without `calls.view_raw`, or with `raw=false`: no `raw`, and `raw_withheld` is `permission` or `request`. URIs and numbers of the row are part of "view calls". An answer without captured messages, such as that of a call whose details expired, leaves no record.
- The answer is written message by message. When it cannot be completed, the connection is cut, so that the JSON is not complete.

## Counts: `GET /aggregates/…`

Range, `step` (`1m`, `5m`, `15m`, `1h`, `1d`; default: the shortest with at most 1,500 steps), `by` (`node`, `source`, and `outcome` or `method`; up to two), and filters `node`, `source`, `outcome`, `method`. `by` and the filters are repeated for several values, up to 100 of a filter. `outcome` belongs to calls and `method` to the traffic outside calls. Days start in `tz`.

```json
{"range": {…}, "step": "5m", "by": ["node"], "groups": [{"node": "sbc-1"}, {"node": "sbc-2"}], "other": true, "counted_by": "first_node",
 "partial": false, "reason": null, "complete_from": "…", "oldest_stored": null, "took_ms": 9,
 "points": [{"at": "2026-12-22T15:30:00Z", "group": 0, "count": 41}, {"at": "2026-12-22T15:30:00Z", "group": null, "count": 3}]}
```

`group` is the position in `groups`, from 0. Without `by` there is one group, `{}`. `other` is true when groups that are not listed were added together, in the points with the group `null`. Steps without calls are absent from `points`; `complete_from` tells zero from unknown. A call is counted once, under the node that observed it first (`counted_by: first_node`), so a node can have fewer calls here than a search by that node finds. Traffic outside calls counts the messages that each node saw (`counted_by: every_node`): a message that two nodes saw counts in both.

> **Added by 008**: `incomplete`: the caller is limited, and in the range there are counts over the limit of combinations of 002, of which is not known whose they are. They are not in the answer. Traffic outside calls has neither trunk nor tenant: only a limit by nodes gives it.

## Transactions: `GET /transactions` and `GET /transactions/{uuid}`

As the search and the detail of calls. A row has `transaction_uuid`, `method`, `start_at`, `end_at`, `node`, `final_status`, `from_uri`, `to_uri`, `src`, `dst` and `messages` (how many). The detail has `transaction`, `detail_state`, `corrections`, `messages` and `raw_withheld`. Only what was stored in full (`non_invite.store_full`) is found.

## Nodes and collector

- `GET /nodes`: `id`, `kind`, `auth`, `source_name`, `connection`, `protocol_version`, `last_data_at`, `clock`, `drops`, `certificate_expires_at`, `revoked_at`.
- `POST /enrollment-tokens`: body `node`, `ttl`, `address`, all optional, with the defaults of `aztarn collector token create`. Answer 201 with `token`, shown this once, `token_id`, `node`, `address`, `expires_at`.
- `POST /nodes/{id}/revoke`: `node` and `revoked_at`.
- `GET /collector/status` is what `aztarn collector status --json` shows, and `GET /collector/storage` its storage part. `GET /collector/events` has the latest events, the newest first: `limit` 1 to 1,000, 100 by default.
- `GET /fields`: name, aliases, type, operators, values, unit, where it can be used, and description.

## Live: `GET /live/calls` and `GET /live/events`

`q` with live fields; `/live/calls` returns at most 1,000 rows and `more`. `/live/events` is `text/event-stream`:

| Event | Data |
|---|---|
| `gap` | `lost` (a number, or `null` after a reconnection): ask again or rely on the calls that follow |
| `call` | A row that matches: at the start, one for each current call; later, each new or changed one. `change` names what changed, with new messages (`method` or `status`, no raw SIP) or counters |
| `ready` | The current calls have been sent; `calls` says how many |
| `call_closed` | Final row and the reason |
| `call_left` | The call goes on but no longer matches; `call_uuid` |
| `end` | `expired`, `revoked`, `permissions_changed` (006), `disabled`, `deleted`, `withdrawn`, `limits_changed` or `owner_stopped` (008), `max_duration` or `shutdown` |

At most one `call` event per call and second. A comment line every 15 s keeps the connection open. Events have an `id`; a client that connects again names the last one in `Last-Event-ID`, as browsers do, and gets a `gap` first.

> **Added by 009**: alerts, their rules, silences, history and destinations, and the files for other tools ([contract](../../009-alerts-integrations/contracts/rest-api.md)).

> **Added by 007**: legs, whole call, review, pairs and state of the sources ([contract](../../007-leg-correlation/contracts/rest-api.md)).

> **Added by 006**: quality, concurrency, findings, rules, trunks and definitions, and new fields of a call ([contract](../../006-quality-analytics/contracts/rest-api.md)).

> **Added by 005**: a request with a session gets the event `beat` every 2 s in place of the comment line ([contract](../../005-web-ui/contracts/live-panel.md)). `rtp_from_caller` and `rtp_from_callee` in a row (`packets`, `lost`; `null` while the direction is not known). The API also accepts the session cookie of the UI ([contract](../../005-web-ui/contracts/pages.md#session-in-the-api)).

A row has `call_uuid`, `call_id`, `state`, `partial`, `first_at`, `caller`, `callee`, `from_uri`, `to_uri`, `src`, `dst`, `node_ids`, `messages` and `flows`, with the meaning they have in a stored call. The document describes the events in `x-aztarn-events`, because OpenAPI 3.0 has no place for them.

## Deep searches

`POST` body: `query`, range, `text`, `regex`, `case_sensitive`, `header`, `method`, `code`. At least `text`, `header` or a `header:` condition is needed. Answer 202 with the job and `slow: true` when no quick test is possible (R-13). A job shows its state, reason, position in the queue, progress, matches and calls not looked into.

- The range is that of a search (one hour by default), at most `deep_search.max_range`.
- `text` is looked for in the whole message, or with `header` only in the content of that header, whose line breaks count as one space. `header` without `text` asks for its presence. `method` is that of a request, or of the `CSeq` of an answer.
- `progress`: `calls` looked at, `complete_from`, `covered` (share of the range, 0 to 1) and `read_bytes`. How many calls are left is not known: counting them would be a search of its own.
- `skipped` counts by reason the calls that were not looked into, or not whole. `dropped_days` are the days whose calls were dropped before all of them were looked at.

Matches are read with a signed cursor, also while the job runs: until it ends `next` is never null, also after an empty page. Each has the raw text around it and `seq`, the number of the message in `GET /calls/{uuid}`. A call that the reader may no longer see is left out.

`GET /deep-searches` lists the jobs of the token. A token that has `settings.manage` besides `deep_search` sees and cancels the jobs of every owner, unless it is limited to nodes. `settings.manage` alone gives no access to jobs.

## Saved searches

`POST` body: `name`, `query`, and `last` or `from` and `to` (with `tz`), and `shared` (false by default). Answer 201. `PUT` takes the same fields, all of them, and `version`: the one that was read. With another one it is refused (AZ-1333).

```json
{"id": "…", "name": "Busy to the trunk", "query": "to:*0142 code:486", "range": {"last": "24h", "from": null, "to": null},
 "owner": {"kind": "token", "id": "…", "name": "noc"}, "shared": true, "created_at": "…", "updated_at": "…", "version": 1, "error": null}
```

- `GET /saved-searches` has those of the token and every shared one, by name.
- `error` has `code`, `message` and `details` when this version or its limits do not accept the query or the range. The search is kept as it is.
- Only the owner changes or deletes one: others get 403 (AZ-1308). A shared one whose owner ended is deleted with `settings.manage`, without a limit to nodes. `DELETE` answers with what was deleted.
- `GET /calls?saved=ID` runs it with the permissions and nodes of the reader. Together with `q` or a range it is refused. The next pages repeat `saved` and add `cursor`; they keep the range of the first one. A search that changed meanwhile refuses the cursor.

## Source code

`GET /version`: `{"version": "…", "commit": "…", "license": "AGPL-3.0-or-later", "source_url": "…"}`.
