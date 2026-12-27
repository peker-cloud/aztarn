# Contract: Web UI Metrics (FR-031)

Labels have fixed sets of values. Queries, numbers, addresses, names and IDs never appear in metrics or logs.

| Metric | Kind | Labels |
|---|---|---|
| `collector_ui_requests_total` | counter | `page` (path pattern, or `other`), `status` |
| `collector_ui_request_seconds` (for a stream, until it begins) | histogram | `page` |
| `collector_ui_sessions` | gauge | `kind`: `normal`, `monitoring` |
| `collector_ui_sign_ins_total` | counter | `result`: `ok`, `refused`, `rate`, `limit` |
| `collector_ui_sessions_ended_total` | counter | `reason`: `sign_out`, `idle`, `max`, `token`, `limit` |
| `collector_ui_panels` | gauge | – |
| `collector_ui_boards` | gauge | – |
| `collector_ui_board_seconds` | histogram | – |

Streams of panels also count in `collector_api_streams`, and refusals in `collector_api_refused_total` with the new reasons `site` and `monitoring`.
