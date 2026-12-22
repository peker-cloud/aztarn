# Contract: Backup File (version 1)

`tar` → `zstd` → optional `age`. File name suggestion: `aztarn-YYYYMMDD-HHMMSS.tar.zst` or `.tar.zst.age`.

| Entry | Content |
|---|---|
| `header.json` | First: format version, Aztarn version, engine, schema version, creation time, options |
| `config/collector.yaml` | The configuration file as it is |
| `secrets/…` | Only with `--with-secrets`: files named by `*_file` keys |
| `state/…` | The state directory: internal CA, server certificate, nodes, tokens, audit files |
| `ops/<table>.copy` | Operational tables (PostgreSQL text COPY), or `ops.db` |
| `calls/<table>/<day>.copy` | Only with `--with-calls`; or the day files of SQLite |
| `manifest.json` | Last: every entry with size, rows and SHA-256 |

- A file without its manifest is incomplete and refused (AZ-1242).
- A restore verifies every entry before it changes the target. It refuses absolute paths, `..`, links, devices, and entries that the manifest does not name.
- PostgreSQL backups restore into PostgreSQL and SQLite backups into SQLite.
- A backup of an older schema is loaded at that schema and then migrated. A newer one is refused (AZ-1243).
- Secrets always inside: the private key of the internal CA and hashes of enrollment tokens. The configuration file may hold others, and the call data holds numbers and raw SIP.
