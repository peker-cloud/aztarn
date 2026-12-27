# Contract: Search and API Metrics (FR-031)

Labels have fixed sets of values. Queries, numbers, addresses, token names and token IDs never appear in metrics or logs; a log line of a request has its request ID, endpoint, status and time.

| Metric | Kind | Labels |
|---|---|---|
| `collector_api_requests_total` | counter | `endpoint` (path pattern, or `other`), `status` (499: the requester left) |
| `collector_api_request_seconds` (for a stream, until it begins) | histogram | `endpoint` |
| `collector_api_connections` | gauge | – |
| `collector_api_streams` | gauge | – |
| `collector_api_refused_total` | counter | `reason`: `unauthenticated`, `permission`, `scope`, `rate`, `connections` (over the limit, or not from a declared proxy), `streams`, `size`; 005 adds `site` and `monitoring` |
| `collector_api_tokens` | gauge | `state` |
| `collector_api_certificate_expiry_timestamp_seconds` | gauge | – |
| `collector_search_total` | counter | `result`: `ok`, `partial`, `refused`, `error`, `disconnected` |
| `collector_search_seconds` | histogram | `kind`: `indexed`, `scan` |
| `collector_search_steps` | histogram | – |
| `collector_search_steps_cut_total` | counter | – |
| `collector_search_active` | gauge | – |
| `collector_deep_search_jobs` | gauge | `state`: `queued`, `running`, `paused` |
| `collector_deep_search_ended_total` | counter | `state` |
| `collector_deep_search_calls_total` | counter | `result`: `read`, `skipped` |
| `collector_deep_search_busy_seconds_total` | counter | – |
| `collector_deep_search_read_bytes_total` | counter | – |
| `collector_access_log_bytes` | gauge | – |
| `collector_access_log_records_total` | counter | `result`: `written`, `failed`, `summarized` |
| `collector_access_log_deleted_total` | counter | `reason`: `retention`, `size` |

New `op` values of `collector_storage_read_seconds`: `search`, `sum`, `transactions`, `deep_search` (the search of a deep search), `details`. Its `result` is also `canceled`, for a requester that left. `collector_live_event_delay_seconds` of 002 stays measured in the hub; the benchmark measures up to the subscriber.
