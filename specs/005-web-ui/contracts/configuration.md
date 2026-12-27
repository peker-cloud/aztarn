# Contract: Web UI Configuration

Under the rules of 002 (one file, `AZTARN_COLLECTOR_<PATH>`, `--check-config`, `SIGHUP` where stated). A fresh install needs none.

| Key | Default | Reload | Notes |
|---|---|---|---|
| `ui.enabled` | true | restart | Has no effect while `api.enabled` is false |
| `ui.session_idle` | `12h` | sighup | 5 min to 30 d; not above `ui.session_max` |
| `ui.session_max` | `7d` | sighup | 1 h to 365 d. Neither applies to a monitoring screen |

Address, certificate, proxies, streams and rates are those of `api.*` (004). A page and its assets are about 10 requests, inside the burst of the default rates.

## Error codes added

| Code | HTTP | Meaning |
|---|---|---|
| AZ-1400 | 401 | The sign-in was not accepted. The same for an unknown, wrong, expired or revoked token |
| AZ-1401 | 403 | A request that changes something came from another site |
| AZ-1402 | 403 | Not available to a monitoring screen |
| AZ-1403 | 503 | Too many sessions |
| AZ-1404 | – | The token cannot be renewed: revoked, or its name belongs to another valid one |
| AZ-1405 | 400 | A preference is not valid |
