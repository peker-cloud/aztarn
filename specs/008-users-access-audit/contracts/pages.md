# Contract: Pages

Additions to [005](../../005-web-ui/contracts/pages.md), inside its frame and rules. Texts in the catalogs, en and es.

| Page | Permission | Content |
|---|---|---|
| `/sign-in` | public | Name and password; one button for each OIDC provider; choice of directory when there is LDAP; "Use a token" apart, with what it opens today. Without users: the command to run |
| `/sign-in/code` | session `setup` | Code of the second factor, or a recovery code |
| `/sign-in/password` | session `setup` | Choose a password |
| `/sign-in/enroll` | session `setup` | QR and key, code to confirm, recovery codes once |
| `/sso/{name}`, `/sso/{name}/callback` | public | Goes to the provider and returns |
| `/account` | any user | Password, second factor, open sessions, own tokens and when they stop without a new sign-in. The preferences of 005 stay on their page |
| `/users`, `/users/{id}` | `users.manage` | List with search and state; roles, limits, sessions, tokens; the actions |
| `/roles`, `/roles/{id}` | `users.manage` | Permissions grouped with what each allows; who has the role; clone |
| `/tenants`, `/tenants/edit`, `POST /tenants/preview` | `users.manage` | Tenants with trunks and nodes, preview, calls without a tenant |
| `/tokens` | `users.manage` | All tokens, those without an owner first |
| `/sso` | `users.manage` | State of each provider, mappings, test: by name with LDAP, trial sign-in with OIDC |
| `/audit` | `audit.view` | Filters, list, record in full, export, state of the chain |

The navigation gains one entry, "Access", which leads to these pages, and "Audit". Without permission neither is shown.

## Routes

As in [007](../../007-leg-correlation/contracts/pages.md). None is for the monitoring screens. "– (user)" is a person with an account; the steps of a sign-in also need a session `setup`.

| Method and path | Permission | Whole | Record | What |
|---|---|---|---|---|
| `GET /sign-in/code`, `GET /sign-in/password`, `GET /sign-in/enroll` | – (user) | no | – | The step that the sign-in needs next; `next` |
| `POST /sign-in/code`, `POST /sign-in/password`, `POST /sign-in/enroll` | – (user) | no | `session.begin`, `session.end` | `code`; `new`, `again`; `code` |
| `POST /sign-in/cancel` | – (user) | no | `session.end` | Leaves a sign-in halfway |
| `GET /account`, `GET /account/second-factor` | – (user) | no | – | The own account |
| `POST /account/password`, `POST /account/second-factor`, `POST /account/second-factor/remove`, `POST /account/recovery-codes` | – (user) | no | – (audit) | `current`, and `new`, `again` or `code` |
| `POST /account/sessions/end` | – (user) | no | `session.end` | `id`, or all the others |
| `GET /account/tokens/{id}` | – (user) | no | – | An own token |
| `POST /account/tokens`, `POST /account/tokens/{id}/action` | – (user) | no | – (audit) | `name`, `ttl`, `permission`, `tenant`, `trunk`, `node`; `do` is `renew` or `revoke` |
| `GET /tokens`, `GET /tokens/{id}` | `users.manage` | yes | – | With `owner`, what the token would lose with that person |
| `POST /tokens`, `POST /tokens/{id}/action`, `POST /tokens/{id}/owner` | `users.manage` | yes | – (audit) | As the own ones, with `owner`; `user` |
| `GET /sso/{name}` | public | – | – | Goes to the provider; `next`, `zone`; with `trial`, for `users.manage` only, nobody signs in |
| `GET /sso/{name}/callback` | public | – | `session.begin`, `session.end` | The provider returns here with `code`, `state`, or `error`; any other parameter is left aside |
| `GET /sso` | `users.manage` | yes | `sso.test` | Providers and mappings; `trial` shows the result of a trial sign-in, once |
| `GET /sso-mappings/{id}` | `users.manage` | yes | – | One mapping |
| `POST /sso-mappings`, `POST /sso-mappings/{id}`, `POST /sso-mappings/{id}/delete` | `users.manage` | yes | – (audit) | `provider`, `group`, `role`, `tenant`, `trunk`, `node`, `version` |
| `POST /sso-providers/{name}/test` | `users.manage` | yes | `sso.test` | `name`, for a directory |
| `GET /users`, `GET /users/{id}`, `GET /users/{id}/delete` | `users.manage` | yes | – | `find`, `state` |
| `POST /users`, `POST /users/{id}`, `POST /users/{id}/action`, `POST /users/{id}/delete`, `POST /users/sign-in-tokens` | `users.manage` | yes | – (audit) | Changes carry `version`; `do` is the action |
| `GET /roles`, `GET /roles/{id}` | `users.manage` | yes | – | `like` clones |
| `POST /roles`, `POST /roles/{id}`, `POST /roles/{id}/delete` | `users.manage` | yes | – (audit) | `name`, `permission`, `second_factor`, `version` |
| `GET /tenants`, `GET /tenants/edit` | `users.manage` | yes | – | `tenant` |
| `POST /tenants` | `users.manage` | yes | – (audit) | `version`, `name`, `label`, `trunk`, `node`, `remove` |
| `POST /tenants/preview` | `users.manage` | yes | `search` | What the change would do with recent calls |
| `GET /audit` | `audit.view` | yes | `audit.search` | Both records, the newest first: `object`, `user`, `action`, `record`, `result`, `address`, `token`, and the range |
| `GET /audit/export` | `audit.view` | yes | – (audit) | The same filters, and `format` |

## Rules

- **Leaving**: "Disable" is the main action, with "Keeps everything and can be undone". "Delete…" appears only on a disabled account, on a page of its own that lists what is lost and what stays.
- **Secrets shown once** (one-time password, token, recovery codes) have a button to copy them and say that they will not be shown again. The answer is not stored by the browser.
- **Limits**: beside the nodes, the sentence of FR-009: "A call that passes through one of these nodes is visible whole, whoever it belongs to. To keep customers apart, use tenants."
- **Shared calls**: `/tenants` says that a call between two tenants is visible to both, with numbers and addresses.
- **A limited person** sees no trace of tenants, unless a call has an "Other trunk".
- **Totals that may count a call twice** say so under the number.
- **Colors**: the state of an account, a refusal or a wait is text and mark in neutral colors (005 FR-006). SIP codes stay as they are.
- **The forms work without scripts**, and with a keyboard and a screen reader. Password fields accept password managers (`autocomplete`) and pasting.
- Hidden keys appear as `[hidden]` with "Media key hidden: it needs the permission to listen".
