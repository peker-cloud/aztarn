---
title: Tenants
section: 7
status: complete
---

# Tenants

A tenant is a customer whose calls are kept apart from those of the others. Define tenants when several customers use the same installation and their people sign in to it. Without them, Aztarn works the same and does not mention them.

![The tenants with their trunks, nodes and calls in progress](../images/tenants.png)

## An example with two customers

An installation carries the calls of Acme and of Globex. Each one arrives by a trunk of its own, `acme-in` and `globex-in`.

1. Define both [trunks](trunks.md).
2. Open **Access**, **Tenants**, and select **Define a tenant**. Name it `acme`, and choose the trunk `acme-in`.
3. Select **Preview**. It says how many of the recent calls would be of each tenant, and how many of none. Nothing is saved yet.
4. Select **Save**, and do the same for `globex`.
5. In **Access**, open the account of each person of Acme and, under **Limits**, choose the tenant Acme.

From then on they see only the calls of Acme, in every screen and in the API. A call of Globex answers the same as one that does not exist, and the names of Globex and of its trunks appear nowhere.

You need `users.manage` for this, and an account without limits.

## Which tenant a call gets

- The one of its **incoming trunk** and the one of its **outgoing trunk**. When they are different, the call belongs to both.
- When neither trunk belongs to a tenant, the one of the **node** that observed the call first.
- Otherwise, none. Only people without limits see those calls. The last row of the page, **Without a tenant**, lists them: use it to find what is left to define.

A trunk or a node belongs to one tenant at most. The search finds the calls of one with `tenant:acme`, and those of none with `tenant:none`.

Calls keep the tenant that they had when they ended. A tenant that you define today has the calls from today on; whoever is limited to it and asks for an earlier time is told since when there is data.

## Calls between two tenants

When a call arrives from Acme and leaves to Globex, both took part in it. **The people of both see it whole**, with its numbers, addresses, messages and measurements. Each one reads "Other trunk" instead of the name of the other's trunk.

## What a limit does

| Limit | The person sees | Keeps customers apart |
|---|---|---|
| Tenants | The calls of those tenants | Yes |
| Trunks | The calls that came from or went to those trunks | Yes, by trunk |
| Nodes | The calls that at least one of those nodes observed | **No** |

Several limits add up: with a tenant and a node, the person sees the calls of the tenant and also those of the node. Without any limit, they see everything.

A limit by nodes is for teams that look after some hosts. A call through one of those nodes is visible whole, whoever its customer is, and no name is hidden.

With any limit, a person also has these differences:

- Legs of a whole call that are outside the limits are only a number.
- Requests outside calls, such as registrations, have neither a trunk nor a tenant. Only a limit by nodes gives them.
- Permissions that act on the whole installation cannot be given (AZ-1707). The table in [Users and roles](users-and-roles.md#permissions) says which.
- A saved search that they share reaches only people who see at least the same. One that names a trunk, tenant or node that somebody may not know does not reach that person, whoever shared it.

## Statistics of each tenant

[Quality and concurrent calls](../user-guide/quality.md) can be divided **by tenant**, and the people of one see its figures in the same pages: total, by trunk, by destination and by node. Statistics by tenant begin when the tenant is defined, and each period keeps the tenant that its calls had, even if a trunk belongs to another one now.

- A call between two tenants counts in both, so their sum can be over the total. The page says so.
- Whoever has **several** limits, or a limit by several trunks, can count a call more than once in one figure. The page says so under it. With one tenant, every call counts once.
- **Calls today** and the calls per minute of the live panel count each call once, whatever the limits. In a minute with more combinations of source and trunk than `limits.aggregate_keys`, the rest is counted without saying whose it is: the panel tells limited people that calls are missing there.
- A limit by trunks has no figures by destination, because they are not kept for both at once.

Analysis rules can have other values for one tenant: see [Analysis rules](analysis-rules.md#values-for-a-tenant-a-node-a-trunk-or-a-profile).

## Alerts of each tenant

[Alert rules](alerts.md) can be for each tenant, or only for some. People with limits see the alerts about their tenants, trunks and nodes, also in the history, and the number beside **Alerts** counts only those. Nothing says that there are others. They do not see the rules, and with `alerts.silence` they can silence only what is theirs.

To send a customer their own alerts, [reserve a destination](alerts.md#reserved-for-some-tenants) for them. What it gets never has the name of another customer or of their trunks.

In Prometheus and Grafana the names of all tenants are together, and the dashboards have no limits by person: do not give customers access to them.

## Change or delete a tenant

A change applies to the calls that begin from then on, and to those in progress as they go on. People with limits who have the live panel open connect again by themselves.

If you delete a tenant, its people keep the limit: they see the calls that were stored with its name, and no new ones. Nobody sees more because of it. The same happens when a trunk that a tenant has is deleted.

If you create another tenant with a name that was used before, its people see the old calls that have that name.
