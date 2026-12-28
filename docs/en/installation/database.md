---
title: Database
section: 4
status: complete
---

# Database

The collector stores closed calls in PostgreSQL 14 or newer. No extension is needed. For a single small host without a database server, see [Standalone mode](standalone.md).

## Roles

Aztarn uses three roles, so that the connection that stores calls cannot erase them:

| Role | Can | Used by |
|---|---|---|
| `aztarn_writer` | Add call data. It cannot read, change or delete it | The write queue of the collector |
| `aztarn_reader` | Read | Reads of stored calls |
| `aztarn_maintenance` | Owns the database: migrations, preparing and dropping days, archive, backup and restore | The daily maintenance |

Create them once, as a superuser, in `psql`:

```sql
CREATE ROLE aztarn_maintenance LOGIN;
CREATE ROLE aztarn_writer LOGIN;
CREATE ROLE aztarn_reader LOGIN;
CREATE DATABASE aztarn OWNER aztarn_maintenance ENCODING 'UTF8' TEMPLATE template0;
REVOKE ALL ON DATABASE aztarn FROM PUBLIC;
GRANT CONNECT ON DATABASE aztarn TO aztarn_writer, aztarn_reader;
```

Then give each role a password with `\password`, which does not leave it in the history or in the log of the server:

```text
\password aztarn_maintenance
\password aztarn_writer
\password aztarn_reader
```

The tables and the rights on them are created by the migrations, when the collector starts for the first time. With other role names, set `storage.postgres.roles.writer` and `storage.postgres.roles.reader`.

## Credentials

Each role has its own connection string, in a file with mode 0600 that belongs to the service user, or in an environment variable:

```yaml
storage:
  postgres:
    writer: {dsn_file: /etc/aztarn/db-writer}
    reader: {dsn_file: /etc/aztarn/db-reader}
    maintenance: {dsn_file: /etc/aztarn/db-maintenance}
  disk:
    path: /var/lib/postgresql
```

```text
postgres://aztarn_writer:PASSWORD@127.0.0.1:5432/aztarn
```

The files are read again for every new connection, so a password can be changed without a restart. The connection strings do not appear in the log, the status or the diagnostic bundle.

`storage.disk.path` is any path on the volume of the database that the collector can see. If the database is on another host, set `storage.disk.max_bytes` instead. One of the two is required; see [Retention and archive](../administration/retention.md#the-disk-limit).

## Check the connection

```bash
sudo aztarn storage check
```

It connects with each role and compares its rights with the expected ones, shows the schema version, and the limits of the disk. It exits with 0 when every check passed.

## A database on another host

- The connection must be encrypted and verify the server: add `sslmode=verify-full` and, for a private authority, `sslrootcert=/etc/aztarn/db-ca.pem`. Without it the configuration is refused. `storage.postgres.allow_insecure_tls: true` accepts the connection anyway; use it only on a network that you trust.
- Set `storage.disk.max_bytes`, because the collector cannot measure the free space of that host.
- Connect directly, or through a pooler in *session* mode. A pooler in **transaction mode does not work** for the writer: the lock that keeps a second collector out belongs to its session.
- The collector uses one connection for writing, up to `storage.postgres.reader_connections` (4) for reading, and one for maintenance while it works. While a [deep search](../user-guide/deep-search.md) works it uses one more, or up to four when `deep_search.cpu_cores` is above one.

## Keep the maintenance credential out of the service

With all three credentials, the service does its maintenance itself. If a taken-over collector must not be able to erase history, leave `storage.postgres.maintenance` out of its configuration and run the maintenance as another user:

```ini
# /etc/systemd/system/aztarn-maintain.service
[Unit]
Description=Aztarn storage maintenance
After=network-online.target

[Service]
Type=oneshot
User=aztarn-maintain
ExecStart=/usr/local/bin/aztarn storage maintain --config /etc/aztarn/collector.yaml --maintenance-dsn-file /etc/aztarn-maintain/dsn
NoNewPrivileges=true
```

```ini
# /etc/systemd/system/aztarn-maintain.timer
[Unit]
Description=Aztarn storage maintenance

[Timer]
OnCalendar=*-*-* 03:30
Persistent=true

[Install]
WantedBy=timers.target
```

- The user of the timer must be able to read the configuration, and with the archive enabled also its credentials.
- Run it once before the first start: until then the collector stops with AZ-1203, because the tables do not exist. After an upgrade with migrations the same applies.
- The collector watches the result. If fewer than 2 days are prepared (AZ-1211), or an expired day is still there after 48 hours (AZ-1216), it records an event.
- [Early dropping](../administration/retention.md#early-dropping) then happens only when the timer runs. If you enable it, run the timer every hour (`OnCalendar=hourly`).

## What a crash can lose

By default a batch is confirmed before the server has written it to its disk (`storage.postgres.async_commit: true`):

| What stops | What is lost |
|---|---|
| The collector, or its connection | Nothing that was confirmed. Calls in progress and calls in the write queue are lost if the collector is killed; a normal stop closes and stores them |
| The database server or its host, by a crash or a power failure | Up to three times `wal_writer_delay` of the server, 0.6 s by default |

The database stays consistent in every case. With `async_commit: false` every batch waits for the disk and nothing confirmed is lost; it costs a disk flush per batch.

While the database does not answer, the collector keeps running: closed calls wait in the write queue (`writeq.max_bytes`) and are stored once when it is back.

## Restore the rights

If `aztarn storage check` reports a difference (AZ-1205), for example after somebody granted rights by hand, connect to the database as `aztarn_maintenance` and run:

```sql
GRANT USAGE ON SCHEMA calls, ops TO aztarn_writer, aztarn_reader;
REVOKE CREATE ON SCHEMA calls, ops FROM PUBLIC, aztarn_writer, aztarn_reader;
REVOKE ALL ON ALL TABLES IN SCHEMA calls, ops FROM PUBLIC, aztarn_writer, aztarn_reader;
GRANT INSERT ON calls.call, calls.call_detail, calls.call_addition, calls.minute_aggregate,
  calls.non_invite_aggregate, calls.non_invite_tx, calls.quality_minute, calls.quality_quarter,
  calls.finding_ack, calls.leg_link TO aztarn_writer;
GRANT SELECT ON ops.schema_version, ops.storage_day, ops.storage_job TO aztarn_writer;
GRANT UPDATE (min_start, max_start) ON ops.storage_day TO aztarn_writer;
GRANT SELECT ON calls.call, calls.call_detail, calls.call_addition, calls.minute_aggregate,
  calls.non_invite_aggregate, calls.non_invite_tx, calls.quality_minute, calls.quality_quarter,
  calls.finding_ack, calls.leg_link TO aztarn_reader;
GRANT SELECT ON ops.schema_version, ops.storage_day, ops.storage_job TO aztarn_reader;
```

## See also

- [Database tuning for small hosts](../operations/database-tuning.md)
- [Backup and restore](../operations/backup-and-restore.md)
- [Storage troubleshooting](../operations/storage-troubleshooting.md)
