---
title: Storage troubleshooting
section: 8
status: complete
---

# Storage troubleshooting

Start with these three:

```bash
sudo aztarn storage check
sudo aztarn collector status
journalctl -u aztarn-collector --since "1 hour ago" | grep AZ-12
```

`storage check` connects as the collector does and works also while the collector is stopped. Its messages name the role, the host and the reason, never a password.

## The collector does not start

| Code | What was found | What to do |
|---|---|---|
| AZ-1201 | The storage does not answer or cannot be used | Read the reason in the message: no connection, a rejected password, a host without `sslmode=verify-full`, or a data directory that is missing or has another mode than 0700. The service tries again by itself |
| AZ-1202 | The schema is newer than the binary | A newer version ran here. Install it again, or see [Go back to the previous version](upgrade.md#go-back-to-the-previous-version) |
| AZ-1203 | Migrations are pending and the service may not apply them | Run `aztarn storage maintain` with the maintenance credential |
| AZ-1204 | Another collector writes to this storage | Stop the other one. After a lost connection, the database can take up to a minute to notice that the old session ended |
| AZ-1205 | The rights of a role differ | The message lists them. Run the script in [Restore the rights](../installation/database.md#restore-the-rights) |
| AZ-1206 | A migration failed | Nothing of it was applied. The message has the cause, often a full disk or a lock held by a long query |

## Calls are not stored

| Code or sign | What was found | What to do |
|---|---|---|
| AZ-1210 | Writes are paused: the free space or the stored size reached its limit | Free space, or shorten a retention and reload. Writes resume within a minute. See [The disk limit](../administration/retention.md#the-disk-limit) |
| AZ-1210 with the reason `not_measured` | No limit can be measured, so nothing would protect the disk | Check that the service user can see `storage.disk.path` |
| AZ-1160 | The database does not answer; calls wait in the write queue | Look at the database. Calls are stored once when it is back |
| AZ-1161 | The write queue was full and the oldest records were dropped | `collector_drops_total` has the number. Compare `collector_write_seconds` with the calls per second; raise `writeq.max_bytes` for longer interruptions |
| `collector_storage_redirected_total` grows | Calls are stored under another day than the one in which they started | With `implausible_time`, look at the clock of the node. The other reasons are calls that arrived very late |

## Days are not prepared, dropped or archived

| Code | What was found | What to do |
|---|---|---|
| AZ-1211 | Fewer than 2 coming days are prepared | Check the maintenance credential, or the timer of `aztarn storage maintain`. Without a prepared day, its calls cannot be stored |
| AZ-1212 | A step failed; the message names it and the day | The next run tries again. If it repeats, look for a query that has been open for hours: a day cannot be dropped while it is read |
| AZ-1213 | The upload of a day failed | The log has the answer of the service: `AccessDenied` is a missing right, `SignatureDoesNotMatch` a wrong key or a clock that is off by minutes. The day stays stored and is tried again |
| AZ-1214 | A day was dropped before its retention | Early dropping is on and the disk limit was reached. Shorten the retention or add disk |
| AZ-1215 | A day was dropped without a confirmed upload | `storage.archive.before_drop` is off. Turn it on to keep days until they are uploaded |
| AZ-1216 | Maintenance is overdue | The timer of the separate command does not run or fails: `systemctl status aztarn-maintain.service` |

`aztarn storage days` shows the state of each day. "Waiting" days are past their retention and wait for their upload.

## A call opens without its messages

| What you see | Meaning |
|---|---|
| Detail expired | The retention of `details` ended before that of `calls`. If the day was archived, [bring it back](../administration/archive.md#bring-a-day-back) |
| Detail not stored because of its size | The call had more than 16 MiB of compressed detail; `collector_drops_total{reason="detail_too_large"}` counts them |
| AZ-1220 | The detail is damaged, or a newer version wrote it. The summary still opens |

## Archive, backup and restore

| Code | What was found | What to do |
|---|---|---|
| AZ-1230 | The day is not in the archive, or there are no credentials to read it | Check the day with `aztarn storage days`, and the `read_*` keys of `storage.archive` |
| AZ-1231 | An archived file does not match its manifest | Nothing was loaded. If the bucket keeps versions, restore the earlier one |
| AZ-1232 | There is not enough space to bring the day back | Free space, or choose fewer types with `--types` |
| AZ-1240 | The backup could not be completed | No file was left. Often the destination is full, or the maintenance credential is missing |
| AZ-1241 | The target of the restore holds data | Use an empty installation, or `--replace` |
| AZ-1242 | The backup is damaged or incomplete, or the key does not match | Nothing was changed. Try the right key, then another copy |
| AZ-1243 | The backup is from a newer version | Restore with that version or a later one |

## Reads are slow or end with a time limit

A read ends after `storage.read_timeout` (5 s). Compare `collector_storage_read_seconds` with the load of the disk, and see [Database tuning](database-tuning.md).
