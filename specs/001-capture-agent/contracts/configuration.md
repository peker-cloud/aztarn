# Contract: Agent Configuration

File: `/etc/aztarn/agent.yaml` (override with `--config`). Unknown keys are errors. Every key can be overridden by an environment variable `AZTARN_AGENT_<PATH>` (upper case, `.` → `_`; lists as comma-separated values). Reload: `sighup` keys apply on `SIGHUP`; `restart` keys need a restart. The generated configuration reference (012 R-13) comes from the same struct tags and must match this table.

| Key | Default | Reload | Notes |
|---|---|---|---|
| `collector.addresses` | — (required) | sighup | Ordered failover list of `host:port` (FR-017) |
| `collector.server_name` | from address | sighup | TLS server name |
| `identity.dir` | `/var/lib/aztarn/agent` | restart | `agent.key`, `agent.crt`, `ca.crt` |
| `enrollment.token` | empty | restart | Used once when no identity exists; prefer `AZTARN_AGENT_ENROLLMENT_TOKEN` |
| `capture.interfaces` | — (installer) | restart | Names; `[]` is an error |
| `capture.promiscuous` | `false` | restart | Mirror ports only (FR-004) |
| `capture.ring.blocks` | `4` | restart | |
| `capture.ring.block_bytes` | `1048576` | restart | Power of two, ≥ 65,536 |
| `capture.fragments` | `true` | sighup | Keep IP fragments whole for reassembly |
| `capture.fragment_table` | `256` | restart | |
| `capture.sip.ports` | `[5060]` | sighup | UDP and TCP |
| `capture.sip.ws_ports` | `[]` | sighup | SIP over WebSocket (TCP) |
| `capture.rtp.port_ranges` | `["10000-20000"]` | sighup | |
| `capture.rtp.max_header_bytes` | `72` | sighup | 12–1,500 |
| `capture.include` / `capture.exclude` | `[]` | sighup | Items `{cidr, port, vlan}`; any field optional |
| `sip.max_message_bytes` | `65535` | sighup | |
| `sip.custom_headers` | `[]` | sighup | Max 16 names |
| `sip.non_invite.mode` | `summary` | sighup | `summary`, `full`, `sample` |
| `sip.non_invite.sample_every` | `100` | sighup | |
| `sip.non_invite.max_rows` | `4096` | sighup | |
| `sip.tcp.max_streams` | `1024` | restart | |
| `sip.tcp.max_buffer_bytes` | `65536` | sighup | |
| `rtp.silence_threshold` | `1s` | sighup | |
| `rtp.fingerprint_packets` | `20` | sighup | `0` disables fingerprints |
| `rtp.in_progress.enabled`, `rtp.in_progress.streams` | `true`, `64` | sighup | Since 007. 1–96, at most three quarters of `limits.full_length_fingerprint` |
| `dialog.timeouts.no_media` | `5m` | sighup | |
| `dialog.timeouts.session_timer_grace` | `32s` | sighup | Added to `Session-Expires` |
| `dialog.timeouts.max_duration` | `24h` | sighup | |
| `dialog.timeouts.unanswered` | `3m` | sighup | |
| `limits.dialogs` | `5000` | restart | |
| `limits.flows` | `20000` | restart | |
| `limits.candidates` | `1024` | restart | |
| `limits.full_length` | `512` | restart | Max 640 (filter instruction limit) |
| `limits.full_length_fingerprint` | `128` | restart | ≤ `limits.full_length` |
| `limits.memory_soft` | `20MiB` | sighup | Go soft memory limit |
| `limits.max_procs` | `1` | restart | |
| `batch.interval` | `1s` | sighup | 100 ms – 10 s |
| `batch.max_bytes` | `262144` | sighup | |
| `queue.max_bytes` | `8MiB` | sighup | Shrinking drops oldest immediately |
| `clock.offset_interval` | `5m` | sighup | |
| `instructions.capture.enabled` | `false` | sighup | FR-023; the installer asks |
| `instructions.capture.max_duration` | `1h` | sighup | |
| `instructions.capture.max_bytes` | `100MiB` | sighup | |
| `instructions.capture.max_active` | `16` | sighup | |
| `instructions.live.enabled` | `false` | sighup | FR-023; the installer asks |
| `instructions.live.max_duration` | `30m` | sighup | |
| `instructions.live.max_bytes` | `50MiB` | sighup | |
| `instructions.live.max_active` | `4` | sighup | |
| `instructions.live.buffer_bytes` | `1MiB` | sighup | |
| `hep.destinations[]` | `[]` | sighup | `{name, address, transport: udp\|tcp\|tls, node_id, password, ca_file, queue_bytes: 1MiB, send: [sip, rtcp]}` |
| `status.socket` | `/run/aztarn/agent.sock` | restart | |
| `status.group` | `aztarn` | restart | |
| `run.user` | `aztarn` | restart | Used when started as root |
| `log.level` | `info` | sighup | `debug`, `info`, `warn`, `error` |

## Validation rules (`--check-config`)

- Port ranges are valid and SIP ports do not overlap RTP ranges.
- Every `capture.interfaces` entry exists (warning only when checked offline with `--no-system`).
- A parent interface and one of its VLAN or bond children are not both listed (duplicate capture) unless `capture.allow_overlap: true`.
- `hep.destinations[].password` may come from `AZTARN_AGENT_HEP_DESTINATIONS_<NAME>_PASSWORD`.
- HEP destinations receive every SIP message the agent parses (also those that only count in the non-INVITE summary, as other HEP agents send them) and every RTCP report, each as it is captured. On `SIGHUP`, unchanged destinations keep running with their queue; changed ones restart; removed ones stop.
- Errors print the key path and an `AZ-104x` code; exit code 2.
