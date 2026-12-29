---
title: Upgrade and rollback
section: 8
status: complete
---

# Upgrade and rollback

This page describes what an upgrade does to the stored data. The packages and the container files, with their own steps, are added with specification 011.

## Upgrade the collector

1. Make a [backup](backup-and-restore.md), and check it with `--verify-only`.
2. Replace the binary and restart the service:

   ```bash
   sudo install -m 0755 aztarn /usr/local/bin/aztarn
   sudo systemctl restart aztarn-collector
   ```

3. Look at the result:

   ```bash
   sudo aztarn collector status
   sudo aztarn storage check
   ```

On stop, the collector closes the calls in progress and stores what is queued. Agents keep what they capture meanwhile in their queue and send it when the collector is back.

## Migrations

A new version can bring changes to the database, called migrations:

- They are part of the binary and numbered. The collector applies the missing ones when it starts, before it opens any port.
- Each one is a single transaction. If it fails, nothing of it stays, the collector stops with AZ-1206, and the next start tries again.
- They do not rewrite the stored days, so they do not take longer with more history.

### With a separate maintenance command

If the service has no maintenance credential, it cannot migrate and stops with AZ-1203. Run the command between the two versions:

```bash
sudo systemctl stop aztarn-collector
sudo install -m 0755 aztarn /usr/local/bin/aztarn
sudo systemctl start aztarn-maintain.service
sudo systemctl start aztarn-collector
```

## After the upgrade that adds the analysis of calls

Calls that end after the upgrade are analyzed, with default thresholds and without configuring anything. Calls stored before it have no findings; open one and use **Evaluate again** to look at it.

No token gets a new permission by itself. Give `rules.manage` and `findings.acknowledge` to those who need them:

```bash
sudo aztarn collector api-token list
sudo aztarn collector api-token set-permissions TOKEN_ID --permission calls.view --permission rules.manage
```

The list replaces the one that the token had: write also the permissions that it keeps. See [SSO and tokens](../administration/sso-and-tokens.md#change-the-permissions-of-a-token).

Agents do not have to be upgraded for this.

## After the upgrade that adds the legs of calls

Calls that begin after the upgrade are [linked](../concepts/correlation.md) without configuring anything. Calls stored before it stay without links. The migration adds a table and changes no stored call.

- No token gets a new permission by itself. Give `correlation.manage` to those who review links, as above.
- **Upgrade the agents too.** Those of the version before go on working, and media links the calls whose two legs begin together. Only a new agent also joins a call that waited in a queue. It uses a little more processor when calls start all the time: see [Capacity](capacity.md#leg-correlation).
- With roles or rights of the database that you manage yourself, run the statements of [Restore the rights](../installation/database.md#restore-the-rights) again: there is a new table, `calls.leg_link`.

## After the upgrade that adds accounts

Nothing stops: tokens keep their permissions and nodes, and people go on signing in with them until the first administrator has finished their setup. Then a token opens only the monitoring screen of the web interface. The API does not change.

1. [Create the first administrator](../administration/users-and-roles.md#the-first-administrator) and a second one.
2. [Move the team from tokens to accounts](../administration/sso-and-tokens.md#move-a-team-from-tokens-to-accounts).

**The keys of encrypted calls** (SDES) are hidden from every token since the upgrade, also from those that saw them before. Give `audio.listen` to those that need them:

```bash
sudo aztarn collector api-token set-permissions TOKEN_ID --permission calls.view --permission calls.view_raw --permission audio.listen
```

The administrative and the access record from before go on, and appear in **Audit**.

An older binary does not know the accounts: people sign in with tokens there again, and a token with an owner works with all its own permissions, also when that person is disabled. Before going back, revoke the tokens that should not work.

## After the upgrade that adds alerts

Nothing is sent and no rule is enabled. There is no migration.

- **The administrator role** can manage alert rules, and the roles operator and listener can silence alerts. Roles of your own and tokens get neither: add `alerts.silence` or `alerts.manage` to those that need it.
- **`/metrics` has more series**: those of calls by trunk, node and tenant, and those that the agents report. See [How many series](../integrations/prometheus-grafana.md#how-many-series). No metric of before changed its name.
- **A Prometheus on another host** goes on as before. To get the values by trunk and tenant, give it [the token](../integrations/prometheus-grafana.md#prometheus-on-another-host).
- To begin, open **Alerts** and [choose the rules about Aztarn](../administration/alerts.md#begin-with-the-alerts-about-aztarn).

**Going back** to an older binary, once somebody has enabled a rule or given a role one of the new permissions, needs the [backup](backup-and-restore.md) from before the upgrade. The older binary cannot read definitions that have alert rules, nor accounts with a permission that it does not know. With the definitions, it leaves the file as it is, but works with the defaults: without your trunks, tenants and rules, until the newer binary is back.

## Go back to the previous version

Migrations only go forward. An older binary does not start on a newer schema (AZ-1202), and changes nothing:

- **The upgrade had no migration**: install the previous binary and restart.
- **It had one**: install the previous binary and [restore](backup-and-restore.md#restore-over-existing-data) the backup from before the upgrade. Calls stored since then are lost, unless they are in the archive.

`aztarn storage check` shows the version of the stored schema and the one that the binary knows.
