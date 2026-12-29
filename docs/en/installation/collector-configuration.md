---
title: Collector configuration
section: 4
status: complete
---

# Collector configuration

The collector reads one YAML file, by default `/etc/aztarn/collector.yaml`. Unknown keys are refused, so a typing mistake is reported instead of ignored. The full list of keys, with types, defaults and reload behavior, is generated from the code in the [configuration reference](../reference/configuration.md).

## A first configuration

```yaml
agents:
  listen: ":9060"
  server_names: [collector.example.com]
state:
  dir: /var/lib/aztarn/collector
storage:
  postgres:
    writer: {dsn_file: /etc/aztarn/db-writer}
    reader: {dsn_file: /etc/aztarn/db-reader}
    maintenance: {dsn_file: /etc/aztarn/db-maintenance}
  disk:
    path: /var/lib/postgresql
hep:
  listen:
    udp: 192.0.2.5:9064
  sources:
    - name: edge-proxy
      addresses: [192.0.2.10/32]
      node_ids: [2001]
      key_file: /etc/aztarn/hep-edge-proxy.key
```

- **`agents.server_names`** are the names in the certificate the collector presents to agents. Each agent's `collector.server_name` must be one of them. The default is the host name.
- **`state.dir`** holds the internal CA, the enrolled nodes, the tokens and the audit files. It must exist, belong to the service user and have mode 0700; otherwise the collector does not start (AZ-1101). Back it up: without its CA, every agent has to enroll again.
- **`storage`** says where closed calls go. The three connection strings and one disk limit are required with PostgreSQL; [Database](database.md) has the steps. A host without a database server uses [standalone mode](standalone.md).
- **`hep`** is optional. No HEP port opens without an address and at least one source; see [HEP sources](hep-sources.md).

```bash
sudo install -d -m 0700 -o aztarn -g aztarn /var/lib/aztarn/collector
```

## Environment variables

Every key can be set with an environment variable: `AZTARN_COLLECTOR_` followed by the key path in upper case, with dots replaced by underscores. The environment has priority over the file.

```bash
AZTARN_COLLECTOR_LIMITS_ACTIVE_CALLS=30000
```

HEP keys never go in the file: `key_env` names a variable and `key_file` names a file with mode 0600.

## Check a file

```bash
aztarn collector --check-config --config /etc/aztarn/collector.yaml
```

The command exits with 0 when the file is valid and with 2 otherwise, listing every error with its key path (AZ-1140 invalid, AZ-1141 out of range).

## Ports

| Port | Key | Purpose |
|---|---|---|
| TCP 9060 | `agents.listen` | Agents and enrollment, TLS 1.3 |
| 127.0.0.1:9062 | `observe.listen` | `/healthz`, `/readyz` and `/metrics`, without authentication: keep it on an internal address. From another host, the names of trunks and tenants need the token of `observe.token_file` |
| 127.0.0.1:9063 | `api.listen` | Web interface and REST API, with a token; `api.enabled: false` closes both. Another address needs `api.tls` or `api.trusted_proxies` |
| None | `hep.listen.udp`, `.tcp`, `.tls` | HEP, closed by default |
| Unix socket | `admin.socket` | `aztarn collector status`, `token` and `agent` |

## Open the API to the network

The [API](../integrations/api-guide.md) listens only on the host of the collector. To reach it from others, its connections must be encrypted, because tokens and call data travel on them. There are two ways. With neither, the collector refuses to start on another address (AZ-1310).

### With a certificate of its own

```yaml
api:
  listen: 192.0.2.5:9063
  tls:
    cert_file: /etc/aztarn/api.crt
    key_file: /etc/aztarn/api.key
```

```bash
sudo chown aztarn:aztarn /etc/aztarn/api.key
sudo chmod 0600 /etc/aztarn/api.key
aztarn collector --check-config --config /etc/aztarn/collector.yaml
sudo systemctl restart aztarn-collector
curl https://collector.example.com:9063/api/v1/version
```

- `cert_file` holds the certificate and then the intermediate ones. Other accounts must not be able to read the key.
- A renewed certificate is used within a minute, without a restart. If the new files do not load, the previous one stays in use and AZ-1311 is recorded. AZ-1312 is recorded 14 days before the end of a certificate.
- TLS 1.2 is the oldest version accepted.
- Changing `api.listen`, or going from no certificate to one, needs a restart.

### Behind a reverse proxy

The proxy encrypts, and the collector accepts connections only from the addresses in `api.trusted_proxies`. With the proxy on the same host, `api.listen` stays as it is:

```yaml
api:
  trusted_proxies: [127.0.0.1/32]
```

For nginx:

```nginx
server {
    listen 443 ssl;
    server_name collector.example.com;
    ssl_certificate     /etc/nginx/collector.crt;
    ssl_certificate_key /etc/nginx/collector.key;

    location / {
        proxy_pass http://127.0.0.1:9063;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_read_timeout 60s;
    }
}
```

- **`X-Forwarded-Proto`** must be `https`. The collector refuses a request that reached the proxy without encryption (AZ-1310).
- **`X-Forwarded-For`** gives the address that the request limits and the [access record](../security/audit-log.md#access-record) use. The proxy must add the address that it saw at the end. What a client writes there itself is not believed.
- **`proxy_buffering off`** and a read timeout above 15 seconds let [live events](../integrations/api-guide.md#follow-live-calls) and the live panel through.
- With a proxy on the same host, programs on that host have to use the proxy as well: a request that goes directly to 127.0.0.1:9063 is refused, because it does not say that it was encrypted.
- With the proxy on another host, use an address of an internal network in `api.listen`: this part of the way is not encrypted. To encrypt it as well, set `api.tls` too.

Then allow the port only for those who need it: see the [firewall guide](../security/firewall.md#the-api). [Hardening](../security/hardening.md#the-api) has the rest of the list.

## The web interface

It is part of the collector: there is nothing else to install, and it loads nothing from the Internet. Open the address of the API in a browser, for example `https://collector.example.com:9063/`, and [create the first administrator](../administration/users-and-roles.md#the-first-administrator) with the command that the page shows.

While the API listens only on its host, reach it from your computer through SSH and open `http://127.0.0.1:9063/`:

```bash
ssh -L 9063:127.0.0.1:9063 collector.example.com
```

| Key | Default | What it does |
|---|---|---|
| `ui.enabled` | `true` | `false` leaves only the API |
| `ui.session_idle` | `12h` | Signs out a person who does nothing for this time |
| `ui.session_max` | `7d` | The longest time that a person stays signed in |
| `server.source_url` | The source code of your version | Where the link **Source code** leads. If you changed Aztarn, set the address of your source: see [Licensing](../development/licensing.md) |

The session times change with a reload; `ui.enabled` needs a restart. Sessions are kept in memory, so everybody signs in again after a restart.

## Run as a service

```ini
[Unit]
Description=Aztarn collector
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
User=aztarn
Group=aztarn
EnvironmentFile=-/etc/aztarn/collector.env
ExecStart=/usr/local/bin/aztarn collector run --config /etc/aztarn/collector.yaml
ExecReload=/bin/kill -HUP $MAINPID
RuntimeDirectory=aztarn
StateDirectory=aztarn/collector
StateDirectoryMode=0700
NoNewPrivileges=true
MemoryMax=4G
TimeoutStopSec=45
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

The collector starts only when its storage can be used, before it opens any port. If the database is not up yet, it exits with status 1 and AZ-1201. `RestartSec=5` and `StartLimitIntervalSec=0` make systemd try again every 5 seconds without a limit of attempts; without the second line it would give up after a few. A database that stops later does not stop the collector.

`TimeoutStopSec` must be longer than `shutdown.timeout` (30 s): on stop, the collector closes the calls in progress and writes what is queued.

## What to configure

- **Shards**: `assembly.shards` is 4, or the number of CPUs on smaller hosts. A larger value than the number of CPUs is refused.
- **Timeouts**: `timeouts.*` close calls; see [How the collector works](../overview/collector.md#assembly).
- **Limits**: `limits.*` and the queue sizes are described in [Collector limits](../operations/collector-limits.md).
- **Clocks**: `clock.offset_threshold` and `clock.step_threshold` set when an event is recorded. They do not change how times are corrected.
- **Storage**: retentions, the disk limit and the hour of maintenance are described in [Retention and archive](../administration/retention.md), and the upload of old days in [Archive in S3](../administration/archive.md).
- **Analysis**: nothing has to be configured. `analysis.series_step` and `analysis.series_max_bytes` are the detail and the memory of the loss and jitter over time, `limits.quality_keys` the combinations counted per minute, and `storage.retention.quality_minute` how long the values per minute stay. Trunks and rules are not in this file: administrators change them in the web interface or the API, without a restart. See [Trunks](../administration/trunks.md) and [Analysis rules](../administration/analysis-rules.md).
- **SIP outside calls**: these messages are counted per minute. With `non_invite.store_full`, requests of HEP sources are also stored in full with their responses, up to `storage.non_invite_tx.max_per_day`. Agents send these requests as counts only.

## The legs of calls

Nothing has to be configured to link the [legs of a call](../concepts/correlation.md). In this file are only its limits (`correlation.window`, `correlation.max_bytes`) and the [platforms](../integrations/correlation-sources.md#asterisk) to ask. The methods and headers are in the [correlation settings](../administration/correlation-settings.md), without a restart.

## Reloading

`systemctl reload aztarn-collector` (or `SIGHUP`) reads the file again. Calls in progress and connections stay. Keys marked `SIGHUP` in the reference apply at once, also to open calls:

- lowering `limits.active_calls` evicts calls down to the new value, established calls last;
- new `timeouts.*` replace the deadlines of open calls;
- a shorter `storage.retention.*` drops the expired days at once;
- `hep.sources` is replaced as a whole, and each `key_file` is read again. A key from `key_env` needs a restart, because the environment of a running process does not change.

Keys marked `restart` keep their running value; each one that changed is logged with AZ-1142 on every reload until the restart. An invalid file changes nothing and is logged. Each reload is written to the [audit files](../security/audit-log.md). A reload that changes a retention is refused when that record cannot be written.
