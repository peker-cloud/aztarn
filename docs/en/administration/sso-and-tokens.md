---
title: SSO and tokens
section: 7
status: complete
---

# SSO and tokens

Programs use the [API](../integrations/api-guide.md) with a token, and people sign in to the web interface with one. Tokens are managed with commands on the host of the collector, by root or the members of the group of its admin socket. Users, roles and single sign-on arrive with specification 008.

## Create a token

```bash
sudo aztarn collector api-token create --name wallboard
sudo aztarn collector api-token create --name support-tool --permission calls.view --permission calls.view_raw --node edge-a --ttl 30d
```

The token is shown once and cannot be recovered: the collector keeps only a hash of it. Give each program and each person a token of their own, with a name that tells who it is. Then you can revoke one without touching the others, and the access record tells them apart.

| Permission | Allows |
|---|---|
| `calls.view` | Search calls and requests outside calls, counts, the list of nodes. The default |
| `calls.view_raw` | See the text of the SIP messages. It needs `calls.view` |
| `deep_search` | Search inside the messages. It needs both of the above |
| `nodes.manage` | Create enrollment tokens and revoke nodes |
| `settings.manage` | Read the state, events and storage of the collector. Define [trunks, numbers and destinations](trunks.md) |
| `rules.manage` | Change the [analysis rules](analysis-rules.md), their thresholds and profiles. It needs `calls.view` |
| `findings.acknowledge` | Mark findings as seen. It needs `calls.view` |
| `correlation.manage` | [Confirm and reject links](../user-guide/correlation.md#review-links) between legs, and change the [correlation settings](correlation-settings.md). It needs `calls.view` |
| `correlation.send` | [Send pairs of Call-IDs](../integrations/correlation-sources.md#send-pairs) that belong to one call. For programs: it needs no other permission and shows no call. It cannot be limited to nodes |

Without `--ttl` a token is valid for 90 days. It can be from 1 hour to 365 days. At most 200 are valid at a time (`api.max_tokens`).

### Limit a token to nodes

`--node`, once for each node, limits what a token finds. It sees every call that at least one of these nodes observed, complete, with what other nodes observed of it. Any other call is answered as if it did not exist.

**This does not keep customers apart.** A call that passes through an allowed node is visible whole, whoever it belongs to.

## A token for a person

A person signs in to the web interface with a token of their own. Its permissions decide which screens they get:

| The person | Permissions |
|---|---|
| Searches and follows calls | `calls.view` |
| Reads the SIP messages as well | `calls.view`, `calls.view_raw` |
| Searches inside the messages | The two above and `deep_search` |
| Enrolls and revokes nodes | `nodes.manage`, and those of the calls if they need them |
| Looks at the state of the collector | `settings.manage` |
| Changes the thresholds of the rules | `calls.view`, `rules.manage` |
| Reviews links between legs | `calls.view`, `correlation.manage` |

```bash
sudo aztarn collector api-token create --name maria --permission calls.view --permission calls.view_raw --ttl 180d
```

Then they open the address of the collector, which is that of the API without `/api/v1` (`http://127.0.0.1:9063` on the host itself), and enter the token. Send it over a channel that others do not read.

- **The session lasts** 12 hours without use and 7 days in total (`ui.session_idle`, `ui.session_max`). A live panel that updates by itself is no use.
- **Monitoring screen**: this option of the sign-in form is for a wall display. It has no limit of time and opens only the live panel. It ends with its token, so give it one of its own with `calls.view`.
- A person can have 20 sessions. One more ends the one that was used least recently.
- `ui.enabled: false` turns the web interface off and leaves the API.

## Change the permissions of a token

```bash
sudo aztarn collector api-token set-permissions TOKEN_ID --permission calls.view --permission calls.view_raw --permission rules.manage
```

The list replaces the one that the token had, so write all of them. The token itself, its name, its nodes and its end stay, and the person does not have to sign in again.

What a removed permission allowed ends at once: live streams that needed it are closed, and running deep searches are cancelled. The permissions of an expired or revoked token cannot be changed (AZ-1404).

The change is in the audit log with the permissions before and after.

## Renew a token

```bash
sudo aztarn collector api-token renew TOKEN_ID --ttl 180d
```

The command shows a new token once. The previous one stops working at once, and its sessions and live streams end. The ID, the name, the permissions, the nodes, the saved searches and the preferences stay.

From 14 days before the end, the web interface tells the person the date and the ID to ask for, and `api-token list` marks the token. An expired token can be renewed for 90 days, while `list --all` shows it. A revoked one cannot (AZ-1404): create another.

## See the tokens

```bash
sudo aztarn collector api-token list
sudo aztarn collector api-token list --all --json
```

The list has the permissions, the expiry and the last use of each token, but not the token itself. `--all` adds the expired and revoked ones. The time of the last use is written every five minutes. A token that nobody used for weeks can probably be revoked.

## Revoke a token

```bash
sudo aztarn collector api-token revoke TOKEN_ID
```

It takes effect at once: the next request is refused, and sessions and live streams end. Creating, renewing, changing and revoking leave a record in the [audit log](../security/audit-log.md); if the record cannot be written, nothing is done.

Its private [saved searches](../user-guide/search.md#save-a-search) are deleted with it, and so are its preferences: share the searches that you want to keep. If a program cannot stop while its token changes, do not renew it: create a second token, change the program, and revoke the first one when the list shows that it is no longer used. After restoring a backup on a new host, renew the tokens that are still in use, which come back expired: see [Backup and restore](../operations/backup-and-restore.md).

## If a token was exposed

1. Revoke it.
2. Look at what it was used for. The access record has one line for each search and each call that was opened, with the ID of the token:

   ```bash
   sudo grep -rh TOKEN_ID /var/lib/aztarn/collector/access/
   ```

3. Create another one, with the fewest permissions that the program needs.
