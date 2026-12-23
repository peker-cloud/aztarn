---
title: Archive in S3
section: 7
status: complete
---

# Archive in S3

Aztarn can upload each complete day to an S3-compatible bucket, as Parquet files that other programs can read. The archive is off by default, and nothing is sent anywhere until you enable it.

## Prepare the bucket

1. Create a bucket that is not public. The files hold phone numbers, addresses and SIP messages.
2. Create credentials that can only write below the prefix:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [{
       "Effect": "Allow",
       "Action": ["s3:PutObject", "s3:AbortMultipartUpload"],
       "Resource": "arn:aws:s3:::example-archive/aztarn/*"
     }]
   }
   ```

   Add `s3:PutObjectTagging` if you use `object_tags`. Aztarn never lists or deletes, and needs no right to.

3. Add a lifecycle rule that removes unfinished uploads, which a connection that ends can leave behind, and one that deletes or moves old days if you want that:

   ```json
   {
     "Rules": [
       {"ID": "unfinished", "Status": "Enabled", "Filter": {"Prefix": "aztarn/"},
        "AbortIncompleteMultipartUpload": {"DaysAfterInitiation": 3}},
       {"ID": "expire", "Status": "Enabled", "Filter": {"Prefix": "aztarn/v1/"},
        "Expiration": {"Days": 730}}
     ]
   }
   ```

## Enable it

```yaml
storage:
  archive:
    enabled: true
    endpoint: https://s3.example.com
    region: eu-example-1
    bucket: example-archive
    prefix: aztarn
    access_key_file: /etc/aztarn/s3-access-key
    secret_key_file: /etc/aztarn/s3-secret-key
```

Reload the collector. The next daily maintenance uploads every complete day that is still stored, oldest first. To start at once with a separate maintenance credential, run `aztarn storage maintain`.

- **`path_style: true`** is needed by services that do not use the bucket as a host name.
- **`types`** selects what is uploaded: by default `calls`, `details` and `minute_aggregates`.
- **`before_drop`** (on by default) keeps a day, even past its retention, until its upload is confirmed. Uploads that fail for weeks therefore fill the disk; the status shows how many days wait, and AZ-1213 is recorded for each failed one.
- **`object_tags`** sets tags, for lifecycle rules that select by tag.
- **Memory**: about 32 MiB of upload parts and one group of rows. With `spool_dir`, the parts wait in that directory instead.

`collector_archive_pending_age_seconds` is the age of the oldest complete day that is not uploaded; alert on it if you depend on the archive.

## What is in the bucket

```text
aztarn/v1/calls/day=2026-12-20/part-0000.parquet
aztarn/v1/details/day=2026-12-20/part-0000.parquet
aztarn/v1/additions/day=2026-12-20/part-0000.parquet
aztarn/v1/minute_aggregates/day=2026-12-20/part-0000.parquet
aztarn/v1/manifest/day=2026-12-20.json
aztarn/v1/schema/call.v1.proto
```

- The manifest is written last. **A day without a manifest is not complete**: do not read it.
- It has the number of rows, and the size and SHA-256 of every file.
- A type without rows that day has no files.
- Times are UTC, addresses are text, and an absent value is null.
- `details` and `additions` hold the SIP messages and measurements of a call as a Protobuf message, described by `call.v1.proto`. No key or dictionary of Aztarn is needed.

The layout is a public format. A change that would stop readers from working gets another directory than `v1`.

## Query it with another program

Any engine that reads Parquet works. With DuckDB, for example, calls per day and final status:

```sql
SELECT day, final_status, count(*) AS calls
FROM read_parquet('s3://example-archive/aztarn/v1/calls/day=*/*.parquet', hive_partitioning = true)
WHERE day BETWEEN '2026-12-01' AND '2026-12-31'
GROUP BY day, final_status
ORDER BY day, calls DESC;
```

The condition on `day` keeps the engine from reading the other days. The program needs credentials that can read and list; use others than those of Aztarn.

## Bring a day back

To see an archived day in Aztarn again, with its ladders, load it for a while. This needs credentials that can read (`s3:GetObject`), which the daily archive does not use:

```yaml
storage:
  archive:
    read_access_key_file: /etc/aztarn/s3-read-access-key
    read_secret_key_file: /etc/aztarn/s3-read-secret-key
```

```bash
sudo aztarn storage rehydrate 2026-11-03
sudo aztarn storage rehydrate 2026-11-03 --types calls,details --ttl 48h
```

- It works while the collector runs, on PostgreSQL and SQLite.
- Every file is compared with the manifest, and the loaded rows with the checksum made at the upload. Nothing can be read before all checks passed.
- Types that are still stored stay as they are; only the missing ones are loaded.
- The day is dropped again after `--ttl`, by default `storage.retention.rehydrated` (7 days).
- It is written to the [audit files](../security/audit-log.md) first.

| Exit code | Meaning |
|---|---|
| 0 | The day can be read |
| 1 | It could not be loaded; an altered file is AZ-1231 |
| 8 | The day is not in the archive, or there are no read credentials (AZ-1230) |
| 9 | The audit record could not be written; nothing was done |
| 11 | There is not enough space (AZ-1232): choose fewer types |

You can leave the read credentials out of the host and put the files there only for the time of the command.
