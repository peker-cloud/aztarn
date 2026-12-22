# Contract: Collector CLI

All human-readable output goes through the en and es catalogs. JSON field names are stable and never translated.

| Command | Who | Output | Exit |
|---|---|---|---|
| `aztarn collector run [--config F]` | Service user | Logs (JSON) | 0 on graceful stop; 1 fatal; 2 invalid config |
| `aztarn collector --check-config [--config F]` | Anyone | Each error with key path | 0 valid; 2 invalid |
| `aztarn collector status [--json] [--diag]` | Root or `admin.group` | View, JSON or diag bundle | 0; 5 not running (AZ-1150); 6 denied (AZ-1151) |
| `aztarn collector token create [--node NAME] [--ttl D] [--address host:port]` | Root | Token, printed once, with its expiry | 0; 5; 6; 7 limit (AZ-1112); 9 audit not written (AZ-1152) |
| `aztarn collector agent list [--json]` | Root | Nodes with state, certificate expiry, revoked flag | 0; 5; 6 |
| `aztarn collector agent revoke NODE` | Root | Confirmation | 0; 5; 6; 8 unknown node (AZ-1111); 9 audit not written (AZ-1152) |

`--address` defaults to the first `agents.server_names` entry with the `agents.listen` port; it is embedded in the token (001 token format).

## Status JSON (abridged)

```json
{"v": 1, "version": "dev", "uptime_s": 3600, "ready": true,
 "agents": {"connected": 12, "enrolled": 14, "revoked": 1},
 "hep_sources": [{"name": "edge-proxy", "auth": "hep_key", "state": "receiving"}],
 "calls": {"active": 812, "cap": 20000},
 "write_queue": {"bytes": 0, "max_bytes": 268435456, "sink_ready": true},
 "events": [{"type": "clock_offset", "subject": "pbx-1", "value": 62, "threshold": 50, "unit": "ms", "at": "2026-12-22T10:00:00Z"}]}
```

## Error codes

| Code | Meaning |
|---|---|
| AZ-1101 | State directory missing or with permissions wider than 0700 |
| AZ-1102 | CA or server certificate unreadable or inconsistent |
| AZ-1111 | Unknown node |
| AZ-1112 | Too many unused enrollment tokens |
| AZ-1140 | Invalid configuration (with key path) |
| AZ-1141 | Configuration value out of range (with key path) |
| AZ-1142 | Key needs a restart; running value kept |
| AZ-1150 | Admin socket not available |
| AZ-1151 | Permission denied on the admin socket or action |
| AZ-1152 | Audit record could not be written, or audit storage full; action refused |
| AZ-1153 | Admin request not valid (unknown command, value out of range such as `--ttl`); exit 1 |
| AZ-1160 | Storage sink failing (event) |
| AZ-1161 | Write queue full, oldest records dropped (event) |
| AZ-1162 | A limit was reached (event, with the limit name) |
| AZ-1163 | Live subscriber limit reached |
| AZ-1170 | Node clock offset above threshold (event) |
| AZ-1171 | Node clock step above threshold (event) |
| AZ-1180 | Node session replaced by a newer session with the same ID |

Agent-protocol codes sent on the wire (AZ-1010 to AZ-1022) belong to 001.
