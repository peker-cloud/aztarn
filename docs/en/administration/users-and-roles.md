---
title: Users and roles
section: 7
status: complete
---

# Users and roles

Each person has an account with a name and a password. Roles say what they can do, and limits, which calls they see. Programs use [API tokens](sso-and-tokens.md).

The accounts are in the state directory of the collector, so signing in and managing them works also when the database does not answer.

## The first administrator

On the host of the collector, as root or a member of the group of its admin socket:

```bash
sudo aztarn collector user create-admin ana
```

The command shows a password that works once, for 24 hours (`sign_in.one_time_password`). With it, Ana chooses her own password, adds a second factor and keeps her recovery codes. From then on she adds the others in **Access**.

While there is no administrator, an [API token](sso-and-tokens.md) opens the whole web interface, as before there were accounts. When the first one has finished, tokens open only the monitoring screen; the API does not change. Under **Access**, **What an API token opens here** you can choose otherwise.

**Create two administrators**, so that one can help the other.

## Add somebody

![The accounts, with their roles, limits and last sign-in](../images/users.png)

**Access**, **New account**: write a name, choose the roles, and give the person the password that appears. It is shown once.

- **Name**: 1 to 64 letters, digits, `.`, `_`, `-` or `@`. It cannot be that of another account, whatever the capitals.
- **Password**: at least 12 characters, and not one of the common ones. There is no other rule, and it does not expire.
- **Limits**: which calls they find: those of some tenants, trunks or nodes. Without any, all. To keep customers apart use [tenants](tenants.md): a call that passes through one of the chosen nodes is visible whole, whoever its customer is.

Nobody can give what they do not have: to reset the password of somebody you need every permission of theirs (AZ-1710).

## Second factor

A code of an application on the phone (TOTP), asked after the password. Everybody can add it in **My account**; a role can require it, and the administrator role does. Whoever has such a role adds it at their next sign-in.

![Adding the second factor: a code to scan, and its key as text](../images/account-factor.png)

The image is drawn by the collector: nothing is asked to another service. With the second factor come 10 recovery codes, each for one sign-in without the phone. The clocks of the server and the phone have to agree to within half a minute.

## After wrong attempts

After five wrong passwords or codes, an account waits 1 minute, then 2, then 4, up to 15 (`sign_in.lock_max`). The person reads the same answer for any reason, so nobody learns which accounts exist. Open sessions go on. **End the wait** in the page of the account, or:

```bash
sudo aztarn collector user unlock ana
```

## Permissions

| Permission | Allows | Needs | With limits |
|---|---|---|---|
| `calls.view` | See calls, findings and quality, live and stored | – | yes |
| `calls.view_raw` | Read the text of the SIP messages, with media keys hidden | `calls.view` | yes |
| `deep_search` | Search inside the text of the messages | Both above | yes |
| `audio.listen` | See the media keys of encrypted calls | `calls.view_raw` | yes |
| `findings.acknowledge` | Mark findings as seen | `calls.view` | yes |
| `correlation.manage` | Review links between legs. Without limits, also their settings | `calls.view` | review only |
| `correlation.send` | Send pairs of Call-IDs. For programs | – | no |
| `nodes.manage` | Enroll and revoke nodes | – | no |
| `settings.manage` | See the state of the collector, and define trunks and numbers | – | no |
| `rules.manage` | Change the analysis rules | `calls.view` | no |
| `alerts.silence` | Silence alerts, and end silences | `calls.view` | their own |
| `alerts.manage` | Change alert rules, and test destinations | `calls.view` | no |
| `users.manage` | Manage accounts, roles, tokens and who signs in | – | no |
| `audit.view` | Read and export the audit | – | no |

The last column says whether somebody with limits can have it. The ones that cannot act on the whole installation (AZ-1707).

## Roles

![The roles, with what each allows](../images/roles.png)

| Role | Allows |
|---|---|
| Viewer | `calls.view` |
| Operator | The viewer, and `calls.view_raw`, `deep_search`, `findings.acknowledge`, `alerts.silence` |
| Listener | The operator, and `audio.listen` |
| Administrator | Everything. It requires the second factor |

These four do not change. To make your own, open one and choose **Make one like it**, or begin with **New role**. Somebody can have several: they add up.

A change takes effect on the next page or request of each person, without signing in again. What they lose ends within 5 seconds: live panels, and deep searches that are running.

A role that somebody has cannot be deleted. There is always one active local administrator without limits (AZ-1706).

## When somebody leaves

1. **Disable the account.** They are out at once: sessions, live panels and deep searches end. Everything else stays, and it can be enabled again.
2. **Delete it** later, if at all. A disabled account cannot sign in, so deleting only removes its data.

| Lost when it is deleted | Kept |
|---|---|
| Password and second factor | What the person did, in both [records](../security/audit-log.md), with the name |
| Preferences | Shared saved searches, which pass to whoever deletes the account |
| Private saved searches | |
| Its tokens, which are revoked | |

Another account can have the same name later. It is another person for the records, which keep the ID as well.

## With commands

```bash
sudo aztarn collector user list
sudo aztarn collector user disable ana
sudo aztarn collector user enable ana
```

What to do when a password, a phone or the last administrator is lost is in [Account recovery](../security/account-recovery.md).
