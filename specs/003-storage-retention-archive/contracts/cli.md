# Contract: Storage, Backup and Standalone Commands

Output for people goes through the en and es catalogs; JSON names are stable. All commands accept `--config F`. `storage check`, `storage maintain`, `storage rehydrate`, `backup` and `restore` also accept `--maintenance-dsn-file F` (mode 0600), which replaces `storage.postgres.maintenance.*`; the connection string itself is never an argument.

| Command | Who | Does | Exit |
|---|---|---|---|
| `aztarn standalone run` | Service user | The collector with SQLite (R-22) | as `collector run` |
| `aztarn standalone --check-config` | Anyone | Checks the file with the standalone defaults | 0; 2 |
| `aztarn storage check [--json]` | Root or service user | Connects with each role; versions, rights, disk limits | 0; 1; 2 |
| `aztarn storage days [--json]` | Root or service user | Days per type: state, rows, size, archive | 0; 1 |
| `aztarn storage call UUID [--json]` | Root or service user | One stored call, as summary and ladder text | 0; 8 not found; 1 |
| `aztarn storage maintain` | Maintenance credential | One maintenance run; with SQLite only while the service is stopped | 0; 1 a step failed; 10 already running, or the SQLite service is running |
| `aztarn storage rehydrate DAY [--types T,…] [--ttl D]` | Read credentials of the archive and maintenance credential | Loads an archived day, also while the service runs; types that are still stored stay as they are | 0; 1; 8 not archived; 9 audit; 11 no space |
| `aztarn backup --out F [--with-calls] [--with-secrets] [--recipient KEY \| --passphrase-file F]` | Root or service user | Writes a backup; `--out -` for a pipe | 0; 1 |
| `aztarn restore --in F [--identity-file F \| --passphrase-file F] [--replace [--yes]] [--verify-only]` | Root | Restores with the collector stopped | 0; 1; 9 audit; 12 target not empty; 13 damaged file or wrong key |

- `storage check`, `days`, `call` and `maintain` take `--standalone`: the defaults of standalone mode and, without `--config`, `/etc/aztarn/standalone.yaml`. That file is also used when it is the only one on the host.
- With SQLite, `storage check` shows the data directory and its schema version instead of the roles. No storage command creates the directory; only `maintain` changes files.
- `backup` writes to a temporary name with mode 0600 and renames it when complete. An existing file is not replaced.
- Without encryption, `backup` prints a warning that names the kinds of secrets in the file.
- A passphrase is never taken from an argument or a variable on the command line; without `--passphrase-file` an encrypted restore asks for it on a terminal.
- `backup` lists the files that the configuration names and that are not in the backup; `restore` lists those that the host does not have.
- `restore` keeps the configuration file and the credential files of the host. It writes the ones of the backup where the host has none.
- `backup` and `restore` also take `--standalone`.
- `--recipient` takes a post-quantum `age` key (`age1pq…`, the default of `age-keygen`).
- `restore --replace` asks to type the host name, or needs `--yes` when there is no terminal.

## Status

`aztarn collector status --json` gains:

```json
"storage": {"backend": "postgres", "state": "ready", "schema": 1,
  "free_pct": 41.3, "min_free_pct": 10, "bytes": 81604378624,
  "days": {"call": 30, "detail": 15}, "prepared_until": "2026-12-29",
  "waiting_archive": 0, "last_maintenance": {"at": "2026-12-22T03:30:12Z", "result": "ok"}}
```

`state` is `ready`, `paused` or `unavailable`. `free_pct` and `min_free_pct` are absent when no path is measured; `max_bytes` is present when that limit is set. Readiness condition names: `sink` (unavailable) and the new `storage_paused`.

## Error codes (block AZ-1200 – AZ-1299)

| Code | Meaning |
|---|---|
| AZ-1201 | Storage cannot be reached at start |
| AZ-1202 | The stored schema is newer than this version |
| AZ-1203 | Migrations are pending and the maintenance credential is not configured |
| AZ-1204 | Another collector is writing to this storage |
| AZ-1205 | A role lacks a right it needs, or has one it must not have |
| AZ-1206 | A migration failed; nothing of it was applied |
| AZ-1210 | Writes paused: free space or size limit (event, value and threshold) |
| AZ-1211 | Fewer than 2 days prepared (event) |
| AZ-1212 | A retention step failed (event) |
| AZ-1213 | The archive of a day failed (event) |
| AZ-1214 | A day was dropped before its retention, by early dropping (event) |
| AZ-1215 | A day was dropped without a confirmed archive (event) |
| AZ-1216 | Maintenance is overdue (event) |
| AZ-1220 | A detail block cannot be read: unknown schema or dictionary, or damaged |
| AZ-1230 | The day is not in the archive, or read credentials are missing |
| AZ-1231 | An archived file does not match its manifest |
| AZ-1232 | Not enough space to rehydrate |
| AZ-1240 | The backup could not be completed |
| AZ-1241 | The restore target already holds data |
| AZ-1242 | The backup is damaged or the key is wrong |
| AZ-1243 | The backup was made by a newer version |
