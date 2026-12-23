# Contract: Storage Configuration (FR-013, FR-031)

New keys of the collector configuration (002 rules: one file, `AZTARN_COLLECTOR_<PATH>`, unknown keys refused, `--check-config`). "Secret" means `*_env` (name of a variable) or `*_file` (mode 0600, read again when a connection is opened); exactly one of them.

| Key | Default | Reload | Notes |
|---|---|---|---|
| `storage.backend` | `postgres`; `sqlite` in standalone | restart | `memory` is for tests and evaluation: calls are lost at stop |
| `storage.read_timeout` | `5s` | sighup | 100 ms to 60 s |
| `storage.postgres.writer.dsn_env` / `.dsn_file` | – | restart | Secret, required for `postgres` |
| `storage.postgres.reader.dsn_env` / `.dsn_file` | – | restart | Secret, required for `postgres` |
| `storage.postgres.maintenance.dsn_env` / `.dsn_file` | – | restart | Secret; leave both keys out to keep it away from the service, and schedule `aztarn storage maintain --maintenance-dsn-file F`. A named variable or file that is missing is refused |
| `storage.postgres.roles.writer`, `.reader` | `aztarn_writer`, `aztarn_reader` | restart | Role names that migrations grant rights to |
| `storage.postgres.reader_connections` | 4 | restart | 1 to 32 |
| `storage.postgres.async_commit` | true | sighup | False: every batch waits for the disk |
| `storage.postgres.allow_insecure_tls` | false | restart | Needed for a remote host without `sslmode=verify-full` |
| `storage.sqlite.dir` | `/var/lib/aztarn/data` | restart | Mode 0700 |
| `storage.disk.path` | empty; the data directory for `sqlite` | restart | A path on the database volume |
| `storage.disk.min_free_pct` | 10 | sighup | 1 to 50 |
| `storage.disk.max_bytes` | 0 (off) | sighup | `postgres` needs this or `disk.path` |
| `storage.disk.early_drop` | false | sighup | Drop the oldest days at the limit |
| `storage.disk.early_drop_min_days` | 3 | sighup | At least 1 |
| `storage.retention.calls` | `30d` | sighup | At least 1 d |
| `storage.retention.details` | `15d` | sighup | Not above `calls` |
| `storage.retention.minute_aggregates` | `396d` | sighup | 13 months |
| `storage.retention.non_invite_aggregates` | `7d` | sighup | |
| `storage.retention.non_invite_tx` | `3d` | sighup | |
| `storage.retention.audit` | `365d` | sighup | Used by the audit log of 008 |
| `storage.retention.rehydrated` | `7d` | sighup | Default of `rehydrate --ttl` |
| `storage.non_invite_tx.max_per_day` | 1000000 | sighup | |
| `storage.maintenance.at` | `03:30` | sighup | Local time; freeze and archive. This is also the schedule of the archive (FR-017) |
| `storage.maintenance.prepare_days` | 7 | sighup | 2 to 30 |
| `storage.archive.enabled` | false | sighup | |
| `storage.archive.endpoint`, `.region`, `.bucket`, `.prefix` | empty | sighup | HTTPS unless the endpoint is a loopback address |
| `storage.archive.path_style` | false | sighup | For servers without bucket host names |
| `storage.archive.access_key_*`, `.secret_key_*` | – | sighup | Secrets; write-only credentials are enough |
| `storage.archive.read_access_key_*`, `.read_secret_key_*` | – | sighup | Secrets; only for rehydration |
| `storage.archive.types` | `[calls, details, minute_aggregates]` | sighup | Also `non_invite_aggregates`, `non_invite_tx` |
| `storage.archive.before_drop` | true | sighup | Keep a day until its upload is confirmed |
| `storage.archive.compression` | `zstd` | sighup | or `none` |
| `storage.archive.object_tags` | empty | sighup | Tags for lifecycle rules of the bucket; at most 10 |
| `storage.archive.spool_dir`, `.spool_max_bytes` | empty, `1GiB` | sighup | Parts are kept in memory without it |

The audit retention cannot be shorter than 30 days. `non_invite.store_full` (002) takes effect with this feature, for HEP sources (R-14).

Each reload that changes a retention writes an audit record first; if it cannot be written, the reload is refused.
