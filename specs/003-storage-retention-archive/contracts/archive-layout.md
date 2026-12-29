# Contract: Archive Layout (version 1)

Public format: external engines may rely on it. A change that breaks readers gets a new version directory. A new column that can be null does not: it goes after the others, and files written before it do not have it.

```text
<prefix>/v1/calls/day=2026-12-20/part-0000.parquet
<prefix>/v1/details/day=2026-12-20/part-0000.parquet
<prefix>/v1/additions/day=2026-12-20/part-0000.parquet      (with details)
<prefix>/v1/minute_aggregates/day=…, non_invite_aggregates/day=…, non_invite_tx/day=…
<prefix>/v1/manifest/day=2026-12-20.json                    (written last)
<prefix>/v1/schema/call.v1.proto                            (Protobuf schema of the detail column)
```

- A day without a manifest is not complete and must not be read.
- A type without rows on that day is in the manifest with `"rows": 0` and no files.
- Columns have the names and meaning of [data-model.md](../data-model.md), without `day` (it is in the path) and with `detail` in place of `dict_id` and `block`. Times are UTC timestamps in microseconds, addresses are text, UUIDs are the UUID logical type, lists are Parquet lists. Absent values are null.
- `details.detail` and `non_invite_tx.detail` are an uncompressed `call.v1.CallDetail`; `additions.detail` a `call.v1.LateAddition`. No Aztarn dictionary is needed to read them.
- Rows are sorted by `start_at` in `calls` and `non_invite_tx`, `minute` in aggregates, `call_uuid` in details and `addition_uuid` in additions.
- Files are at most 1 GiB, with row groups of at most 64 MiB before compression.

## Manifest

`types` has an entry for each table of the uploaded types; `details` and `additions` always come together. `schema` is the version of `call.vN`. Uploading another type of the same day later writes a new manifest that keeps the earlier entries.

```json
{"v": 1, "day": "2026-12-20", "created_at": "2026-12-22T03:31:40Z", "aztarn": "dev", "schema": 1,
 "types": {"calls": {"rows": 2400000, "content_sha256": "…",
   "files": [{"key": "v1/calls/day=2026-12-20/part-0000.parquet", "bytes": 734003200, "rows": 2400000, "sha256": "…"}]}}}
```

- `content_sha256` is computed over the rows in primary key order: for each column in the order of the data model, a length (4 bytes, big endian; `ffffffff` for null) and the value in its canonical form: 16 bytes for a UUID; 8 bytes, big endian, for an integer or a time in microseconds; 1 byte for a boolean; UTF-8 for text, addresses and JSON; the uncompressed message for `detail`; for a list, each element as length and text. It is equal before the archive and after rehydration. The checksum of files without the newer columns does not cover them. Since 006, `calls` has `trunk_out`, `mos_estimated`, `media_class`, `count_node`, `destination` and `findings`. Since 008, `calls` has `tenant_out`, and `minute_aggregates` has `tenants` and `trunks`.
- `key` is relative to the prefix. A reader refuses keys outside `v1/`, more than 4 MiB of manifest, unknown versions, and files whose size or checksum differ.

## Rights

| Job | Needs |
|---|---|
| Archive | `s3:PutObject`; `s3:AbortMultipartUpload` recommended; `s3:PutObjectTagging` with `object_tags` |
| Rehydration | `s3:GetObject`, with other credentials |

A day that has to be uploaded again overwrites the same keys, and the manifest again comes last. On a bucket that refuses overwriting, the job reports AZ-1213 with the answer of the service.
