---
title: SSO and tokens
section: 7
status: complete
---

# SSO and tokens

Programs use the [API](../integrations/api-guide.md) with a token. Tokens are managed with commands on the host of the collector, by root or the members of the group of its admin socket. Users, roles and single sign-on arrive with specification 008.

## Create a token

```bash
sudo aztarn collector api-token create --name wallboard
sudo aztarn collector api-token create --name support-tool --permission calls.view --permission calls.view_raw --node edge-a --ttl 30d
```

The token is shown once and cannot be recovered: the collector keeps only a hash of it. Give each program a token of its own, with a name that tells which program it is. Then you can revoke one without touching the others, and the access record tells them apart.

| Permission | Allows |
|---|---|
| `calls.view` | Search calls and requests outside calls, counts, the list of nodes. The default |
| `calls.view_raw` | See the text of the SIP messages. It needs `calls.view` |
| `deep_search` | Search inside the messages. It needs both of the above |
| `nodes.manage` | Create enrollment tokens and revoke nodes |
| `settings.manage` | Read the state, events and storage of the collector |

Without `--ttl` a token is valid for 90 days. It can be from 1 hour to 365 days. At most 200 are valid at a time (`api.max_tokens`).

### Limit a token to nodes

`--node`, once for each node, limits what a token finds. It sees every call that at least one of these nodes observed, complete, with what other nodes observed of it. Any other call is answered as if it did not exist.

**This does not keep customers apart.** A call that passes through an allowed node is visible whole, whoever it belongs to.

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

It takes effect at once: the next request is refused. Creating and revoking leave a record in the [audit log](../security/audit-log.md); if the record cannot be written, nothing is done.

To replace a token before it expires, create the new one, change the program, and revoke the old one when the list shows that it is no longer used. Its private [saved searches](../user-guide/search.md#save-a-search) are deleted with it: share those that you want to keep. After restoring a backup on a new host, look at the tokens that came back: see [Backup and restore](../operations/backup-and-restore.md).

## If a token was exposed

1. Revoke it.
2. Look at what it was used for. The access record has one line for each search and each call that was opened, with the ID of the token:

   ```bash
   sudo grep -rh TOKEN_ID /var/lib/aztarn/collector/access/
   ```

3. Create another one, with the fewest permissions that the program needs.
