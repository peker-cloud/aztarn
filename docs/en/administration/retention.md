---
title: Retention and archive
section: 7
status: complete
---

# Retention and archive

Aztarn keeps each type of data for its own time and then removes whole days. Removing a day drops a table, or deletes a file with SQLite; it does not delete rows one by one, so it costs almost nothing.

## How long each type is kept

| Data | Key under `storage.retention` | Default | Standalone |
|---|---|---|---|
| Call summaries: one row per call, what a search uses | `calls` | 30 d | 7 d |
| Call details: SIP messages, RTP and RTCP measurements | `details` | 15 d | 7 d |
| Counts of calls per minute | `minute_aggregates` | 396 d | 90 d |
| Quality and calls in progress, per minute | `quality_minute` | 30 d | 30 d |
| The same per quarter of an hour | `minute_aggregates` | 396 d | 90 d |
| Counts of messages outside calls | `non_invite_aggregates` | 7 d | 7 d |
| Transactions outside calls, stored in full | `non_invite_tx` | 3 d | 3 d |
| Days brought back from the archive | `rehydrated` | 7 d | 7 d |

```yaml
storage:
  retention:
    calls: 60d
    details: 10d
```

- After `details` ends, the call still appears with its summary, and says that its detail expired.
- `details` cannot be longer than `calls`.
- Days are UTC days. A call belongs to the day in which it started.
- A day is removed only when it is **complete**: no call that started in it can still close. That is about 25 hours after its end, so with a retention of 1 day, data stays a little longer than that.
- `storage.retention.audit` is how long the [administrative record](../security/audit-log.md#how-long-they-are-kept) is kept.

Change the keys and reload with `systemctl reload aztarn-collector`. **A shorter retention removes the expired days at once.** The change is written to the [audit files](../security/audit-log.md) first; if that fails, the reload is refused.

## See what is stored

```bash
sudo aztarn storage days
sudo aztarn storage days --json
```

It lists each day and type with its state, rows, size and archive. `aztarn collector status` has the summary.

| State | Meaning |
|---|---|
| `prepared` | A coming day that is ready to receive calls |
| `open` | Calls of this day are still being stored |
| `complete` | No more calls can arrive; the next maintenance freezes it |
| `frozen` | The day does not change any more, and its rows are counted |
| `archived` | Its upload is confirmed |
| `dropped` | Removed. The entry stays for 13 months, so that "expired" and "never stored" can be told apart |

## Maintenance

The service prepares the next 7 days and removes what expired, every 10 minutes when something is due. At `storage.maintenance.at` (03:30, local time) it also freezes the days that are complete and uploads them if the [archive](archive.md) is enabled. Choose an hour with few calls.

The same work can run as a separate command and another user, so that the service has no right to erase: see [Keep the maintenance credential out of the service](../installation/database.md#keep-the-maintenance-credential-out-of-the-service).

```bash
aztarn storage maintain --maintenance-dsn-file /etc/aztarn-maintain/dsn
```

It exits with 0 when everything due was done, with 1 when a step failed (the next run tries again), and with 10 when another run is in progress. With SQLite the service always does its own maintenance, and the command works only while it is stopped.

## The disk limit

Aztarn stops storing calls before the disk is full. With PostgreSQL one of these limits is required; with SQLite the volume of the data directory is always watched:

| Key | Limit |
|---|---|
| `storage.disk.path` with `storage.disk.min_free_pct` (10) | Free space of the volume that holds this path |
| `storage.disk.max_bytes` | Size of the stored data, for a database on another host |

At the limit, writes pause and AZ-1210 is recorded with the measured value and the limit. Live calls continue, and closed calls wait in the write queue. When the queue is full, the oldest are dropped and counted. Writes resume by themselves within a minute after there is space.

To make space, shorten a retention and reload.

### Early dropping

With `storage.disk.early_drop: true`, the oldest day is dropped at the limit instead of pausing: details first, then summaries, until there is space or only `storage.disk.early_drop_min_days` (3) remain. Each drop is recorded (AZ-1214). It is off by default, because it removes data before the time you configured.

If the archive is enabled, a day that is not uploaded yet is not dropped early either.

## Keep more than the retention

- The [archive](archive.md) uploads complete days to an S3-compatible bucket, and can bring one back.
- [`aztarn backup --with-calls`](../operations/backup-and-restore.md) copies everything stored now.
