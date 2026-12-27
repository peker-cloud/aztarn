# Contract: Commands

| Command | Result | Exit |
|---|---|---|
| `aztarn collector api-token renew ID [--ttl D] [--json]` | The new token, once, with its name, permissions, nodes and expiry, and how many sessions and streams ended | 0; 1 not valid (AZ-1153); 5 not running; 6 denied; 7 limit (AZ-1351); 8 unknown (AZ-1350) or not renewable (AZ-1404); 9 audit not written (AZ-1152) |
| `aztarn version [--config FILE]` | Version, commit, date of the source, license and address of the source code (FR-017a). `--version` does the same. The address is that of the configuration of the host, or of `FILE`; without either, that of the build | 0; 1 unknown argument |

- `--ttl`: as in `create`, 1h to 365d, 90d by default.
- `list` adds `renewed_at` and `expires_soon` in `--json`, and marks tokens that expire in 14 days or less.
- `revoke` also names the sessions that ended, and deletes private saved searches and preferences. An expiry no longer deletes them (changes [004 cli.md](../../004-search-api/contracts/cli.md)).
- `create --permission` does not change. The help of `create` says which permissions a person needs to use the screens.
- `aztarn collector status` adds `ui`: enabled, sessions by kind, open panels and boards. In `--json`, `ui` is absent while the API is turned off.
- `aztarn restore --replace` keeps, for a token on both sides, the record with the higher generation, and names those that kept a newer secret. In any restore, a token that this server does not know, or a renewal that it never saw, comes back expired; the command names them and says how to renew them.

Audit: `api_token.renew`, with the fields of `api_token.create`.
