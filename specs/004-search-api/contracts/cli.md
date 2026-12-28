# Contract: Command Line

Under the rules of [002](../../002-collector-ingest/contracts/cli.md): text through the en and es catalogs, stable JSON fields, root only, through the admin socket.

| Command | Output | Exit |
|---|---|---|
| `aztarn collector api-token create --name NAME [--permission P]… [--node NODE]… [--ttl D] [--json]` | The token, once, with its permissions, nodes and expiry | 0; 1 not valid (AZ-1153); 5 not running; 6 denied; 7 limit (AZ-1351); 9 audit not written (AZ-1152) |
| `aztarn collector api-token list [--all] [--json]` | ID, name, permissions, nodes, creation, last use, expiry, state; `--all` adds expired and revoked ones | 0; 5; 6 |
| `aztarn collector api-token revoke ID` | Confirmation, with the streams and jobs that were ended and the private saved searches that were deleted | 0; 5; 6; 8 unknown (AZ-1350); 9 |
| `aztarn collector access-record verify [--json] [--config PATH] [--standalone]` | Files and records, or the first one that differs from the chain | 0 no difference, or no records; 1 a difference, or the files cannot be read; 2 configuration |

- `--permission`: `calls.view` (default), `calls.view_raw`, `deep_search`, `nodes.manage`, `settings.manage`. They are the names of 008 FR-007 in the form that the API uses.
- `calls.view_raw` needs `calls.view`, and `deep_search` needs both. The command refuses an incomplete set and names what is missing (AZ-1153).
- With `--node`, the command prints: "This token sees every call that at least one of these nodes observed, complete, including what other nodes observed. It does not keep customers apart."
- A node that the collector does not know, as an agent or as a HEP source, is accepted with a warning.
- `--ttl`: 1h to 365d, 90d by default. `--json` of `create` adds `nodes_not_enrolled`; of `list`, each token has `id`, `name`, `permissions`, `nodes` (empty: every node), `created_at`, `created_by`, `expires_at`, `last_used_at`, `state` (`valid`, `expired`, `revoked`) and `revoked_at`.
- `aztarn collector status` adds the address of the API, its certificate and expiry, valid tokens, open connections, streams, and deep searches by state. In `--json` they are in `api`, which is absent while `api.enabled` is false: `listen`, `encrypted` (by the collector itself), `certificate_not_after`, `certificate_error` (why newer files are not in use), `tokens`, `connections`, `streams` and `deep_searches` (number by state; states without any are absent).
- `access-record verify` reads the files itself, also while the collector runs or is stopped, because they can be large and the collector must not spend its time on them. `--json` has `files`, `records`, `verified` and `error`.
- `aztarn restore` ends with the number, IDs and names of the API tokens of the backup that are valid here and how to revoke one and, with `--replace`, of those that stay revoked. It says where the previous access record was kept. The warning of `aztarn backup` without encryption also names the hashes of the API tokens and the access record.

> **Added by 006**: `api-token set-permissions`, `definitions` and `statistics` ([contract](../../006-quality-analytics/contracts/configuration.md#commands)). The permissions of a token are no longer fixed at its creation.

> **Added by 005**: `api-token renew` ([contract](../../005-web-ui/contracts/cli.md)). An expiry no longer deletes private saved searches; a revocation does. `aztarn restore` names the tokens that came back expired, because this server did not know them, and how to renew them.

Actions of the audit files: `api_token.create`, `api_token.revoke`, with ID as the target and name, permissions, nodes and expiry in `api_token`, never the secret. Refused attempts are recorded as well. `enrollment_token.create` and `node.revoke` through the API use the actions of 002, with the API token as who: `user` is its name and `api_token` its ID, without `uid`.
