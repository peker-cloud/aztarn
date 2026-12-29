# Contract: Configuration, Commands and Metrics

## Keys of the collector

| Key | Default | Reload | Rule |
|---|---|---|---|
| `sign_in.lock_max` | `15m` | sighup | 1 minute to 24 hours |
| `sign_in.one_time_password` | `24h` | sighup | 1 hour to 7 days |
| `sso.public_url` | – | restart | `https`, or `http` on this host. Required with OIDC |
| `sso.session_max` | `12h` | sighup | 1 hour to 7 days |
| `sso.check_every` | `1h` | sighup | 5 minutes to 24 hours |
| `sso.token_max_unchecked` | `720h` | sighup | 1 day to 365 days. Tokens of people of a provider stop when their groups were not confirmed for this time |
| `sso.oidc[]` | – | restart | `name`, `label`, `issuer` (`https`), `client_id`, `client_secret_env` or `client_secret_file`, `scopes` (`openid profile groups`), `groups_claim` (`groups`), `name_claim` (`preferred_username`), `ca_file` |
| `sso.ldap[]` | – | restart | `name`, `label`, `url` (`ldaps://`, or `ldap://` with `starttls: true`), `ca_file`, `bind_dn`, `bind_password_env` or `bind_password_file`, `user_base`, `user_filter` (with `{name}` once), `id_attribute`, `name_attribute`, `groups` (`member_of` or `search`), `group_base`, `group_filter`, `nested` |
| `audit.max_bytes` | `256MiB` | sighup | At least 32 MiB |
| `audit.syslog.address` | – | sighup | `udp://`, `tcp://`, `tls://`. Empty: off |
| `audit.syslog.ca_file` | – | sighup | |

Up to 8 providers in total. A secret comes from a variable or a file, as those of the platforms of 007, never from the configuration itself. `storage.retention.audit` takes effect with this feature.

Nothing has to be set to use local accounts.

## Commands

By the admin socket, for root, as those of the tokens of 004, with a record.

| Command | Does |
|---|---|
| `aztarn collector user create-admin NAME` | First administrator; also a new one. Prints the one-time password once |
| `aztarn collector user recover NAME` | New one-time password, removes the second factor, enables the account, ends the wait. For any local user |
| `aztarn collector user unlock NAME` | Ends the wait |
| `aztarn collector user list [--json]` | Name, kind, state, roles, limits, last sign-in |
| `aztarn collector user disable NAME`, `enable NAME` | |
| `aztarn collector api-token create … [--owner NAME] [--tenant T] [--trunk T]` | Additions to 004 |
| `aztarn collector api-token set-owner TOKEN_ID NAME` | |
| `aztarn collector sign-in tokens [until-first-admin\|monitoring\|always]` | Shows or changes R-14 |
| `aztarn collector audit verify` | Chain of the administrative record, as `access-record verify` |

The one-time password goes to standard output and nowhere else. With `--json`, in `one_time_password`.

## Metrics

`collector_sign_ins_total{method,result}`, `collector_sign_in_seconds{method}`, `collector_users{state}`, `collector_sessions{kind}` (exists; gains `setup`), `collector_sso_up{provider}`, `collector_sso_requests_total{provider,result}`, `collector_audit_bytes{record}`, `collector_audit_forward_dropped_total`, `collector_access_scope_total{limit}` (`none`, `tenant`, `trunk`, `node`, `mixed`).

`provider` is the name of the configuration. No names of people, groups, tenants or addresses.

## Backup and restore

The backup already takes the state directory; its warning names password hashes and second-factor secrets. Over an existing installation, accounts that it knows as disabled or deleted stay so, and sessions are not restored. An account that both know keeps the password, second factor and recovery codes that it has here, unless those of the backup are newer: a backup must not bring back a password that was replaced or a code that was used. The command names the accounts that stay disabled or deleted. On a new host, accounts work with the password of the backup.
