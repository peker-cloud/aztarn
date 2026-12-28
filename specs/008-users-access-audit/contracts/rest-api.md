# Contract: API

Additions to [004](../../004-search-api/contracts/rest-api.md), with its rules. Everything under `users.manage` and `audit.view` is refused to somebody with a limit.

| Method and path | Permission | Record |
|---|---|---|
| `GET /me` | any identity | – |
| `GET /me/sessions`, `DELETE /me/sessions/{id}` | any user | access |
| `GET`, `POST /me/tokens`; `POST /me/tokens/{id}/renew`; `DELETE /me/tokens/{id}` | any user | audit |
| `GET`, `POST /users`; `GET`, `PUT`, `DELETE /users/{id}` | `users.manage` | audit |
| `POST /users/{id}/reset-password`, `/remove-second-factor`, `/unlock`, `/end-sessions` | `users.manage` | audit |
| `GET`, `POST /roles`; `PUT`, `DELETE /roles/{id}` | `users.manage` | audit |
| `GET`, `POST /sso/mappings`; `PUT`, `DELETE /sso/mappings/{id}` | `users.manage` | audit |
| `GET /sso/providers` | `users.manage` | – |
| `POST /sso/providers/{name}/test` | `users.manage` | access |
| `GET`, `POST /tokens`; `PUT /tokens/{id}/owner`; `POST /tokens/{id}/renew`; `DELETE /tokens/{id}` | `users.manage` | audit |
| `GET`, `PUT /sign-in/tokens` | `users.manage` | audit |
| `GET /tenants` | `calls.view` | – |
| `GET /audit` | `audit.view` | access |
| `GET /audit/export` | `audit.view` | audit |

`any user` means the session of a person; a token with an owner can only read there (AZ-1716 otherwise). `any identity` and `any user` are new kinds of rule in the table (`access.Rule`), so that a row still has to say who may use it.

There is no endpoint to sign in, to choose the own password or to enroll a second factor (FR-027): a program uses a token.

## Users

```json
{"id": "9f2c…", "name": "maria", "display_name": null, "kind": "local", "provider": null, "state": "active",
 "roles": ["operator"], "limits": {"tenants": ["customer-a"], "trunks": [], "nodes": []},
 "second_factor": true, "setup_pending": false, "locked_until": null, "last_sign_in_at": "…", "created_at": "…", "version": 3}
```

- `POST` takes `name`, `display_name`, `roles`, `limits`; the answer has `one_time_password` once.
- `PUT` takes the same and `state`, with `version` (AZ-1705 when it is not the current one). For an account of a provider only `state` and `display_name`: roles and limits come from its groups (AZ-1708).
- `DELETE` only when `disabled` (AZ-1709). The answer counts what was deleted, and the shared searches that changed owner.
- `reset-password` gives a new `one_time_password` and ends the sessions.

## Test of a provider

`POST /sso/providers/{name}/test` checks the connection, the certificate and, with OIDC, the keys. With LDAP it takes `name` and also answers `found`, `groups`, `mappings`, `roles` and `limits` of that person, without creating anything. With OIDC, that part is the trial of the page `/sso`.

## Tokens

As in the command of 004, with `owner`, `limits`, `effective` (what it can do now, with its owner) and `stops_at` (when the groups of the owner have to be confirmed, or `null`). `POST` and `renew` give `token` once. `PUT …/owner` takes `user` (or `null`); saved searches and preferences pass to a user who has none with the same name, otherwise the name gets a number.

`GET /me/tokens` and the others under `/me` only see one's own; any other ID gives 404.

## Tenants

They are changed with `PUT /definitions` (006), section `tenants`, with `users.manage`. `POST /definitions/preview` says how many recent calls each tenant would have, how many two of them, and how many none. `GET /tenants` lists those in reach, with `label`, `trunks`, `nodes`, `since`.

`tenant:` in the search language works as `trunk:`; `tenant:none` finds the calls without one, and for a limited person nothing.

## Audit

`from` and `to` (required), `user`, `token`, `action`, `object` (exact text inside the record: a call, a number, a name), `address`, `result`, `record` (`administrative`, `access`; both by default), `limit` (≤ 1,000), `cursor`. Newest first.

```json
{"records": [{"at": "…", "record": "access", "who": {"kind": "user", "id": "9f2c…", "name": "maria", "token": null},
  "from": "192.0.2.10", "client": "…", "action": "call.read_raw", "object": {"call": "…"}, "changes": [], "result": "ok", "code": null}],
 "next": null, "partial": false, "chain": {"administrative": "ok", "access": "ok", "checked_at": "…"}}
```

- `partial` when the 10 s ended; the cursor goes on.
- `chain` is the last verification, done at start and once a day: `ok`, or `altered` with the file and line.
- The export has the same filters and `format` (`csv`, `json`). In CSV, a text that begins with `=`, `+`, `-` or `@` gets an apostrophe in front, so that a spreadsheet does not run it.

## Changes to what exists

- `GET /calls…`, `/live/calls`: `tenant`, `tenant_out`, `trunk_hidden`, `tenant_hidden`; `data_since`.
- Messages: `keys_hidden` (bool).
- Quality and concurrency: `by=tenant` and the parameter `tenant`; `counted_twice` when a limit makes it possible.
- Saved searches: `roles` (list, can be empty) beside `shared`; `shared: true` stays as "with everybody that can view calls". One of a limited person only reaches people whose limits contain theirs (FR-023).
- Overrides of rules accept `scope.tenant`.

## Errors

| Code | Status | Meaning |
|---|---|---|
| AZ-1701 | 401 | Sign-in not accepted; the same for every reason. Replaces AZ-1400 for accounts |
| AZ-1702 | 503 | Too many sign-ins at once: try again |
| AZ-1703 | 422 | Password not accepted, with the reason |
| AZ-1704 | 422 | The code of the second factor is not right (only while enrolling) |
| AZ-1705 | 409 | Somebody changed it meanwhile |
| AZ-1706 | 409 | It would leave no administrator |
| AZ-1707 | 422 | This permission cannot have a limit |
| AZ-1708 | 409 | It comes from the groups of the provider |
| AZ-1709 | 409 | Disable the account first |
| AZ-1710 | 422 | Not a permission or limit that you have |
| AZ-1711 | 409 | Limit of users, roles, mappings or tokens reached |
| AZ-1712 | 403 | Tokens only open the monitoring screen |
| AZ-1713 | 403 | None of your groups gives access |
| AZ-1714 | 502 | The provider did not answer, or its answer is not valid |
| AZ-1715 | 422 | Name not valid or in use |
| AZ-1716 | 403 | This needs the session of a person, not a token |

Events: AZ-1720 (provider does not answer, and when it does again), AZ-1721 (a record was altered or removed from outside), AZ-1722 (records deleted by age or size), AZ-1723 (records not forwarded).
