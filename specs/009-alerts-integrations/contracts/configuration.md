# Contract: Configuration and Commands

## Keys of the collector

| Key | Default | Reload | Rule |
|---|---|---|---|
| `alerts.interval` | `15s` | sighup | 5 s to 1 min |
| `alerts.max_bytes` | `64MiB` | sighup | 8 MiB to 1 GiB |
| `alerts.max_per_rule` | `100` | sighup | 1 to 1,000 |
| `alerts.history_max_bytes` | `256MiB` | sighup | At least 16 MiB |
| `alerts.language` | `en` | sighup | Of the texts of notifications |
| `alerts.public_url` | that of `sso.public_url` | sighup | `https://host[:port]`, or `http`. Empty: notifications have no link |
| `alerts.destinations[]` | – | sighup | At most 16; below |
| `storage.retention.alerts` | `90d` | sighup | 1 day to 5 years |
| `observe.names` | `local` | sighup | `local`, `token` or `off` |
| `observe.token_env`, `observe.token_file` | – | sighup | At most one. The secret has at least 32 characters |
| `observe.max_series` | `25000` | sighup | 1,000 to 500,000 |

## Destinations

All have `name` (a-z, 0-9 and -), `kind`, `tenants` (reserved for them; empty: for all) and `running_signal` (`false`).

```yaml
alerts:
  destinations:
    - name: noc
      kind: alertmanager
      urls: ["https://alerts-1.example.com:9093", "https://alerts-2.example.com:9093"]
      labels: {team: voice}
      # user and password_env / password_file, or token_env / token_file; ca_file
    - name: monitoring
      kind: zabbix
      address: "192.0.2.10:10051"
      host: "Aztarn"
      # tls: {ca_file, cert_file, key_file, server_name}
    - name: chat
      kind: webhook
      url: "https://hooks.example.com/aztarn"
      secret_file: /etc/aztarn/webhook.secret
      # previous_secret_file, ca_file, allow_unencrypted
```

- A rule limited by a search cannot use a destination with `tenants` (AZ-1804).
- A secret comes from a variable or a file, never from the configuration itself. That of a webhook has at least 32 characters.
- A tenant that does not exist gives a notice at the start, and the destination gets nothing about it.
- An unencrypted connection to another host is shown in the state page, as that of a platform (007).

## Commands

| Command | Does |
|---|---|
| `aztarn collector alerts list [--json]` | Active alerts and silences |
| `aztarn collector alerts test DESTINATION` | A test, with its result |
| `aztarn collector integration-file [NAME] [--url ADDRESS]` | Writes a dashboard or the template to standard output, in the language of the terminal and with the address of Aztarn in its links; without a name, the list. It needs neither the collector nor its configuration |

The first two by the admin socket, for root; a test leaves a record. The state (`status`) gains rules by state, active alerts and destinations.

## Backup and restore

Rules, silences, active alerts and history are in the state directory, which the backup already takes. After a restore, alerts that were active end as `restored` and nothing is sent about them. The secrets of destinations are outside, and the warning of the backup names them.
