# Contract: Archive Layout (version 1)

Public format: external engines may rely on it. A change that breaks readers gets a new version directory.

```text
<prefix>/v1/calls/day=2026-12-20/part-0000.parquet
<prefix>/v1/details/day=2026-12-20/part-0000.parquet
<prefix>/v1/additions/day=2026-12-20/part-0000.parquet      (with details)
<prefix>/v1/minute_aggregates/day=…, non_invite_aggregates/day=…, non_invite_tx/day=…
<prefix>/v1/manifest/day=2026-12-20.json                    (written last)
<prefix>/v1/schema/call.v1.proto                            (Protobuf schema of the detail column)
```

- A day without a manifest is not complete and must not be read.
- Columns have the names and meaning of [data-model.md](../data-model.md). Times are UTC timestamps in microseconds, addresses are text, UUIDs are the UUID logical type, lists are Parquet lists. Absent values are null.
- `details.detail` is an uncompressed `call.v1.CallDetail`; `additions.detail` a `call.v1.LateAddition`. No Aztarn dictionary is needed to read them.
- Rows are sorted by `start_at` in `calls`, `minute` in aggregates and `call_uuid` in details.
- Files are at most 1 GiB, with row groups of at most 64 MiB before compression.

## Manifest

```json
{"v": 1, "day": "2026-12-20", "created_at": "2026-12-22T03:31:40Z", "aztarn": "dev", "schema": 1,
 "types": {"calls": {"rows": 2400000, "content_sha256": "…",
   "files": [{"key": "v1/calls/day=2026-12-20/part-0000.parquet", "bytes": 734003200, "rows": 2400000, "sha256": "…"}]}}}
```

- `content_sha256` is computed over the rows in primary key order: for each column in the order of the data model, a length (4 bytes, big endian; `ffffffff` for null) and the value in its canonical form. It is equal before the archive and after rehydration.
- `key` is relative to the prefix. A reader refuses keys outside `v1/`, more than 4 MiB of manifest, unknown versions, and files whose size or checksum differ.

## Rights

| Job | Needs |
|---|---|
| Archive | `s3:PutObject`; `s3:AbortMultipartUpload` recommended; `s3:PutObjectTagging` with `object_tags` |
| Rehydration | `s3:GetObject`, with other credentials |

A day that has to be uploaded again overwrites the same keys, and the manifest again comes last. On a bucket that refuses overwriting, the job reports AZ-1213 with the answer of the service.
