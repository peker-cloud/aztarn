---
title: SSO and tokens
section: 7
status: complete
---

# SSO and tokens

Programs use the [API](../integrations/api-guide.md) with a token. People have [accounts](users-and-roles.md), of Aztarn or of [the organization](#single-sign-on), and can make tokens for their own scripts.

## Single sign-on

People can enter with the account that they already have in the organization, through OpenID Connect (OIDC) or a directory (LDAP, Active Directory included). Aztarn does not keep their password. What each one can do comes from their **groups**: you say what each group gives, and a person needs at least one group with a mapping.

There are three steps: add the provider to the configuration, look at the groups of somebody with a test, and map those groups. Keep one local administrator: local accounts work also while the provider does not answer. Nothing needs a paid edition.

### With OpenID Connect

1. In the provider, register an application of type web, or confidential, with this address to return to. `corp` is the name that you choose for the provider:

   ```text
   https://aztarn.example.com/sso/corp/callback
   ```

2. Let the application receive the groups of the person in the claim `groups`. In many providers this is an option of the application, or a scope.
3. Add the provider to the configuration of the collector. `public_url` is the address with which people open Aztarn, and needs [encryption](../installation/collector-configuration.md#open-the-api-to-the-network):

```yaml
sso:
  public_url: https://aztarn.example.com
  oidc:
    - name: corp
      label: Example ID
      issuer: https://id.example.com/realms/staff
      client_id: aztarn
      client_secret_file: /etc/aztarn/sso-client-secret
```

4. Write the secret of the application in a file that only the collector reads, and restart it:

```bash
sudo install -m 600 -o aztarn -g aztarn /dev/null /etc/aztarn/sso-client-secret
sudo nano /etc/aztarn/sso-client-secret
sudo systemctl restart aztarn-collector
```

If the provider names things in another way, `groups_claim`, `name_claim` and `scopes` change what is read and asked: see the [configuration](../reference/configuration.md). Some providers let the groups be read again only with the scope `offline_access`. Without it a session lasts at most `sso.session_max`, 12 hours.

### With an LDAP directory

Aztarn needs an account of the directory that can only read, to look people up. The password of each person goes only to the directory, always encrypted: `ldaps://`, or `ldap://` with `starttls: true`. Where the certificate is of an authority of your own, give it in `ca_file`.

```yaml
sso:
  ldap:
    - name: directory
      label: Example directory
      url: ldaps://ldap.example.com
      bind_dn: cn=aztarn,ou=services,dc=example,dc=com
      bind_password_file: /etc/aztarn/ldap-password
      user_base: ou=people,dc=example,dc=com
      groups: search
      group_base: ou=groups,dc=example,dc=com
```

Where the entry of a person has their groups in `memberOf`, leave out `groups` and `group_base`. Write the password in the file, and restart the collector:

```bash
sudo install -m 600 -o aztarn -g aztarn /dev/null /etc/aztarn/ldap-password
sudo nano /etc/aztarn/ldap-password
sudo systemctl restart aztarn-collector
```

### With Active Directory

It is an LDAP directory with other names. People write their usual user name, without the domain:

```yaml
sso:
  ldap:
    - name: directory
      label: Example directory
      url: ldaps://dc1.example.com
      ca_file: /etc/aztarn/directory-ca.pem
      bind_dn: CN=aztarn,OU=Services,DC=example,DC=com
      bind_password_file: /etc/aztarn/ldap-password
      user_base: OU=Staff,DC=example,DC=com
      user_filter: (sAMAccountName={name})
      id_attribute: objectGUID
      name_attribute: sAMAccountName
      groups: member_of
```

With `nested: true` the groups inside other groups count too; the directory works more for each sign-in. Accounts that are disabled in the directory cannot enter.

### Map the groups

![A provider, a directory and what their groups give](../images/sso.png)

1. Open **Access**, **Single sign-on**. Each provider says whether it answers.
2. With a directory, write the name of somebody and choose **Test**. With OIDC, choose **Trial sign-in** and enter as that person. Both show the groups exactly as they arrive, and what the person would get. Neither creates an account or a session, and both leave an access record.
3. Next to a group, choose **Add a mapping**, and its roles and limits.

With several mapped groups, roles add up, and limits too. A group without limits removes them all, because it gives everything. Nobody can map a group to more than they have (AZ-1710).

The account appears in **Access** with the first sign-in. Its roles and limits are seen there, and changed only in the mappings or in the provider (AZ-1708). It can be [disabled](users-and-roles.md) there too.

### When somebody changes group or leaves

The groups are read again every hour (`sso.check_every`) during a session.

| What happens | With OIDC | With LDAP |
|---|---|---|
| Another group | The new roles and limits, without signing in again | The same |
| No mapped group any more | Session and tokens stop | The same |
| Disabled or deleted in the provider | The session ends; the tokens stop 30 days after the last confirmation (`sso.token_max_unchecked`) | Session and tokens stop |
| The provider does not answer | The session goes on, up to 12 hours (`sso.session_max`) | The same |

A provider of OIDC says something of a person only while they have a session. To stop the tokens of who left at once, disable the account in **Access** too.

### If somebody cannot enter

| What is seen | What to look at |
|---|---|
| AZ-1713 | None of their groups has a mapping. The audit log has the groups that arrived |
| AZ-1714 | The provider did not answer as expected. **Single sign-on** says why |
| AZ-1718 | The sign-in took longer than 10 minutes, or began in another browser: begin again |
| AZ-1701 with a directory | The name or the password, or an account that is disabled there |

## Two kinds of tokens

| | Without an owner | With an owner |
|---|---|---|
| For | A program, or a screen on a wall | The scripts of a person |
| Who makes it | An administrator, or root with a command | The person, in **My account**, or an administrator |
| What it can do | Its permissions, within its limits | The same, and never more than the person at that moment |
| It stops | When it expires or is revoked | Also while the account is disabled, and forever when it is deleted |
| The records name | The token | The person, and the token |

Everybody sees their own tokens in **My account**. An administrator sees all of them in **Access**, **API tokens**, with those without an owner first.

![The tokens, with their owner, limits and last use](../images/tokens.png)

## Create a token

In **My account** or **Access**, **API tokens**, choose **New token**. Or with a command:

```bash
sudo aztarn collector api-token create --name wallboard
sudo aztarn collector api-token create --name support-tool --permission calls.view --permission calls.view_raw --trunk carrier-1 --ttl 30d
sudo aztarn collector api-token create --name nightly-report --owner ana
```

The token is shown once and cannot be recovered: the collector keeps only a hash of it. Give each program and each person a token of their own, with a name that tells who it is. Then you can revoke one without touching the others, and the access record tells them apart.

What each permission allows is in [Users and roles](users-and-roles.md#permissions). Without `--permission` a token has `calls.view`. In the web interface and the API, nobody can give a token more than they have (AZ-1710).

Without `--ttl` a token is valid for 90 days. It can be from 1 hour to 365 days. At most 200 are valid at a time (`api.max_tokens`).

### Limit a token

`--tenant`, `--trunk` and `--node`, once for each one, limit what a token finds to the calls of any of them. Any other call is answered as if it did not exist. A token with an owner has the limits of that person too, whatever its own are.

A limit by nodes **does not keep customers apart**: a call that passes through one of them is visible whole, whoever it belongs to. For that use [tenants](tenants.md).

### Media keys

The keys of encrypted calls (SDES) appear as `[hidden]` in the messages, unless the token has `audio.listen`. This is so also for the tokens created before there were accounts.

## Move a team from tokens to accounts

Before there were accounts, people signed in with a token. Those tokens go on working in the API with the same permissions and nodes. In the web interface they open everything until the first administrator has finished their setup, and from then on only the monitoring screen.

1. [Create the first administrator](users-and-roles.md#the-first-administrator), and a second one.
2. Add an account for each person who used a token, in **Access**.
3. Open their token in **Access**, **API tokens**, and choose the person as its **Owner**. The page says first what the token would no longer be able to do. Its saved searches pass to the person, and its preferences if they have none.
4. Leave without an owner the tokens of programs and wall displays.
5. Revoke the tokens that nobody needs any more.

![What a token would lose with the owner that was chosen](../images/token-owner.png)

With a command, step 3 is:

```bash
sudo aztarn collector api-token set-owner TOKEN_ID ana
```

If everybody has to go on signing in with tokens for a while, choose **Everything, with the permissions of the token** in **Access**, **What an API token opens here**. The records then name a token, not a person.

## A wall display

Give it a token of its own, without an owner and with `calls.view`, and choose **Monitoring screen** in the sign-in form. It has no limit of time, opens only the live panel, and ends with its token. A token with limits shows only its calls: useful for a screen in the office of a customer.

## Change the permissions of a token

```bash
sudo aztarn collector api-token set-permissions TOKEN_ID --permission calls.view --permission calls.view_raw --permission rules.manage
```

The list replaces the one that the token had, so write all of them. The token itself, its name, its limits and its end stay.

What a removed permission allowed ends at once: live streams that needed it are closed, and running deep searches are cancelled. The permissions of an expired or revoked token cannot be changed (AZ-1404).

The change is in the audit log with the permissions before and after.

## Renew a token

```bash
sudo aztarn collector api-token renew TOKEN_ID --ttl 180d
```

The command shows a new token once. The previous one stops working at once, and its sessions and live streams end. The ID, the name, the permissions, the limits, the owner, the saved searches and the preferences stay. In the web interface, open the token and choose **Renew**.

From 14 days before the end, the web interface and `api-token list` mark the token. An expired token can be renewed for 90 days, while `list --all` shows it. A revoked one cannot (AZ-1404): create another.

## See the tokens

```bash
sudo aztarn collector api-token list
sudo aztarn collector api-token list --all --json
```

The list has the owner, the permissions, the limits, the expiry and the last use of each token, but not the token itself. It says when a token does nothing because its owner is disabled, or has something left to set up. `--all` adds the expired and revoked ones. The time of the last use is written every five minutes. A token that nobody used for weeks can probably be revoked.

## Revoke a token

```bash
sudo aztarn collector api-token revoke TOKEN_ID
```

It takes effect at once: the next request is refused, and sessions and live streams end. Creating, renewing, changing and revoking leave a record in the [audit log](../security/audit-log.md); if the record cannot be written, nothing is done.

Without an owner, its private [saved searches](../user-guide/search.md#save-a-search) are deleted with it, and so are its preferences: share the searches that you want to keep. Those of a person stay with the person. If a program cannot stop while its token changes, do not renew it: create a second token, change the program, and revoke the first one when the list shows that it is no longer used. After restoring a backup on a new host, renew the tokens that are still in use, which come back expired: see [Backup and restore](../operations/backup-and-restore.md).

## If a token was exposed

1. Revoke it.
2. Look at what it was used for. The access record has one line for each search and each call that was opened, with the ID of the token:

   ```bash
   sudo grep -rh TOKEN_ID /var/lib/aztarn/collector/access/
   ```

3. Create another one, with the fewest permissions that the program needs.
