---
title: Standalone mode
section: 4
status: complete
---

# Standalone mode

`aztarn standalone` is the collector with its storage in local SQLite files. One process on one host receives agents and HEP, shows calls live and keeps the history. It needs no database server.

## When to choose it

| | Standalone | Collector with PostgreSQL |
|---|---|---|
| Services to run | One | Two |
| Suits | A small PBX or one site, a laboratory, a first look | Many calls per second, long retention, several readers |
| Default retention of calls and details | 7 days | 30 and 15 days |
| Separate database roles | No: whoever controls the service user controls the data | Yes |
| Each batch is safe on the disk before it is confirmed | Yes | Optional |

Agents, HEP sources, retention, archive, backup and limits work the same. Data does not move from one storage to the other: a backup restores only into the same kind.

## Install

```bash
sudo install -m 0755 aztarn /usr/local/bin/aztarn
sudo useradd --system --no-create-home --shell /usr/sbin/nologin aztarn
sudo install -d -m 0750 -o root -g aztarn /etc/aztarn
sudo install -d -m 0755 -o aztarn -g aztarn /var/lib/aztarn
sudo install -d -m 0700 -o aztarn -g aztarn /var/lib/aztarn/collector /var/lib/aztarn/data
```

Write `/etc/aztarn/standalone.yaml`. The keys are those of the [collector configuration](collector-configuration.md); only some defaults differ:

```yaml
agents:
  listen: ":9060"
  server_names: [collector.example.com]
state:
  dir: /var/lib/aztarn/collector
storage:
  retention:
    calls: 14d
    details: 7d
```

```bash
aztarn standalone --check-config
```

## Run as a service

```ini
[Unit]
Description=Aztarn standalone
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
User=aztarn
Group=aztarn
ExecStart=/usr/local/bin/aztarn standalone run
ExecReload=/bin/kill -HUP $MAINPID
RuntimeDirectory=aztarn
StateDirectory=aztarn/collector aztarn/data
StateDirectoryMode=0700
NoNewPrivileges=true
MemoryMax=2G
TimeoutStopSec=45
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

The commands of the collector work as they are: `aztarn collector status`, `aztarn collector token create` and the others. `aztarn storage`, `aztarn backup`, `aztarn restore` and the `verify` commands of the [audit](../security/audit-log.md#verify-them) use `/etc/aztarn/standalone.yaml` by themselves when the host has no `collector.yaml`; otherwise add `--standalone`.

## The first administrator

```bash
sudo aztarn collector user create-admin ana
```

Open the address of the collector (`http://127.0.0.1:9063` on the host itself) and sign in with the password that the command shows: it asks for one of your own and for a second factor. Then add the others in [Users and roles](../administration/users-and-roles.md).

## The data directory

`storage.sqlite.dir` (`/var/lib/aztarn/data`) has one file per day and type, and `ops.db` with the list of days:

```text
ops.db
calls-2026-12-20.db
details-2026-12-20.db
aggregates-2026-12-20.db
```

- It must have mode 0700, and be on a local disk: SQLite does not work reliably on network file systems.
- Do not copy or delete the files by hand while the service runs. Use `aztarn backup`, and a shorter retention to free space.
- Writes pause when the volume has less than 10 % free (`storage.disk.min_free_pct`); see [Retention and archive](../administration/retention.md#the-disk-limit).
- The service does its own maintenance. `aztarn storage maintain` works only while it is stopped.
