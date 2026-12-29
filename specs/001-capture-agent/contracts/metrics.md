# Contract: Agent Self Metrics

Sent every 60 s in `Batch.metrics` (FR-029). The collector exposes them per node in its Prometheus output (009), prefixed `aztarn_agent_` and with the label `node`; see [009](../../009-alerts-integrations/contracts/metrics.md#agents). Labels are low-cardinality: no Call-IDs, addresses or numbers.

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `packets_total` | counter | `interface`, `type` (`sip`, `rtp`, `rtcp`, `fragment`, `other`) | Packets read from the ring |
| `packets_per_second` | gauge | `type` | Average over the last 60 s |
| `drops_total` | counter | `reason`, `kind` | See [Drop record](../data-model.md#drop-record) |
| `kernel_drops_total` | counter | `interface` | `tp_drops` from `PACKET_STATISTICS` |
| `queue_bytes` | gauge | | Encoded bytes waiting or unacknowledged |
| `queue_max_bytes` | gauge | | Configured cap |
| `batches_sent_total` | counter | | |
| `batches_acked_total` | counter | | |
| `dialogs_active` | gauge | | |
| `flows_active` | gauge | | |
| `candidates_active` | gauge | | |
| `full_length_entries` | gauge | `purpose` | |
| `evictions_total` | counter | `table` (`dialogs`, `flows`) | |
| `dialogs_closed_total` | counter | `reason` | Close reasons of the data model |
| `sip_parse_errors_total` | counter | `reason` | Includes `tls_record` for TLS on SIP ports, which is never decrypted |
| `rtcp_parse_errors_total` | counter | `reason` | |
| `tcp_resync_total` | counter | | |
| `non_invite_overflow_total` | counter | | |
| `fingerprints_total` | counter | `result` (`complete`, `partial`, `skipped`) | |
| `fingerprints_in_progress_total` | counter | `result` (`sent`, `no_match`, `not_looked_at`) | Since 007 |
| `instructions_total` | counter | `type`, `status` | |
| `hep_sent_total` / `hep_dropped_total` | counter | `destination` | Destination names from configuration; dropped counts a full queue |
| `hep_errors_total` | counter | `destination` | Failed connections and writes; the packet of a failed write is lost |
| `connection_state` | gauge | `state` | 1 for the current state |
| `reconnects_total` | counter | | |
| `clock_synchronized` | gauge | | 1 or 0 |
| `clock_offset_seconds` | gauge | | Measured offset to the collector |
| `clock_round_trip_seconds` | gauge | | |
| `clock_steps_total` | counter | | |
| `cpu_seconds_total` | counter | `mode` (`user`, `system`) | From `getrusage` |
| `resident_memory_bytes` | gauge | | |
| `go_heap_bytes` | gauge | | |

Every name has a help key in the catalogs and appears in the generated metrics reference.
