# Contract: `aztarn agent` CLI, Status Socket and Error Codes

Subcommands of the single binary. Help strings and the human status view go through the en and es catalogs; JSON keys, logs and error codes stay in English.

## Commands

| Command | Behavior | Exit codes |
|---|---|---|
| `aztarn agent run [--config PATH]` | Runs the agent in the foreground (systemd `ExecStart`). Enrolls first if no identity exists and a token is configured | 0 clean stop; 1 runtime failure; 2 configuration error; 3 kernel too old (AZ-1001); 4 enrollment failed |
| `aztarn agent enroll --collector HOST:PORT --token TOKEN [--config PATH]` | Enrollment only (R-12); prints node ID | 0; 4 with AZ-1010..1012, AZ-1014 CA pin mismatch |
| `aztarn agent status [--json \| --diag] [--socket PATH]` | Queries the status socket. `--diag` writes the agent's `diag` bundle (status, effective configuration with secrets removed, version, kernel and capability information, last 100 rate-limited log lines kept in memory) as one JSON document to standard output | 0; 5 agent not running or socket missing (AZ-1050); 6 permission denied (AZ-1051) |
| `aztarn agent --check-config [--config PATH] [--no-system]` | Validates configuration, prints problems with key paths | 0 valid; 2 invalid |

Signals for `run`: `SIGHUP` reloads (R-16); `SIGTERM`/`SIGINT` stop: close dialogs with reason `shutdown`, flush one last batch for up to 2 s, close the connection.

## Status socket

Unix stream socket, mode 0660, group `status.group`, peer checked with `SO_PEERCRED` (UID 0 or group member). One request per connection, 1 s timeout.

Request: `{"v":1,"cmd":"status"}\n` or `{"v":1,"cmd":"diag"}\n`

Response (one line of JSON):

```json
{
  "v": 1,
  "version": "x.y.z",
  "node_id": "uuid",
  "boot_id": "uuid",
  "uptime_s": 0,
  "enrollment": "enrolled|unenrolled|rejected",
  "connection": {"state": "connected|connecting|backoff|idle", "collector": "host:port", "index": 0,
                 "protocol_version": 1, "since": "RFC 3339", "last_error": "AZ-NNNN"},
  "capture": [{"interface": "eth0", "state": "up|down|error", "promiscuous": false,
               "packets_per_s": {"sip": 0, "rtp": 0, "rtcp": 0}, "kernel_drops": 0}],
  "tables": {"dialogs": [0, 5000], "flows": [0, 20000], "candidates": [0, 1024],
             "full_length": [0, 512], "tcp_streams": [0, 1024]},
  "queue": {"bytes": 0, "max_bytes": 8388608, "batches": 0, "oldest_age_s": 0},
  "drops": {"kernel_ring": 0, "queue_full": 0, "table_full": 0, "evicted": 0},
  "clock": {"synchronized": true, "estimated_error_us": 0, "collector_offset_ms": 0.0,
            "round_trip_ms": 0.0, "last_step": null},
  "instructions": {"capture": {"enabled": true, "active": 0}, "live": {"enabled": true, "active": 0}},
  "hep": [{"name": "migration", "state": "connected", "sent": 0, "dropped": 0, "errors": 0}],
  "resources": {"cpu_percent_core": 0.0, "rss_bytes": 0, "memory_soft_bytes": 20971520}
}
```

Table entries are `[used, cap]`. Fields that are unknown are `null`, never 0. Secrets never appear.

- `connection.offered_versions` (a list of numbers) appears only while the agent is idle after AZ-1021, with the versions it offered (FR-020).
- `hep[].state` is `connecting`, `connected` or `down`. For UDP, `connected` means the socket is open; a refused datagram shows in `errors`. `dropped` counts packets removed from a full queue (`queue_bytes`), `errors` failed connections and writes.
- A bad request (not JSON, not `v` 1, unknown `cmd`, over 4 KiB) gets `{"v":1,"error":"AZ-1052"}`. A peer that is neither UID 0 nor in `status.group` gets `{"v":1,"error":"AZ-1051"}`; the client exits with code 6. The request is read (bounded, with the 1 s timeout) before the peer is checked, so a refused client receives the answer rather than a reset. A fifth concurrent connection is closed without an answer.

`diag` response (one line of JSON): `{"v":1, "version", "status": <the status object>, "config": <the effective configuration with the file's keys; enrollment.token and HEP passwords replaced by "(redacted)">, "kernel": "<uname release>", "capabilities": {"uid", "gid", "cap_inh", "cap_prm", "cap_eff", "cap_bnd", "cap_amb", "no_new_privs"} (from /proc/self/status), "logs": [<the last 100 JSON log lines actually written, after rate limiting, oldest first>]}`. Key files are never read for it.

## Error codes (agent block AZ-1001 – AZ-1099)

| Code | Meaning |
|---|---|
| AZ-1001 | Kernel older than 3.2; use HEP or heplify on this node |
| AZ-1002 | Interface not found or down (retrying) |
| AZ-1003 | Packet socket or ring setup failed |
| AZ-1004 | Missing `CAP_NET_RAW` |
| AZ-1005 | Filter attach failed |
| AZ-1010 | Enrollment token expired |
| AZ-1011 | Enrollment token already used |
| AZ-1012 | Enrollment token unknown |
| AZ-1013 | Certificate revoked or unknown |
| AZ-1014 | Collector CA does not match the token pin |
| AZ-1015 | Credential files have unsafe permissions |
| AZ-1020 | Collector overloaded |
| AZ-1021 | No common protocol version |
| AZ-1022 | Malformed or oversized frame |
| AZ-1031 – AZ-1035 | Instruction refusals ([agent-protocol.md](./agent-protocol.md#instructions-closed-set-fr-022)) |
| AZ-1040 | Configuration invalid (with key path) |
| AZ-1041 | Configuration value out of range |
| AZ-1042 | Changed key needs a restart; ignored on reload |
| AZ-1050 | Status socket not available |
| AZ-1051 | Status socket permission denied |
| AZ-1052 | Malformed status request |
| AZ-1060 | Host clock not synchronized |
| AZ-1061 | Host clock step detected |

Each code has an English message key and a Spanish translation in the catalogs, and appears in the generated error-code reference.
