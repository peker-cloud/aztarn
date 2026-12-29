# Data Model: Web UI

Nothing is added to the call database. Files are in the state directory of the collector (0600, atomic replacement), except where a table says *memory*.

## API token: what 005 adds (`api-tokens.json`)

| Field | Type | Rules |
|---|---|---|
| secret_sha256 | 32 bytes | Replaced by each renewal |
| expires_at | time | Set again by each renewal: 1 hour to 1 year, default 90 days. The time of the restore, for a token that the server did not know |
| generation | integer ≥ 0 | 0 when created, one more for each renewal. Absent means 0 |
| renewed_at, renewed_by | time, UID and user | Absent until the first renewal |

```text
valid ──► expired ──► (no longer listed, 90 days after its end)
  ▲          │
  └── renew ─┘      valid ── renew ──► valid (another secret)
valid, expired ──► revoked   (final; not renewable)
of a backup, unknown here ──► expired
```

## Session (`sessions.json`)

| Field | Type | Rules |
|---|---|---|
| id | 8 random bytes, hexadecimal | Public; appears in no record and no log |
| secret_sha256 | 32 bytes | The secret itself is never stored |
| kind | `normal`, `monitoring` | Set at sign-in |
| identity | kind and id | `token` and its ID; 008 adds `user` |
| generation | integer | That of the token at sign-in |
| began_at | time | |
| last_used_at | time | In memory, written every 5 minutes and when the collector stops |
| from | address | Of the sign-in |
| zone | IANA name | Of the browser at sign-in; UTC when unknown |

It ends when: the person signs out; `normal` is not used for `ui.session_idle` or is older than `ui.session_max`; its token is expired, revoked, renewed or unknown; its identity opens more than 20; the collector is restored from a backup. A session has no permissions: they are those of the identity at each request.

A request identified by a session is a `session` of who: the access record names the token, as with the API.

## Preferences (`preferences.json`)

| Field | Values | Default |
|---|---|---|
| identity | kind and id | – |
| language | `en`, `es`, or that of the browser | browser, else `en` |
| zone | IANA name, or that of the browser | browser |
| theme | `light`, `dark`, or that of the system | system |
| page_size | 25, 50, 100, 200 | 50 |
| shortcuts | on, off | on |

At most 1,000. In backups. Deleted when the token is revoked or no longer listed. A value that this version does not know is read as its default and kept until the person changes it. Over the limit, those of the tokens that ended first go; when none ended, those that nobody changed for the longest time.

## Page (table, constant)

| Field | Rules |
|---|---|
| method, path | Path outside `/api/v1`; declared once |
| rule | Permission and whether it needs the whole installation, public, or anyone who is signed in |
| params | Of the address; every other one is refused |
| monitoring | A monitoring screen may ask for it |
| passive | It does not count as use |
| records | Actions that it may write to the access record |
| file | It answers a file, data or a stream, so it has no title and `next` never leads to it |
| title, navigation | Catalog keys; navigation shows it only to who may open it |
| wide | Uses the full width |

## Board *(memory)*

| Field | Rules |
|---|---|
| key | Canonical text of the filter and the data scope |
| rows | Those that match, newest first; shared with the live index |
| views | One for each page size in use: visible rows, order, last bytes sent |
| panels | Those that follow it. At 0 it ends |
| seq | Increases with each update; a panel that missed one gets the whole view |

## Live row: what 005 adds *(memory, 002)*

`media`: totals of packets and lost for each direction (from the caller, from the callee), absent while the direction is not known.

## Visit *(memory)*

| Field | Type | Rules |
|---|---|---|
| session | id | A visit belongs to one session |
| call_uuid | UUID | and to one call |
| id | 16 random bytes | Given by the page each time it is opened |
| recorded_at | time | Of its `call.read_raw`; forgotten one hour later |

The first reading of raw SIP of a visit leaves one `call.read_raw`; the following ones none. That the call was opened is another record, `call.open` (008).

## Comparison *(memory)*

| Field | Type | Rules |
|---|---|---|
| first, second | UUID | Both visible to the person |
| rows | list | At most 500 messages of each call |
| rows.state | `equal`, `different`, `only_first`, `only_second` | `equal` when nothing that is shown differs |
| rows.differences | list | First line, header, line of SDP or of another body; its value on each side, absent when that message does not have it; and `unique` when only what R-11 calls *of each call* differs. A line that only one side has is always a difference |
| summary | list | The values of the summary of a call, as its page shows them, and the time to its answer: codecs, times to ringing and answer, duration, final status, release, addresses and others, of each side; absent when not observed. They differ when what is shown differs. Call-ID and the moments of the call are `unique` |

## Access record: actions added (004)

| Action | When | Object |
|---|---|---|
| `session.begin` | Sign-in | Kind of session |
| `session.end` | Sign-out, or any other end of a session | Kind and reason: `sign_out`, `idle`, `max`, `token`, `limit` |

A sign-in that fails is an `access.denied` with AZ-1400, summarized as in 004. The text that was typed is never written.

## Bounds

| Bound | Default | Key | When reached |
|---|---|---|---|
| Sessions in total, per identity | 1,000, 20 | fixed | Refused (AZ-1403); the least recently used one ends |
| Time without use, absolute | 12 h, 7 d | `ui.session_idle`, `ui.session_max` | Signed out |
| Failed sign-ins per address | 10 per minute | `api.rate.failures_per_minute` | Refused with the time to wait; open sessions go on |
| Panels | those of streams: 128, 4 per identity | `api.max_streams`, `api.max_streams_per_identity` | State of the moment, with a notice |
| Boards | 32 | fixed | A panel with another filter is refused (AZ-1327) |
| Rows of a panel | 200 | page size | More calls are counted, not listed |
| Messages in the list without script | 200 per page | fixed | Next page |
| Messages compared | 500 per call | fixed | Notice |
| Visits | 10,000, 1 h | fixed | The oldest is forgotten; its next reading is recorded |
| Preferences | 1,000 | fixed | Those of the oldest ended identity go first |
| Body of a form | 64 KiB | fixed | Refused |

> **Added by 006**: the preference `assistance` ([data model](../006-quality-analytics/data-model.md#preference-005)).
