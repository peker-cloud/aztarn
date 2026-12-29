# Contract: Collector Metrics, Health and Readiness

Served on `observe.listen` (default `127.0.0.1:9062`). Prometheus text format 0.0.4. Labels are low-cardinality: `reason`, `kind`, `proto`, `result` take fixed values listed here; `node` is limited to 1,000 values, the rest summed as `other`. In the values of labels, `\`, `"` and line ends are escaped as the format says. The metrics of calls, agents and alerts are in [009](../../009-alerts-integrations/contracts/metrics.md).

## Endpoints

| Path | Answer |
|---|---|
| `/healthz` | 200 `ok` while the process runs |
| `/readyz` | 200 when the sink is ready, the write queue is below `observe.ready_queue_pct` and the agent listener is up; otherwise 503 with `{"failing": ["sink", "write_queue", "agent_listener"]}` |
| `/metrics` | The metrics below |

## Metrics

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `collector_ingest_items_total` | counter | `kind` (`sip`, `flow`, `rtcp`, `dialog_close`, `fingerprint`, `non_invite`), `source` (`agent`, `hep`) | Items routed to shards |
| `collector_drops_total` | counter | `reason` | Every drop by reason: `active_calls_cap`, `hops_cap`, `flows_cap`, `rtcp_cap`, `dialogs_cap`, `observations_cap`, `closes_cap`, `fingerprints_cap`, `call_id_too_long`, `write_queue_full`, `shutdown_timeout` (records not written before `shutdown.timeout` at stop), `late_dropped`, `aggregate_keys_cap`, `missing_timestamp` (agent items only), `order_conflicts`, `unmatched_flow` (an RTCP report or fingerprint without a Call-ID whose flow no active call announced). HEP refusals are counted only in `collector_hep_refused_total` |
| `collector_agent_drops_total` | counter | `reason` | Drops reported by agents (001 drop reasons) |
| `collector_hep_refused_total` | counter | `reason` | HEP refusals: the packet checks of contracts/hep-input.md, plus `hep_stream_malformed`, `hep_connection_limit`, `hep_rtcp_malformed` and `call_id_too_long` |
| `collector_active_calls` | gauge | | |
| `collector_calls_closed_total` | counter | `reason` | Close reasons (data-model.md) |
| `collector_evicted_total` | counter | `stored` (`true`, `false`) | Evictions at the active-call cap; `false`: only counted in the aggregates, and not in `collector_calls_closed_total` |
| `collector_shard_inbox_items` | gauge | `shard` | |
| `collector_write_queue_bytes` | gauge | | |
| `collector_write_batch_records` | histogram | | |
| `collector_write_seconds` | histogram | `result` | Sink write latency |
| `collector_live_subscribers` | gauge | | |
| `collector_live_event_delay_seconds` | histogram | | Capture to emission |
| `collector_agents_connected` | gauge | | |
| `collector_enrollments_total` | counter | `result` (`ok`, `expired`, `used`, `unknown`, `invalid_csr`) | |
| `collector_agent_handshake_refused_total` | counter | `reason` (`alpn`, `cert`, `revoked`, `version`, `node_mismatch`) | |
| `collector_agent_ignored_frames_total` | counter | `kind` (`unknown`, `instruction_result`, `media_chunk`) | Frames counted and ignored (contracts/collector-session.md) |
| `collector_node_clock_offset_seconds` | gauge | `node`, `source` | |
| `collector_node_clock_confidence` | gauge | `node` | Estimated nodes |
| `collector_events_total` | counter | `type` | Collector events |
| `collector_process_cpu_seconds_total` | counter | | |
| `collector_process_resident_bytes` | gauge | | |
| `collector_go_heap_bytes` | gauge | | |

Docgen generates `docs/{en,es}/reference/metrics.md` from the registry, as for the agent.

## Benchmark mapping

| Budget (`bench/budgets.yaml`) | Measured from |
|---|---|
| `collector.sustain_drops` | `collector_drops_total` + `collector_hep_refused_total{reason="hep_queue_full"}` over the run |
| `live.latency` | p99 of `collector_live_event_delay_seconds`, checked at a test subscriber |
| `collector.idle_rss` | `collector_process_resident_bytes` after 60 s idle |
