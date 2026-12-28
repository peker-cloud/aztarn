# Data Model: Users, Access Control and Audit

Decisions: [research.md](./research.md). Files are in the state directory of the collector, mode 0600.

## User (`accounts.json`)

| Field | Type | Rule |
|---|---|---|
| `id` | 8 bytes, hexadecimal | Never used again |
| `name` | text 1–64 | Letters, digits and `. _ - @`; compared without case; unique among those of its kind and provider |
| `display_name` | text ≤ 100 | Can be absent |
| `kind` | `local`, `provider` | Never changes |
| `provider`, `subject` | text | Only of `provider`; unique together |
| `state` | `active`, `disabled` | |
| `roles` | list of role IDs, 0–16 | Of a provider: those of the last check of its groups |
| `limits` | Limits | |
| `password` | argon2id with its parameters | Only `local` |
| `must_change`, `password_until` | bool, time | One-time password, 24 h |
| `totp` | secret, `last_step`, `enrolled_at` | Absent without a second factor |
| `recovery` | list ≤ 10 of SHA-256 | |
| `generation` | integer | Grows with a new password or a removed second factor; ends other sessions |
| `groups_checked_at` | time | Only of `provider`: when its groups were last confirmed (FR-017) |
| `version` | integer | A change based on an older one gives AZ-1705 |
| `created_at`, `created_by`, `changed_at` | | |

`last_sign_in_at` is in `account-use.json`.

```text
(created) ──> active ──disable──> disabled ──delete──> (removed; ID kept 1 year)
                ^────────enable──────┘
```

## Limits

`tenants` ≤ 100, `trunks` ≤ 100, `nodes` ≤ 100. All empty: everything. A name that no longer exists stays and matches nothing: a limit never becomes wider by itself.

## Role (`accounts.json`)

`id`, `name` (1–64, unique), `permissions` (closed list, each with those that it needs), `second_factor` (bool), `built_in` (bool), `version` (a change based on an older one gives AZ-1705). Built-in: `viewer`, `operator`, `listener`, `admin`; they are in the program, not in the file.

## Mapping (`accounts.json`)

`id`, `provider` (name in the configuration), `group` (text ≤ 512, exact), `roles` (1–16), `limits`, `version` (as that of a role). Someone with several gets the sum. When one of them has no limits, there is none.

## Sign-in with tokens (`accounts.json`)

`state`: `until_first_admin` (the start), `monitoring`, `always` (R-14).

## Saved search (004, additive)

`roles`: list of role IDs, 0–16, beside `shared`. A role that is deleted leaves the list.

## Tenant (`definitions.json`, section `tenants`)

| Field | Rule |
|---|---|
| `name` | As that of a trunk; fixed. `none` and `other` are reserved |
| `label` | ≤ 100, can be absent |
| `trunks`, `nodes` | Names; the trunks exist; each one in one tenant at most |
| `since` | When it got its first trunk or node; written by the collector |

## API token (`api-tokens.json`, additive)

`owner` (user ID, can be absent), `tenants`, `trunks` (beside `nodes`). A file of the previous version opens unchanged.

## Session (`sessions.json`, additive)

`identity.kind` also `user`. `kind` also `setup` (15 minutes, not kept over a restart). `provider_until` (end by `sso.session_max`).

## In memory

| What | Life |
|---|---|
| Waits of sign-in, by name | Until the wait ends and one hour passes |
| Sign-ins at an OIDC provider | 10 minutes |
| Refresh tokens | That of the session |

## Call (003, additive)

| Column | Type | Null | Rule |
|---|---|---|---|
| `tenant` | text | yes | Exists. Of the incoming trunk; else of the outgoing one; else of the node that observed it first |
| `tenant_out` | text | yes | Of the outgoing trunk, when it is different from `tenant` |

Index `call_tenant_out`, only on days created from then on, as `call_trunk_out`. Archive: additive column.

## Statistics (002, 006, additive)

| Table | Column | Rule |
|---|---|---|
| `minute_aggregate` | `tenants`, `trunks` | Set of the call, empty when it has none. A new row for each different set |
| `quality_minute`, `quality_quarter` | `tenant` | Empty in the rows of 006. With a value, `scope` is `total`, `node`, `trunk` or `destination` |

## Audit record (002, additive)

`actor` gains `kind` (`process`, `token`, `user`), `id`, `from`, `client` (User-Agent, ≤ 256) and `token` (when a user acts through one). `changes` as today. New actions:

`user.create`, `user.change`, `user.disable`, `user.enable`, `user.delete`, `user.password`, `user.second_factor`, `user.unlock`, `user.sessions_end`, `role.create`, `role.change`, `role.delete`, `mapping.create`, `mapping.change`, `mapping.delete`, `api_token.owner`, `sign_in.tokens` (R-14), `audit.export`, `audit.expired` (period, reason, last hash).

Passwords, codes, secrets and their hashes are never in a record.

## Access record (004, additive)

`who.kind` also `user`; `who.token`; `client`. `session.begin` gains `object.method` (`password`, `token`, `oidc`, `ldap`), `object.provider` and, for a provider, `object.groups` (≤ 50) and the roles that they gave. A sign-in that is not accepted is `access.denied` with its code and `object.method`, and for a provider `object.provider` and `object.groups`, so that a refusal for lack of a mapping can be explained; the name that was typed is recorded only when the account exists, because people type passwords there by mistake.

## Bounds

| What | Limit | Setting |
|---|---|---|
| Users; roles; mappings; tenants | 2,000; 100; 500; 200 | fixed |
| Tokens | 200 valid | `api.max_tokens` |
| Tokens of one person | 20 | fixed |
| Password checks at once; waiting | 2; 100 for 5 s | fixed |
| Accounts with a wait; other names with a wait | as many as users; 10,000 | fixed |
| Sessions `setup` | 3 by person, 500 in all | fixed |
| Refresh tokens in memory | one by session | that of the sessions |
| Sign-ins at a provider in progress | 1,000 | fixed |
| Requests to a provider | 10 at once, 10 s, answers ≤ 1 MiB | fixed |
| Groups of a person that are read | 1,000 | fixed |
| Administrative record | 365 days, 256 MiB | `storage.retention.audit`, `audit.max_bytes` |
| Access record | 90 days, 256 MiB | as in 004 |
| Audit search | 10 s, 1,000 per page, one at a time per person | fixed |
| Audit export | 100,000 records | fixed |
| Syslog queue | 10,000 records | fixed |
