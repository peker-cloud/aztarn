# Data Model: Storage, Retention and Archive

Logical model, equal in both engines. Decisions are in [research.md](./research.md). "Absent" means NULL: a value that is unknown is never 0 or empty.

## Call summary row

Table `calls.call`, one row per closed call, partitioned by `day`.

| Field | Type | Null | Rule |
|---|---|---|---|
| `day` | date | no | Partition key; UTC day of `start_at`, or of the close when redirected (R-02) |
| `call_uuid` | uuid | no | Unique with `day`; created by 002 |
| `call_id` | text ≤ 1,024 | no | SIP Call-ID as captured |
| `start_at`, `end_at` | time, µs | no | Corrected times of the first and last message |
| `answer_at` | time, µs | yes | First 2xx to the INVITE |
| `setup_ms` | int ≥ 0 | yes | INVITE to first 180, 183 or 200 |
| `duration_ms` | int ≥ 0 | yes | Answer to end; absent when not answered |
| `partial` | bool | no | Start not observed |
| `close_reason` | text ≤ 32 | no | Values of 002 |
| `outcome` | text ≤ 16 | yes | `answered` or the final status |
| `final_status` | int 100–699 | yes | Final response to the INVITE; of an answered call, the 2xx ([002 R-08](../002-collector-ingest/research.md)) |
| `released_by` | enum | yes | `caller`, `callee`, `network` |
| `release_status`, `q850_cause` | int | yes | |
| `release_reason` | text ≤ 256 | yes | Reason header; of an answered call, that of its BYE |
| `caller`, `callee` | text ≤ 256 | yes | User part as captured |
| `caller_digits`, `callee_digits` | text ≤ 64 | yes | Digits form; absent when not a number |
| `caller_rev`, `callee_rev` | text ≤ 64 | yes | Reverse of the digits form |
| `from_uri`, `to_uri` | text ≤ 1,024 | yes | |
| `src_ip`, `dst_ip` | inet | yes | R-12 |
| `src_port`, `dst_port` | int 0–65535 | yes | |
| `nodes` | text[] ≤ 32 | no | Node IDs |
| `user_agents` | text[] ≤ 8 | yes | Each ≤ 256 |
| `codecs` | text[] ≤ 16 | yes | Negotiated |
| `rtp_fwd`, `rtp_rev` | group | yes | `packets`, `bytes`, `lost`, `jitter_us` per direction; the group is absent when no media was seen |
| `hops`, `retransmissions`, `flows` | int ≥ 0 | no | |
| `corrections`, `overflow` | json ≤ 16 KiB | yes | As in 002 |
| `trunk`, `mos_x100`, `finding_rules`, `finding_severity`, `analysis_ref` | – | yes | Filled by 006 |
| `trunk_out`, `mos_estimated`, `media_class`, `count_node`, `destination`, `findings` | – | yes | Added by 006 ([data model](../006-quality-analytics/data-model.md#call-row-callscall)). `trunk` is the incoming one |
| `correlation_group` | uuid | yes | Stays empty: 007 calculates the group from its links ([007 R-08](../007-leg-correlation/research.md#r-08-links-in-storage-fr-004-fr-006-fr-009-fr-019)) |
| `tenant`, `tenant_out` | text ≤ 64 | yes | Filled by 008 ([data model](../008-users-access-audit/data-model.md#call-003-additive)); `tenant_out` when the outgoing trunk is of another one |

A text over its limit is cut at a character boundary; the detail block keeps the original.

### Indexes

| Index | For |
|---|---|
| primary key `(day, call_uuid)` | open a call, idempotency |
| `(start_at, call_uuid)` | time range, pages |
| `caller_digits`, `callee_digits`, `caller_rev`, `callee_rev` (pattern operators) | prefix and suffix |
| `call_id` | Call-ID |
| `src_ip`, `dst_ip` | addresses |
| `final_status` | response code |
| `trunk`, `trunk_out`, `tenant`, `tenant_out` where not null; `(start_at, call_uuid)` where there is a severity | 006, 008 |

## Call detail block

Table `calls.call_detail`: `day`, `call_uuid`, `schema` (int), `dict_id` (int, 0 = none), `block` (bytes ≤ 16 MiB, zstd of `call.v1.CallDetail`; absent when it was over that limit). Primary key `(day, call_uuid)`. Written in the same transaction as its row.

## Late addition

Table `calls.call_addition`: `day` (of its call), `addition_uuid`, `call_uuid`, `schema`, `dict_id`, `block`. Primary key `(day, addition_uuid)`; index `call_uuid`. It follows the retention of detail blocks. A reader looks for additions of a call in every stored day, because a redirected one may be elsewhere (R-02).

## Minute aggregate and non-INVITE aggregate

Tables `calls.minute_aggregate` (kind `outcome`) and `calls.non_invite_aggregate` (kind `method`): `day` (of `minute`), `row_id` (16 bytes), `minute`, `node_id`, `source_addr`, `name` ≤ 32, `count` ≥ 0, `correction` (bool). Primary key `(day, row_id)`; index `minute`. The value of a minute is the sum of its rows. 008 adds `tenants` and `trunks` (lists, null when empty) to `minute_aggregate`: the sets of the calls that a row counts.

## Non-INVITE transaction

Table `calls.non_invite_tx`: `day`, `tx_uuid`, `start_at`, `end_at` (null without a final response), `node_id`, `method` ≤ 32, `final_status` (null), `src_ip`, `src_port`, `dst_ip`, `dst_port`, `from_uri`, `to_uri`, `messages` (int), `dict_id`, `block` (messages as captured). Primary key `(day, tx_uuid)`; indexes `start_at` and `src_ip`.

## Storage day

Table `ops.storage_day`, one row per data type and day. Written by maintenance, except `min_start` and `max_start`, the only columns the writer may update.

| Field | Type | Rule |
|---|---|---|
| `type` | enum | `call`, `detail` (with additions), `minute`, `non_invite`, `non_invite_tx`; 006 adds `quality_minute` and `finding_ack`, which has the retention of `call`; its quarters are dropped with `minute`; 007 adds `leg_link`, also with the retention of `call` |
| `day` | date | Unique with `type` |
| `state` | enum | See below |
| `origin` | enum | `live`, `rehydrated` |
| `min_start`, `max_start` | time, null | Start times stored in this day; `call` only |
| `rows`, `bytes` | int, null | Measured when frozen |
| `prepared_at`, `frozen_at`, `archived_at`, `dropped_at` | time, null | |
| `archive_checksum` | 32 bytes, null | Content checksum of the manifest; for `detail`, the SHA-256 of those of its two tables |
| `archive_entry` | JSON text, null | What the manifest says of this type, by table; a later upload of another type keeps it |
| `expires_at` | time, null | Rehydrated days only |
| `drop_reason` | enum, null | `retention`, `early`, `expired_rehydration` |

```text
prepared ──(first day reached)──> open ──(complete)──> complete ──freeze──> frozen ──upload confirmed──> archived
   any stored state ──(retention, early drop)──> dropped ──(rehydrate)──> rehydrated ──(expiry)──> dropped
```

- `open` and `complete` are computed from the clock and not stored. A live day that is not complete is never dropped.
- With the archive on and archive-before-drop, only `archived` may go to `dropped` for the selected types.
- `dropped` rows stay as history for 13 months, so a reader can tell "expired" from "never stored" and whether the archive has the day.

## Storage job

Table `ops.storage_job`: `id`, `kind` (`migrate`, `prepare`, `drop`, `freeze`, `archive`, `rehydrate`, `backup`, `restore`), `type`, `day`, `started_at`, `ended_at`, `result` (`ok`, `failed`), `code`, `rows`, `bytes`. The newest 10,000 are kept: this operational table may delete.

## Schema version

Table `ops.schema_version`: `version` (unique), `name`, `applied_at`, `binary_version`.

## Sink records (changes to 002)

| Record | Change |
|---|---|
| `CallRecord` | New `Day` and the summary fields of R-12 |
| `LateAddition` | New `Day` and `DetailDictID` |
| `AggregateRows` | None |
| `NonInviteTx` | New record |
| `QualityRows` | New record of 006: statistics by trunk, destination and node |

## Archive manifest

JSON, `<prefix>/v1/manifest/day=YYYY-MM-DD.json`, written last. Schema in [contracts/archive-layout.md](./contracts/archive-layout.md).

## Backup

A tar file, optionally encrypted. Entries in [contracts/backup-format.md](./contracts/backup-format.md).

## Bounds

| Bound | Default | Key | When reached |
|---|---|---|---|
| Records per batch | 500 | `writeq.batch` | Next batch |
| Stored data | 10 % free, or a maximum size | `storage.disk.*` | Writes pause (AZ-1210) or the oldest day is dropped |
| Days per type | retention | `storage.retention.*` | Drop |
| Days prepared ahead | 7 | `storage.maintenance.prepare_days` | – |
| Detail block, compressed / decoded | 16 MiB / 64 MiB | fixed | Stored with an absent block, read as `detail_too_large`, and counted / unreadable (AZ-1220) |
| Rows per list | 1,000 | fixed | Cursor |
| Read time | 5 s | `storage.read_timeout` | Error |
| Reader connections | 4 | `storage.postgres.reader_connections` | Wait until the read timeout |
| Open SQLite files | 16 | fixed | Oldest idle one closed |
| Open non-INVITE transactions | 10,000 per shard | fixed | Oldest stored as it is |
| Non-INVITE transactions per day | 1,000,000 | `storage.non_invite_tx.max_per_day` | Only counted |
| Archive memory | 2 parts of 16 MiB, one row group of 64 MiB | fixed | The upload waits |
| Archive file | 1 GiB | fixed | Next part file |
| Manifest | 4 MiB | fixed | Refused |
| Storage jobs | 10,000 | fixed | Oldest deleted |
