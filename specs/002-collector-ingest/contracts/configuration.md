# Contract: Collector Configuration

File: `/etc/aztarn/collector.yaml` (`--config` to change). Every key can be overridden by `AZTARN_COLLECTOR_<PATH>` (upper case, dots to underscores). Unknown keys are refused. `aztarn collector --check-config` lists every error with its key path and exits 2 (AZ-1140, AZ-1141). Reload class: `sighup` keys apply on `SIGHUP`; `restart` keys keep their running value and AZ-1142 is logged with the key.

| Key | Default | Reload | Notes |
|---|---|---|---|
| `agents.listen` | `:9060` | restart | Agent and enrollment port |
| `agents.server_names` | host name | restart | SANs of the server certificate |
| `agents.cert_validity` | `90d` | sighup | 7 d to 365 d |
| `agents.token_ttl` | `24h` | sighup | 1 min to 30 d |
| `agents.max_connections` | 2000 | sighup | |
| `state.dir` | `/var/lib/aztarn/collector` | restart | Mode 0700, owned by the service user |
| `assembly.shards` | 4, or the number of CPUs when lower | restart | 1 to number of CPUs |
| `assembly.inbox` | 16384 | restart | Items per shard |
| `assembly.dedup_window` | `2s` | sighup | 100 ms to 10 s |
| `assembly.late_window` | `5m` | sighup | 0 to 1 h; 0 disables |
| `timeouts.close_grace` | `32s` | sighup | |
| `timeouts.no_media` | `5m` | sighup | |
| `timeouts.session_timer_extra` | `32s` | sighup | Added to Session-Expires |
| `timeouts.max_duration` | `24h` | sighup | |
| `timeouts.unanswered` | `3m` | sighup | |
| `limits.active_calls` | 20000 | sighup | Lowering evicts per R-08 |
| `limits.hops_per_call` | 1000 | sighup | |
| `limits.raw_bytes_per_call` | `1MiB` | sighup | |
| `limits.flows_per_call` | 32 | sighup | |
| `limits.rtcp_per_call` | 2000 | sighup | |
| `limits.dialogs_per_call` | 16 | sighup | |
| `limits.late_index` | 200000 | sighup | |
| `limits.aggregate_keys` | 100000 | sighup | |
| `clock.offset_threshold` | `50ms` | sighup | |
| `clock.step_threshold` | `50ms` | sighup | |
| `clock.min_confidence` | 0.3 | sighup | |
| `hep.listen.udp` / `.tcp` / `.tls` | empty | restart | See [hep-input.md](./hep-input.md) |
| `hep.tls.cert_file`, `hep.tls.key_file` | empty | restart | |
| `hep.queue` | 65536 | restart | |
| `hep.sources` | empty | sighup | Each key from `key_env` (read at start; a new value needs a restart) or `key_file` (mode 0600, read again on `SIGHUP`) |
| `non_invite.store_full` | false | sighup | Accepted, without effect until storage (003): the call sink has no record for a non-INVITE message yet |
| `writeq.max_bytes` | `256MiB` | sighup | |
| `writeq.batch` | 500 | sighup | |
| `live.max_subscribers` | 256 | sighup | |
| `live.ring` | 1024 | sighup | |
| `observe.listen` | `127.0.0.1:9062` | restart | `/healthz`, `/readyz`, `/metrics` |
| `observe.ready_queue_pct` | 80 | sighup | |
| `admin.socket` | `/run/aztarn/collector.sock` | restart | |
| `admin.group` | `aztarn` | restart | |
| `shutdown.timeout` | `30s` | sighup | |
| `log.level` | `info` | sighup | |

Docgen adds these keys to `docs/{en,es}/reference/configuration.md` under a collector section, generated from the struct tags.
