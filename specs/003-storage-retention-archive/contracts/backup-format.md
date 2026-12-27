# Contract: Backup File (version 1)

`tar` → `zstd` → optional `age`. File name suggestion: `aztarn-YYYYMMDD-HHMMSS.tar.zst` or `.tar.zst.age`.

| Entry | Content |
|---|---|
| `header.json` | First: format version, Aztarn version, engine, schema version, creation time, options |
| `config/collector.yaml` | The configuration file as it is |
| `secrets/<key>` | Only with `--with-secrets`: files named by `*_file` keys, such as `secrets/hep.sources.gw-a.key_file` |
| `state/…` | The state directory: internal CA, server certificate, nodes, tokens, audit files; since 004 also API tokens (hashes only), saved searches and the access record |
| `ops/<table>.copy` | Operational tables (PostgreSQL text COPY), or `ops/ops.db`. After the call data; `schema_version` is the last table |
| `calls/<table>/<day>.copy` | Only with `--with-calls`; or the day files of SQLite, `calls/<family>-<day>.db` |
| `manifest.json` | Last: every entry with size, rows, SHA-256 and, for tables, the columns |

- A table larger than 8 MiB continues in `….copy.2`, `….copy.3` and so on, each after the one before.
- Limits: header 1 MiB, configuration 4 MiB, a secret 1 MiB, a state file 64 MiB, a part of a table 64 MiB, manifest 64 MiB, 1,000,000 entries, 32 MiB of decompression memory.
- A restore that replaces an installation keeps its audit files and, since 004, its access record under another name, and keeps revoked the API tokens that were revoked there. When it cannot read the API tokens there, it changes nothing.
- The access record grows while the backup is made: each of its files ends with a whole record, and one that the retention deletes in the meantime is left out.
- Since 005: preferences of the UI are in the backup, and its sessions are not. Of an API token that exists on both sides of a restore, the one that was renewed more times stays. One that the server does not know comes back expired, and works after it is renewed.
- Since 006: definitions of trunks, numbers and rules, suppressions, acknowledgements and statistics are in the backup.
- Not in the backup: lock files, temporary files, deep searches and their matches (004), and the backup itself when it is written into the state directory.
- A key given for a file that is not encrypted is refused: the file could have been replaced.
- A file without its manifest is incomplete and refused (AZ-1242).
- A restore verifies every entry before it changes the target. It refuses absolute paths, `..`, links, devices, sparse files, repeated or unknown names, anything after the manifest, and entries that the manifest does not name.
- PostgreSQL backups restore into PostgreSQL and SQLite backups into SQLite.
- A backup of an older schema is loaded at that schema and then migrated. A newer one is refused (AZ-1243).
- Secrets always inside: the private key of the internal CA and hashes of enrollment tokens. The configuration file may hold others, and the call data holds numbers and raw SIP.
