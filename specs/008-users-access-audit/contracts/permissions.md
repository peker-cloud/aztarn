# Contract: Permissions, Roles and Limits

## Permissions

| Name | Allows | Needs | With a limit |
|---|---|---|---|
| `calls.view` | As in 004 | – | yes |
| `calls.view_raw` | Text of the messages, media keys hidden | `calls.view` | yes |
| `deep_search` | As in 004 | both above | yes |
| `audio.listen` (new) | Until 010: see media keys | `calls.view_raw` | yes |
| `findings.acknowledge` | As in 006 | `calls.view` | yes |
| `correlation.manage` | Review links; without a limit, also the settings of 007 | `calls.view` | review only |
| `correlation.send` | As in 007; used by programs | – | no |
| `nodes.manage` | As in 004 | – | no |
| `settings.manage` | As in 006 | – | no |
| `rules.manage` | As in 006 | `calls.view` | no |
| `users.manage` (new) | Users, roles, tenants, tokens of others, mappings, who signs in with a token | – | no |
| `audit.view` (new) | Audit viewer and its export | – | no |
| `alerts.manage` (since 009) | Alert rules, group action, test of destinations | `calls.view` | no |
| `alerts.silence` (since 009) | Create and end silences | `calls.view` | yes, only what is theirs |

"No" means: refused when it is saved for a user, mapping or new token with a limit (AZ-1707). A token from before keeps what it has, and the answer to such a request is still AZ-1322.

A role itself has no limits, so the combination is checked when it reaches a person.

## Built-in roles

| | viewer | operator | listener | admin |
|---|---|---|---|---|
| `calls.view` | ● | ● | ● | ● |
| `calls.view_raw`, `deep_search`, `findings.acknowledge`, `alerts.silence` | | ● | ● | ● |
| `audio.listen` | | | ● | ● |
| The others | | | | ● |
| Second factor required | | | | ● |

## Rules of giving (FR-019)

1. Somebody gives only permissions that they have, and limits inside their own. As `users.manage` has no limit, in practice this concerns the tokens that people create for themselves.
2. Somebody who gives another person a one-time password, removes their second factor or enables their account has every permission of that account (AZ-1710): otherwise they could sign in as somebody with more.
3. There is always one active local user without limits and with `users.manage`, whose setup is complete. What would leave none gives AZ-1706, also through a change of a role, a new password or the removal of the second factor by somebody else. Only `aztarn collector user recover` can do that with the last one.
4. A token of a person: permissions and limits at each request are what the token and the person both have. When an owner is given to a token, the screen says what the token would lose.
5. A token cannot create, renew or change anything under `/me` (AZ-1716), whatever its permissions. With `users.manage` it uses `/tokens`, under rule 1 with its own permissions.

## What a limit reaches

The table of [R-07](../research.md#r-07-limits-by-tenant-trunk-and-node-fr-009). For a limited person:

- A trunk or tenant of others is `null`, with `trunk_hidden` or `tenant_hidden` beside it. On screen: "Other trunk".
- Lists, suggestions and totals contain only what is theirs.
- Asking for a call, trunk, node or tenant outside gives the same answer as one that does not exist.
- A search whose range begins before `since` of their tenants has `data_since` in the answer, and a line on screen.
