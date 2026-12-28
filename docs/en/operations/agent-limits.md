---
title: Agent limits
section: 8
status: complete
---

# Agent limits

Every table and buffer of the agent has a bound, so its memory stays fixed whatever the traffic. When a bound is reached, the agent never blocks and never grows: it drops, evicts or refuses, and counts what it did. The counts reach the collector as drop records in the next batch and as the agent's metrics, and `aztarn agent status` shows them.

| Bound | Default | Key | When it is reached |
|---|---|---|---|
| Packet ring per interface | 4 × 1 MiB | `capture.ring.blocks`, `capture.ring.block_bytes` | The kernel drops packets; counted in `kernel_drops_total` |
| Active dialogs | 5,000 | `limits.dialogs` | The oldest idle dialog is evicted; without one, the new dialog is refused (`table_full`) |
| Finished dialogs still recognized | 1,024, within `limits.dialogs` | fixed | The one that finished first gives its place; its later messages are counted as traffic outside dialogs |
| Followed media flows | 20,000 | `limits.flows` | The oldest idle flow is evicted; without one, the new flow is refused |
| Flow candidates | 1,024, for 2 s | `limits.candidates` | New candidates are dropped and counted |
| Full-length set | 512 endpoints, 128 for fingerprints | `limits.full_length`, `limits.full_length_fingerprint` | Fingerprints are skipped; capture and live instructions are refused |
| Streams in progress compared with a new one | 64, for 1 s | `rtp.in_progress.streams` | The others are left out; counted in `fingerprints_in_progress_total` with the result `not_looked_at` |
| SIP message size | 65,535 bytes | `sip.max_message_bytes` | The message is counted and not forwarded |
| TCP streams | 1,024 | `sip.tcp.max_streams` | New streams are dropped |
| Buffer per TCP stream | 64 KiB | `sip.tcp.max_buffer_bytes` | The stream resynchronizes on the next message start; counted |
| Fragment table | 256 datagrams, for 2 s | `capture.fragment_table` | Fragments are dropped and counted |
| Non-INVITE summary rows | 4,096 per batch | `sip.non_invite.max_rows` | Further rows go to an `other` row; counted in `non_invite_overflow_total` |
| Batch size | 256 KiB | `batch.max_bytes` | The batch is closed early |
| Queue | 8 MiB | `queue.max_bytes` | The oldest batch is dropped; its contents are counted (`queue_full`) |
| HEP queue per destination | 1 MiB | `hep.destinations[].queue_bytes` | The oldest HEP packets are dropped; counted in `hep_dropped_total` |
| Live listening buffer | 1 MiB | `instructions.live.buffer_bytes` | Media chunks are dropped and counted |
| Active instructions | 16 capture, 4 live | `instructions.capture.max_active`, `instructions.live.max_active` | New instructions are refused |
| Status connections | 4 | fixed | Extra connections are closed |
| Diagnostic log lines | 100 | fixed | The oldest line is overwritten |
| Go heap soft limit | 20 MiB | `limits.memory_soft` | Garbage collection runs more often; memory stays near the limit |

## Reading the counts

Drop records carry a reason and a kind, for example `table_full` of kind `dialog`, or `queue_full` of kind `sip_message`. The reasons are `kernel_ring`, `queue_full`, `table_full`, `evicted`, `message_too_large`, `tcp_buffer`, `tcp_streams`, `fragments`, `candidates`, `full_length_set`, `hep_queue`, `live_buffer` and `parse_error`.

A bound that is reached often is a sizing measurement: compare the counts with the traffic of the node, and raise the bound if the node has the memory for it. Most table sizes need a restart; the queue, batch and HEP sizes reload with `SIGHUP`. See [Agent configuration](../installation/agent-configuration.md#reloading).
