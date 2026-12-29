# Data Model: Users, Access Control and Audit

Decisions: [research.md](./research.md). Files are in the state directory of the collector, mode 0600.

## User (`accounts.json`)

| Field | Type | Rule |
|---|---|---|
| `id` | 8 bytes, hexadecimal | Never used again |
| `name` | text 1–64 | Letters, digits and `. _ - @`; compared without case; unique among the local ones. Of a provider: what it says, with `-` for any other character |
| `display_name` | text ≤ 100 | Can be absent |
| `kind` | `local`, `provider` | Never changes |
| `provider`, `subject` | text | Only of `provider`; unique together |
| `state` | `active`, `disabled` | |
| `mappings` | list of mapping IDs | Only of `provider`: those that matched at the last check of its groups. The groups themselves are not kept |
| `roles` | list of role IDs, 0–16 | Of a provider: the sum of its mappings, at most 100 |
| `limits` | Limits | Of a provider: the sum of its mappings, at most 1,000 of each kind |
| `password` | argon2id with its parameters | Only `local` |
| `must_change`, `password_until` | bool, time | One-time password, 24 h |
| `totp` | secret, `last_step`, `enrolled_at` | Absent without a second factor |
| `recovery` | list ≤ 10 of SHA-256 | |
| `generation` | integer | Grows with a new password or a removed second factor; ends other sessions |
| `groups_checked_at` | time | Only of `provider`: when its groups were last confirmed (FR-017). Absent: the access was withdrawn, by its groups, by the provider or because no mapping is left. Everything of theirs ends with the reason `withdrawn`, their tokens stop, and the next sign-in that is accepted brings it back |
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

`id`, `provider` (name in the configuration), `group` (text ≤ 512, exact), `roles` (1–16), `limits`, `version` (as that of a role). Someone with several gets the sum. When one of them has no limits, there is none. `provider` and `group` do not change: for another group there is another mapping. A change or the end of a mapping reaches at once whoever has it; a new one, at the next check of the groups.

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

`owner` (user ID, can be absent), `tenants`, `trunks` (beside `nodes`). A file of the previous version opens unchanged. `name` is unique among the valid tokens of the same owner, and among those without one.

## Session (`sessions.json`, additive)

`identity.kind` also `user`. `kind` also `setup` (15 minutes, not kept over a restart). `provider_until` (end by `sso.session_max`). `permissions`: those that its person had when its secret was made; with more of them it gets another secret, and the former one works for one minute more, for what the open page still asks for (R-05).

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
| `quality_minute`, `quality_quarter` | `tenant` | Empty in the rows of 006. With a value, `scope` is `total`, `node`, `trunk` or `destination`. First column of the index `(tenant, scope, trunk, at)` |

## Audit record (002, additive)

`actor` gains `kind` (`process`, `token`, `user`), `id`, `from`, `client` (User-Agent, ≤ 256) and `token` (when a user acts through one). `changes` as today. New actions:

`user.create`, `user.change`, `user.disable`, `user.enable`, `user.delete`, `user.password`, `user.second_factor`, `user.unlock`, `user.sessions_end`, `role.create`, `role.change`, `role.delete`, `mapping.create`, `mapping.change`, `mapping.delete`, `api_token.owner`, `sign_in.tokens` (R-14), `audit.export`, `audit.expired` (period, reason, last hash).

A record `audit.expired` has `expired`: `from`, `to`, `records`, `reason` (`age`, `size`) and `last_sha256`.

Passwords, codes, secrets and their hashes are never in a record.

## Access record (004, additive)

`who.kind` also `user`; `who.token`; `client`. `session.begin` gains `object.method` (`password`, `token`, `oidc`, `ldap`), `object.provider` and, for a provider, `object.groups` (≤ 50) and the roles that they gave. A sign-in that is not accepted is `access.denied` with its code and `object.method`, and for a provider `object.provider` and `object.groups`, so that a refusal for lack of a mapping can be explained; the name that was typed is recorded only when the account exists, because people type passwords there by mistake.

`audit.search` is a search of the viewer, once and not per page, with its filters in `object.query`. `records.expired` says which period was deleted, with `object.from`, `object.to`, `object.reason` (`retention`, `size`, or `earlier_version` once after an upgrade from a version that did not record it) and `object.last_sha256`, that of the end of what was deleted.

`sso.test` is a look at what a person of a provider would get, by name in a directory or by a trial sign-in, with `object.method`, `object.provider`, `object.groups` and `object.roles`: it leaves neither an account nor a session. The trial is recorded when its result is shown, once.

Opening a call leaves `call.open`, in every way of opening it (page, analysis, legs, comparison, API) and also for who may not read SIP messages: once an hour for each identity and call, so that a page that follows a call in progress does not fill the record. Reading its captured text leaves `call.read_raw` as until now, once per visit (005). Who opened a call is in both; the button of the call looks for the call in the actions `call.*`.

The hour is kept in memory for 10,000 pairs of identity and call; the oldest is forgotten first, and a restart forgets them: that only leaves one more record.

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
