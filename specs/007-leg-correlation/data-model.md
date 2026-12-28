# Data Model: Leg Correlation

Values that are not known are absent, never 0 (Principle I). Decisions: [research.md](./research.md).

## Leg (memory)

One call of 002. `call_uuid`, `call_id`, `nodes`, `started_at`, `ringing_at`, `answered_at`, `ended_at`, `trunk`, digits of both numbers (006), `headers` (≤ 16 values), `replaces`, `transfer` (a REFER was observed), `flows` (addresses, codec, encrypted, node), `outcomes` (below). It leaves 5 minutes after its close (`correlation.window`).

## Link (`calls.leg_link`)

Partitioned by `call_day`, insert only, storage-day type `leg_link` with the retention of `call`. Not archived, like `finding_ack`.

| Column | Type | Null | Rule |
|---|---|---|---|
| `id` | uuid | no | Grows with time. Primary key `(call_day, id)` |
| `call_day` | date | no | Day of `call_uuid` |
| `call_uuid`, `other_uuid` | uuid | no | A link has two rows, one from each side. Never equal |
| `other_day` | date | no | Day of `other_uuid` |
| `first` | bool | no | True in the row of the leg that started first (equal times: lower UUID) |
| `method` | text | no | `header`, `replaces`, `platform`, `external`, `media_fingerprint`, `similarity` |
| `kind` | text | no | `deterministic`, `probable`: fixed by the method |
| `confidence` | int 1–99 | yes | Percent. Present only when `probable` |
| `transfer` | bool | no | |
| `state` | text | no | `automatic`, `confirmed`, `rejected`, `withdrawn` |
| `evidence` | json ≤ 4 KiB | no | The method shown first, then the others |
| `found_at` | timestamptz | no | When the link was found; equal in every row of the pair |
| `at` | timestamptz | no | When this row was written |
| `by_id`, `by_name` | text | yes | Who reviewed it; absent when `automatic` |
| `note` | text ≤ 500 | yes | |

Indexes: `(call_uuid, other_uuid, id)`; `(found_at, id)` where `first`, and `kind` is `probable` or `state` is not `automatic`: what was or can be reviewed. The row with the highest `id` of a pair counts. When a more certain method finds a known pair, a new row has it first and keeps the state.

```text
automatic ──confirm──> confirmed ──undo──> automatic
automatic ──reject───> rejected  ──undo──> automatic
automatic ──its evidence does not hold any more──────> withdrawn
```

`confirmed` and `rejected` can replace each other. `rejected` and `withdrawn` do not join legs. `withdrawn` only applies to links with one method: a header whose value turned out to be shared, or a probable method when what is observed later makes the link doubtful. Its evidence then has `withdrawn`, with the reason: `shared_value`, `ambiguous` (another leg resembles as much or more), `lower_score` or `not_enough_signals`.

### Evidence

| Method | Fields |
|---|---|
| `header` | `name`, `value`, `messages` (one per leg), `call_id` when the value is the Call-ID of a leg |
| `replaces` | `message`, `call_id` |
| `platform` | `source`, `basis` (`linkedid`, `bridge`), `at` |
| `external` | `source` (name of the token), `at` |
| `media_fingerprint` | `host`, `node` (one per leg), `equal`, `compared`, `delay_ms`, `in_progress` (bool) |
| `similarity` | `score`, `next_best`, `signals` (name, value 0–1, or absent when not observed), `version` of the weights |

## Group (calculated, never stored)

`id` (the leg that started first, among those that the person may see), `legs` (≤ 64, by start), `legs_hidden`, `legs_expired`, `more` (over the limit). A leg has `kind` and `confidence` by the best path from the leg that is open (R-09), and `transfer`. A call without links has no group.

## Detail block (`call.v1.CallDetail`, additive)

| Field | Type | Rule |
|---|---|---|
| `correlation` | list ≤ 6 | `method`, `result` (`linked`, `none`, `not_evaluated`), `reason` only for the last. Known when the leg closed; a link counts over it |

Reasons: `disabled`, `encrypted`, `transcoded`, `no_media`, `silence`, `no_common_node`, `clock`, `limit`, `ambiguous`, `shared_value`, `source_down`, `not_enough_signals`, `pressure`.

## Agent protocol (`agent.v1`, additive)

| Field | Type | Rule |
|---|---|---|
| `Hello.addresses` | list ≤ 64 | Addresses of the interfaces of the node, without loopback or link-local |
| `Fingerprint.in_progress` | bool | Payloads of a stream that had already started |
| `Fingerprint.first_ns` | int64 | Capture time of the first payload |
| `Fingerprint.not_looked_at` | uint32 | In a new stream: streams in progress that were left out |

Protocol version 1. An older collector ignores the fields; an older agent does not send them, and its legs are compared as in 001.

## Definitions (006), section `correlation`

Permission `correlation.manage`.

| Field | Default | Rule |
|---|---|---|
| `methods` | all but `similarity` | Object by method: bool |
| `headers` | `X-CID` (`text`), `Session-ID` (`session_id`) | ≤ 16. `name`, `compare`, `ignore_trunks` ≤ 500 |
| `hosts` | none | ≤ 200. `name`, `addresses` 2–16 |
| `fingerprint` | `threshold` 60, `minimum` 8, `margin` 10 | 50–99, 4–20, 0–50 |
| `similarity` | `threshold` 75, `margin` 10, `weights` of [R-10](./research.md#r-10-similarity-fr-003-fr-005) | 50–99, 0–50; each weight 0–100, sum > 0 |
| `similarity.previous` | none | ≤ 10, the last one first: `threshold`, `margin`, `weights`, `version` (the last one with these values), `until`. The collector writes it; what a request sends here is ignored |

## Token (004)

New permissions: `correlation.manage`, which needs `calls.view`; `correlation.send`, which needs none.

## Bounds

| What | Limit | When reached |
|---|---|---|
| Memory of correlation | 64 MiB (`correlation.max_bytes`) | Oldest hashes, then oldest closed legs; `limit` |
| Queue of summaries | 65,536 (`correlation.queue`) | The summary is dropped and counted; `pressure` |
| Legs of a group | 64 | Not linked; `more`, counted |
| Values seen, with their first leg | 65,536, 24 h since last seen | The oldest leaves |
| Candidates of a leg for similarity | 1,024 | Not evaluated; `limit`, counted |
| Streams in progress that an agent looks at together | 64 (`rtp.in_progress.streams`) | They take turns; `not_looked_at` |
| Length of a window | 1 s, 3 s at most in silence | Each new stream has its own |
| Platforms; channels of one | 16; 50,000 | Refused at start; the oldest leaves |
| Pairs in a request; waiting | 500; 10,000 | 413; 429 |
| Legs in one flow; messages in a page | 16; 200 | The person chooses; next page |
| Pending list | 100 per page | Next page |
