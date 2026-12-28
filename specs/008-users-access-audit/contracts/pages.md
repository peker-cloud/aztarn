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
| `/tenants` | `users.manage` | Tenants with trunks and nodes, preview, calls without a tenant |
| `/tokens` | `users.manage` | All tokens, those without an owner first |
| `/sso` | `users.manage` | State of each provider, mappings, test: by name with LDAP, trial sign-in with OIDC |
| `/audit` | `audit.view` | Filters, list, record in full, export, state of the chain |

The navigation gains one entry, "Access", which leads to these pages, and "Audit". Without permission neither is shown.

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
