# Contract: Configuration, Commands and Metrics

Methods, headers and thresholds are not here (decision D23): see [data-model.md](../data-model.md#definitions-006-section-correlation).

## Collector

| Key | Default | Meaning |
|---|---|---|
| `correlation.enabled` | `true` | `false`: nothing is compared; stored links stay visible |
| `correlation.window` | `5m` | 10s – 1h. Comparison after the close |
| `correlation.max_bytes` | `64MiB` | 4 MiB – 4 GiB |
| `correlation.queue` | `65536` | 1,024 – 1,048,576. Restart |
| `correlation.pairs_max_age` | `24h` | 5m – 30d |
| `correlation.platforms[]` | none | At most 16; reload without a restart |
| `….name` | – | As the name of a HEP source; unique |
| `….address` | – | `host:port` |
| `….ca_file` | system | Authority of its certificate |
| `….insecure` | `false` | `true`: without TLS. The start warns when the address is not local |
| `….user` | – | |
| `….secret_env`, `….secret_file` | – | Exactly one |

## Agent

| Key | Default | Reload | Meaning |
|---|---|---|---|
| `rtp.in_progress.enabled` | `true` | sighup | Fingerprints of streams in progress |
| `rtp.in_progress.streams` | `64` | sighup | 1 – 96. In use, at most three quarters of `limits.full_length_fingerprint`, so that new streams keep their places |

## On the side of Asterisk

```ini
[general]
enabled = yes
tlsenable = yes
tlsbindaddr = 192.0.2.20:5039
tlscertfile = /etc/asterisk/keys/ami.pem
channelvars = CHANNEL(pjsip,call-id)

[aztarn]
secret = …
deny = 0.0.0.0/0.0.0.0
permit = 192.0.2.10/255.255.255.255
read = call
write =
```

`channelvars` applies to every account of that PBX. An installation that already has the option adds the value after a comma.

## Commands

`definitions` and `api-token` of 006 and 004 cover the new section and permissions. `aztarn collector status` adds `correlation`: legs, memory, links pending (of the last 24 hours, counted every 5 minutes), and each source with its state. The header values that were set aside are only a number there. Audit: `link.review`, `definitions.change`. Access record: `correlation.pairs` (number of pairs, never their content).

## Metrics

| Metric | Kind | Labels |
|---|---|---|
| `collector_links_total` | counter | `method` |
| `collector_links_withdrawn_total`, `collector_links_rejected_total` | counter | `method` |
| `collector_links_pending` | gauge | – (last 24 hours, every 5 minutes) |
| `collector_correlation_not_evaluated_total` | counter | `method`, `reason` |
| `collector_correlation_seconds` | histogram | – |
| `collector_correlation_bytes`, `collector_correlation_legs` | gauge | – |
| `collector_correlation_dropped_total` | counter | `reason` |
| `collector_correlation_values_set_aside` | gauge | – |
| `collector_platform_up`, `collector_platform_last_event_seconds` | gauge | `platform` (configured name, ≤ 16) |
| `collector_platform_errors_total` | counter | `platform`, `reason` |
| `collector_pairs_total` | counter | `result` |
| `fingerprints_in_progress_total` (agent) | counter | `result`: `sent`, `no_match`, `not_looked_at` |

Numbers, Call-IDs and header values appear in none of them, nor in logs.
