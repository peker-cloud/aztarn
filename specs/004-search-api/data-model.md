# Data Model: Search and API

Nothing is added to the call database. What this feature keeps lives in the state directory of the collector (mode 0700, files 0600, atomic replacement), except where a table says *memory*.

## Query *(memory)*

| Field | Type | Rules |
|---|---|---|
| text | string | At most 2,000 bytes, valid UTF-8 |
| root | node | `and`, `or`, `not` or condition; at most 10 levels and 50 conditions |
| condition | field, operator, value, position | Operator allowed by the field; position is the byte offset and length in the text |
| range | from, to | Absolute, from < to, microseconds |
| limit | integer | 1 to 500, default 50 |

An empty query matches every call of the range.

## Field (catalog, constant)

`name`, `aliases`, `type` (`number`, `text`, `address`, `integer`, `decimal`, `duration`, `enum`), `operators`, `values` (closed sets), `where` (`calls`, `live`, `transactions`, `deep_search`), `indexed`, `measured`, `unit`, `description`. The full list is in [contracts/query-language.md](./contracts/query-language.md#fields). `measured` is false for `trunk`, `tenant`, `mos`, `finding`, `severity` and `group` until 006, 007 and 008.

## Search page *(memory)*

| Field | Rules |
|---|---|
| calls | Newest first by (start, UUID) |
| range | The absolute range that was asked for, and whether it is the default |
| partial | True when the timeout or a day dropped meanwhile ended the search; `reason` says which |
| complete_from | Every match from here to the end of the range has been returned, on this page or on earlier ones |
| oldest_stored | Start of the oldest stored day, also when it has no calls. Present when the range starts before it |
| not_measured | Fields of the query that this installation does not measure |
| next | Cursor; absent when nothing is left. The page after it can be empty |
| took_ms | Elapsed time |

## API token (`api-tokens.json`)

| Field | Type | Rules |
|---|---|---|
| id | 8 random bytes, in hexadecimal | Unique, public |
| secret_sha256 | 32 bytes | The secret itself is never stored |
| name | string | 1 to 64 printable characters; unique among the valid tokens of the same owner (008) |
| permissions | set | At least one of `calls.view`, `calls.view_raw`, `deep_search`, `nodes.manage`, `settings.manage`; default `calls.view` |
| nodes | list of node names | Empty: every node. At most 100. A name that is not enrolled yet is accepted with a warning |
| created_at, created_by | time, UID and user | |
| expires_at | time | 1 hour to 1 year, default 90 days |
| revoked | time, by | Absent while not revoked |
| last_used_at | time | Absent until the first use; in memory, written every 5 minutes to `api-token-use.json` |

No permission includes another. `calls.view_raw` needs `calls.view`, and `deep_search` needs both; creating a token without them is refused.

- **State**: `valid` → `expired` (time) or `revoked` (command). Neither goes back.
- **Bound**: 200 valid tokens. Expired and revoked ones are kept 90 days after their end, and revoked ones at least until their original expiry; at most 1,000 records, of which the oldest expired ones go first and then the oldest revoked ones.
- **Text**: `aztapi_<id>_<secret>`, both in hexadecimal.
- **Restore over an installation**: a token revoked there stays revoked.
- **Changed by 005**: a restored token that the server does not know comes back expired until it is renewed.
- **Added by 007**: permissions `correlation.manage`, which needs `calls.view`, and `correlation.send`, which needs none.
- **Added by 006**: permissions `rules.manage` and `findings.acknowledge`, which need `calls.view`; the permissions of a token can change ([data model](../006-quality-analytics/data-model.md#token-004)).
- **Added by 005**: renewal, which gives the same identity a new secret and expiry ([data model](../005-web-ui/data-model.md#api-token-what-005-adds-api-tokensjson)). Private saved searches are then deleted when the token is revoked or no longer listed, not when it expires.

## Identity and scope *(memory)*

`Identity`: kind (`token`; 008 adds `user`), id, name, permissions. `Scope`: every node, or a list of nodes. Every read function takes a `Scope`; its zero value allows nothing.

## Deep search job (`deep/<id>/job.json`, `deep/<id>/matches.jsonl`)

| Field | Rules |
|---|---|
| id | UUID |
| owner | Kind, id and name of the identity |
| nodes | Node limit of the owner when the job was created; narrowed further by the token's at each read |
| query, range | As in a search; at most 7 days by default |
| text, regex, case_sensitive | Text up to 500 bytes, optional with a header; an expression that does not compile is refused with its position |
| header, method, code | Optional limits to a message |
| state | See below |
| reason | `paused`: `write_queue`, `drops`. `stopped`: `max_duration`, `max_results`, `max_pause`, `max_space`, `disabled`. `failed`: `storage`, `disk`. `cancelled`: `request`, `token_revoked`, `token_expired` |
| progress | Calls looked at, `complete_from`, bytes read |
| matches | Count |
| skipped | Calls not looked into, by reason: `detail_expired`, `detail_too_large`, `detail_unreadable`, `day_dropped`. One whose late addition alone cannot be read counts too, and the rest of it is searched |
| dropped_days | Days whose calls were dropped before all of them were looked at |
| slow, not_measured | Whether there is no quick test; fields of the query that are not measured here |
| created_at, started_at, ended_at, expires_at | Expiry counts from the end |

```text
queued ──► running ◄──► paused
  │           │            │
  │           ├──► finished
  │           ├──► stopped      (a limit, or deep searches were turned off)
  │           ├──► failed       (storage, disk)
  ├───────────┴──► cancelled    (by the owner, a manager, or the end of the token)
  └───────────────► interrupted (collector restarted)
```

The last five are final. Matches already found stay readable until the job expires, except by a token that no longer exists.

## Deep search match (one line of `matches.jsonl`)

| Field | Rules |
|---|---|
| call_uuid, first_at, nodes | The call. The nodes decide who may see the match, and are not shown |
| hop | Position of the message in the call, from 1; `seq` in the API |
| late | True for a message of a late addition |
| node | Node that captured it |
| message | Method of a request or status of a response |
| captured_at | Capture time, corrected |
| offset | Byte offset of the match in the message |
| context | Raw SIP around the match, at most 256 bytes |
| encoding | `utf8` or `base64` |

One line per message that matches, of the first node whose capture of it does. A message is matched as each node captured it.

## Saved search (`saved-searches.json`)

| Field | Rules |
|---|---|
| id | UUID |
| name | 1 to 100 printable characters, unique per owner |
| query | Of stored calls. Kept as written, also when a later version cannot read it (`error` is then shown). It is checked when it is saved, and in a change only when the query or the range is another one |
| range | Relative (`last`: a duration), computed when it is run, or fixed (`from` and `to`, both, kept in UTC). At most `search.max_range`, as in a search |
| owner | Kind and id of the identity; name for display. Only the owner changes it |
| shared | Private, or with every token that can view calls |
| created_at, updated_at, version | A change must name the version it read, or it is refused (AZ-1333) |

At most 100 per owner (`saved_searches.max_per_owner`) and 2,000 in total (AZ-1334). When the token of an owner ends, revoked or expired, its shared searches stay and can be deleted by a token with `settings.manage` that is not limited to nodes; private ones are deleted, because nobody could read them any more. The start of the collector does the same for tokens that ended meanwhile. The private searches of another token are never shown, also not to `settings.manage`: they are not found.

> **Changed by 005**: an expiry no longer deletes the private searches of a token. They go when it is revoked or no longer listed ([research R-06](../005-web-ui/research.md)).

## Access record (`access/access-YYYY-MM-DD-NNNN.jsonl`)

The file `access/end` has the hash of the newest record that is safe on the disk (008 research R-10).

| Field | Rules |
|---|---|
| at, id | UTC time and request ID |
| who | Kind of identity (`token`), id and name; absent for a failed authentication |
| from | Client address |
| action | `search`, `deep_search.create`, `deep_search.cancel`, `deep_search.read_matches`, `call.read_raw`, `live.search`, `live.subscribe`, `live.end`, `transactions.search`, `access.denied`; 005 adds `session.begin` and `session.end`, and 008 `call.open`, `audit.search` and `records.expired` |
| object | Query and absolute range, with the ID of the saved search that was run (`saved`), with `text` and `header` for a deep search, or the UUID of a call (`call`) or of a request outside calls (`transaction`), or job ID |
| result | `ok`, `partial`, `refused`, `error`, with the AZ code in `code` and the number of calls returned in `calls` |
| count, until | Only for summarized failures: how many, and the time of the last one. `at` is that of the first one counted |
| prev | SHA-256 of the previous line, written as `prev_sha256` like in the audit |

A presented token that is not valid is never written, not even in part.

## Certificate *(memory)*

| Field | Rules |
|---|---|
| cert_modified, key_modified | Modification times of the two files; a change of either loads both again |
| not_after | End of validity. AZ-1312 at 14 days or less, and when expired |
| load_error | Set when new files do not load; the previous pair stays in use (AZ-1311) |

## Bounds

| Bound | Default | Key | When reached |
|---|---|---|---|
| Query length, levels, conditions | 2,000 bytes, 10, 50 | fixed | Refused with position |
| Range of a search | 7 days | `search.max_range` | Refused, except exact number or Call-ID |
| Search time | 10 s | `search.timeout` | Partial; refused when nothing was covered (AZ-1309) |
| Time of a step | a fifth of the search time | fixed | Tried again shorter |
| Calls per page | 500 | fixed | Refused |
| Searches at a time, per token | 3, 2 | `search.max_concurrent`, `search.max_per_identity` | Wait 2 s, then refused |
| Time steps, groups of counts | 1,500, 100 | fixed | Refused; added into `other` |
| Copies of live calls | 1 per shard, 4 waiting | fixed | Refused, try again |
| Deep search | see [configuration](./contracts/configuration.md) | `deep_search.*` | Queued, refused or stopped |
| Kept jobs | 100, 256 MiB | fixed | Oldest ended one deleted |
| Tokens | 200 valid | `api.max_tokens` | Refused |
| Connections, streams | 512, 128 (4 per token) | `api.max_connections`, `api.max_streams` | Refused |
| Request header, body | 16 KiB, 64 KiB | fixed | Refused |
| Request time, answer time, stream time | 30 s until the answer begins, 2 min to send it, 1 h | fixed, `api.stream_max` | Closed; `end` event |
| Rate per token, per address | 20/s (burst 60), 100/s (burst 300) | `api.rate.*` | Refused with the time to wait |
| Addresses remembered by the limits | 10,000 | fixed | Oldest forgotten |
| Access record | 90 days, 256 MiB | `access_log.*` | Oldest file deleted, event AZ-1340 |
