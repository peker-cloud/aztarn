# Contract: Search and API Configuration

Keys of the collector file, under the rules of 002: one file, `AZTARN_COLLECTOR_<PATH>`, `--check-config`, reload on `SIGHUP` where stated. Standalone mode uses the same keys and defaults. A fresh install needs none of them.

| Key | Default | Reload | Notes |
|---|---|---|---|
| `api.enabled` | true | restart | |
| `api.listen` | `127.0.0.1:9063` | restart | Any other address than the local host needs `api.tls` or `api.trusted_proxies` (AZ-1310) |
| `api.tls.cert_file`, `api.tls.key_file` | empty | sighup, and on change | Both or none; the key file must not be readable by others |
| `api.trusted_proxies` | empty | sighup | Addresses or blocks; `0.0.0.0/0` and `::/0` are refused |
| `api.max_connections` | 512 | sighup | 1 to 10,000 |
| `api.max_streams` | 128 | sighup | Also bounded by `live.max_subscribers` |
| `api.max_streams_per_identity` | 4 | sighup | |
| `api.stream_max` | `1h` | sighup | 1 min to 24 h |
| `api.max_tokens` | 200 | sighup | Up to 1,000 |
| `api.rate.per_identity` | 20 | sighup | Requests per second; bursts of three times as many |
| `api.rate.per_address` | 100 | sighup | |
| `api.rate.failures_per_minute` | 10 | sighup | Failed authentications per address |
| `search.default_range` | `1h` | sighup | Not above `search.max_range` |
| `search.max_range` | `7d` | sighup | 1 h to 400 d |
| `search.timeout` | `10s` | sighup | 1 s to 25 s |
| `search.max_concurrent` | 3 | sighup | Below `storage.postgres.reader_connections`, which must be at least 2 while the API is enabled; at most 3 in standalone mode |
| `search.max_per_identity` | 2 | sighup | |
| `deep_search.enabled` | true | sighup | Off: running jobs stop, new ones are refused |
| `deep_search.cpu_cores` | 0.5 | sighup | 0.05 to the number of processors; all jobs together |
| `deep_search.read_rate` | `32MiB` | sighup | Per second, compressed detail |
| `deep_search.max_running` | 2 | sighup | |
| `deep_search.max_per_identity` | 1 | sighup | Running or queued ones wait their turn |
| `deep_search.max_queued` | 20 | sighup | |
| `deep_search.max_range` | `7d` | sighup | |
| `deep_search.max_duration` | `30m` | sighup | Time running, without pauses; paused time is limited to 24 h |
| `deep_search.max_results` | 10000 | sighup | Up to 100,000 |
| `deep_search.expire` | `24h` | sighup | 1 h to 30 d |
| `deep_search.pause_queue_pct` | 10 | sighup | Fill of the write queue that pauses jobs |
| `saved_searches.max_per_owner` | 100 | sighup | Up to 1,000 |
| `access_log.retention` | `90d` | sighup | 1 d to 10 y |
| `access_log.max_bytes` | `256MiB` | sighup | 32 MiB to 64 GiB |
| `server.source_url` | the address of this repository | restart | What `GET /version` returns (Principle XII, 005 FR-017a). **Changed by 005**: without a value of the operator, it leads to the release or the commit of the build ([R-18](../../005-web-ui/research.md)). Who serves a modified version points it to the modified source |

## Error codes added

| Code | Meaning |
|---|---|
| AZ-1300 to AZ-1305 | Query and range, see [query-language.md](./query-language.md#limits-and-errors) |
| AZ-1306 | The cursor does not belong to this request, or was not issued by this collector |
| AZ-1307 | Too many searches at the same time |
| AZ-1308 | Request parameter or body not valid |
| AZ-1309 | The search cannot cover even one minute within its time; add a condition or raise the timeout |
| AZ-1310 | The API is not opened to the network without an encrypted connection |
| AZ-1311 | The certificate cannot be used; the previous one stays (event) |
| AZ-1312 | The certificate expires within 14 days, or has expired (event) |
| AZ-1320 | Not authenticated |
| AZ-1321 | Permission missing |
| AZ-1322 | Not available to a token limited to nodes |
| AZ-1323 | Not found |
| AZ-1324 | Rate limit |
| AZ-1325 | Storage not available |
| AZ-1326 | Internal error, with the request ID |
| AZ-1327 | Too many live streams |
| AZ-1330 | Deep search queue full |
| AZ-1331 | Deep search is turned off |
| AZ-1332 | The expression is not valid |
| AZ-1333 | The saved search was changed meanwhile |
| AZ-1334 | Too many saved searches |
| AZ-1340 | Access records were deleted before their retention (event) |
| AZ-1341 | The access record cannot be written; the request is refused |
| AZ-1350 | Unknown API token (command) |
| AZ-1351 | Too many API tokens (command) |
