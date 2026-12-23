# Contract: Storage Metrics (FR-024, FR-030)

Prometheus text, on the endpoint of 002. `type` is one of the storage day types.

| Metric | Kind | Labels | Meaning |
|---|---|---|---|
| `collector_write_seconds`, `collector_write_batch_records`, `collector_write_queue_bytes` | as in 002 | | Now measured on the database |
| `collector_storage_rows_total` | counter | `type` | Rows stored |
| `collector_storage_bytes_per_call` | gauge | – | Encoded row and detail, average of the last 10,000 calls |
| `collector_storage_retries_total` | counter | `reason`: `duplicate`, `unavailable`, `paused` | Batches written again |
| `collector_storage_redirected_total` | counter | `reason`: `implausible_time`, `day_complete`, `day_closed` | Records stored under another day |
| `collector_storage_partitions` | gauge | `type`, `state` | Days stored |
| `collector_storage_bytes` | gauge | `type` | Size with indexes |
| `collector_storage_free_ratio` | gauge | – | Absent when it is not measured |
| `collector_storage_paused` | gauge | – | 1 while writes are paused |
| `collector_storage_prepared_days` | gauge | – | Days ready after today |
| `collector_storage_read_seconds` | histogram | `op`: `call`, `list`, `aggregates`; `result` | |
| `collector_storage_job_seconds` | histogram | `kind`, `result` | Maintenance steps |
| `collector_storage_last_success_timestamp_seconds` | gauge | `kind` | |
| `collector_archive_pending_age_seconds` | gauge | – | Age of the oldest complete day that is not archived; 0 when none waits or the archive is off |
| `collector_archive_bytes_total` | counter | – | Uploaded |

New reasons of `collector_drops_total`: `detail_too_large` (the call's row is stored), `non_invite_tx_day_cap`, `non_invite_tx_cap`.
