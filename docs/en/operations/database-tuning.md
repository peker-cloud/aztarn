---
title: Database tuning for small hosts
section: 8
status: complete
---

# Database tuning for small hosts

PostgreSQL works with its default settings: the numbers in [Capacity planning](capacity.md) were measured with them. This page lists what helps on a host of 2 vCPU and 4 GB that also runs the collector.

## Starting values

These values follow from how Aztarn uses the database: one connection that adds batches, few reads, and days that never change once they are complete. They are a starting point, not a measurement; compare `collector_write_seconds` before and after.

```ini
# /etc/postgresql/17/main/conf.d/aztarn.conf
shared_buffers = 512MB
effective_cache_size = 2GB
maintenance_work_mem = 128MB
max_connections = 30

checkpoint_timeout = 30min
max_wal_size = 4GB
wal_compression = on

random_page_cost = 1.1
jit = off
```

| Setting | Why |
|---|---|
| `shared_buffers`, `effective_cache_size` | Leave memory for the collector, whose unit has a limit of its own |
| `maintenance_work_mem` | Used when a day is frozen, once |
| `max_connections` | The collector uses at most 7, or 10 when `deep_search.cpu_cores` is above one; the rest is for you and your tools |
| `checkpoint_timeout`, `max_wal_size` | The setting with the largest effect. Numbers and addresses arrive in random order, and after each checkpoint PostgreSQL writes every touched index page in full to the write-ahead log. With 30 minutes instead of 5 this happens six times less often. The estimate for a full day of 2.4 million calls falls from 6 MB/s to 2 MB/s. The price is a longer recovery after a crash, and up to `max_wal_size` more disk |
| `wal_compression` | Makes those full pages smaller, for a little CPU |
| `random_page_cost` | For SSD and NVMe disks. Leave the default on rotating disks |
| `jit` | Reads here are short; compiling them costs more than it saves |

`shared_buffers` and `max_connections` need a restart of PostgreSQL.

## What you do not need to set

- **Autovacuum** can keep its defaults. No row is updated or deleted, and each complete day is frozen once, at `storage.maintenance.at`. Do not turn autovacuum off: it protects the small operational tables and the current day.
- **`synchronous_commit`** is set by the collector for its own connection, with `storage.postgres.async_commit`. The database can keep `on` for everything else.
- **`fsync` and `full_page_writes`** must stay on. Without them, a power failure can damage the database.
- **Indexes** are fixed. An index of your own on `calls.call` makes every write slower; use an [archive](../administration/archive.md) for other questions.

## The disk

- The write-ahead log and the tables share the volume by default. `storage.disk.min_free_pct` must leave room for `max_wal_size`: 10 % of a 60 GB volume does.
- Replication slots and archived logs that nobody reads keep write-ahead log forever. They are not part of `collector_storage_bytes`; look at `pg_wal` if the free space falls while the stored size does not grow.

## What to watch

| Measurement | Meaning |
|---|---|
| `collector_write_seconds` | Time of one batch, with the network |
| `collector_write_queue_bytes` | Stays near 0. Growth over several minutes means that the database is slower than the calls that close |
| `collector_storage_job_seconds{kind="freeze"}` | Duration of the daily work |
| `collector_storage_read_seconds` | Duration of reads |
