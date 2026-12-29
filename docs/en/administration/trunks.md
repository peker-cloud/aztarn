---
title: Trunks and normalization
section: 7
status: complete
---

# Trunks and normalization

A trunk is a connection with a carrier or a customer. With trunks defined, calls say which one they came from and which one they went to, and the views show them by trunk.

Aztarn works without any. The views show the calls by node, and the screen **Trunks** (`g` `t`) lists the addresses with most calls, to choose which ones to define. Nothing becomes a trunk by itself.

Everybody who can see calls sees the trunks, except people limited to some [tenants](tenants.md) or trunks, who see only theirs. Defining them needs the permission `settings.manage`, without limits.

![The trunks with their calls in progress and their last hour](../images/trunks.png)

Each trunk has its calls in progress and the NER, ASR and one-way media of the last hour, which lead to [its quality over time](../user-guide/quality.md#one-trunk-over-time).

## Define a trunk

1. Open **Trunks** and select **Define a trunk**, or **Define** beside an address.
2. Write a name, such as `carrier-a`. Searches use it, and it cannot be changed later. The label is what the screens show, and that one can.
3. Write the addresses, one line for each.
4. Select **Preview**. It shows what the trunk would do with the calls of the last day, without saving anything.
5. Select **Save**.

A line begins with an address or a network. The rest is optional, and all of it has to match. One line is enough for a call to match:

```text
198.51.100.0/24
203.0.113.7 port=5060,5080-5090
192.0.2.0/24 node=edge-a
192.0.2.0/24 header=X-Tenant:acme
192.0.2.0/24 header=X-Tenant:acme*
```

The header is one of the INVITE. With `*` at the end, its value begins so. It is the last part of the line, because its value can have spaces.

## Which trunk a call gets

Each side of a call has at most one:

- **Incoming**: the first address that sent the INVITE and matches a trunk.
- **Outgoing**: the address of the branch that answered or, without an answer, of the last one that was tried.

Addresses of your own servers match nothing, and do not disturb. A call that came from one trunk and went to another counts in both, and once in the totals.

When several trunks match the same address, the highest **priority** gets the call; then the longest network, and then the name. The preview lists the calls that several match. For a trunk that takes what the others leave, use a priority of 1.

A trunk that is not enabled gets no calls and keeps its definition.

## Write numbers in one form

The same number can come as `01144448888`, `1144448888` or `+541144448888`. Rules write its digits in one form, so that one search finds all of them:

```text
callee prefix=0 length=11 remove=1 add=54
callee length=10 add=54
both prefix=00 remove=2
```

| Part | Meaning |
|---|---|
| `caller`, `callee` or `both` | Which number. It comes first |
| `prefix` | How its digits begin |
| `length` | How many digits it has: `10`, `8-12`, `8-` or `-12` |
| `remove` | How many digits to take away from the beginning |
| `add` | Digits to put in front |

For each number the first rule that applies is used, and only that one: first those of the incoming trunk, then those of the outgoing one, and then the general ones of **Numbers and destinations**.

What was captured never changes: the call shows the number as it came, and `from.raw` and `to.raw` search it.

## Destination groups

In **Numbers and destinations**, a group has a name and how its called numbers begin, in the form that the rules give them:

```text
national: 54
mobile: 549
abroad: 1, 44, 55
```

The longest beginning wins: `5491155550142` is `mobile`. The quality view compares groups, and `destination:mobile` finds the calls.

## When a change is used

It is used within 5 seconds, by calls that begin from then on. A call in progress can take its outgoing trunk with its next answer. **Stored calls keep the trunks, numbers and groups that they had**: a change does not rewrite them. That is what the preview is for.

If somebody else saved meanwhile, nothing is lost: the page shows what is saved now below what you wrote. Every change leaves an [audit record](../security/audit-log.md) with the values before and after.

**Delete the trunk** also deletes its own values of the [rules](analysis-rules.md), which needs the permission `rules.manage`. Its name stays in the stored calls, and searches still find them.

## Search by trunk

| To find | Write |
|---|---|
| Calls through a trunk, on either side | `trunk:carrier-a` |
| Calls that came from it | `trunk.in:carrier-a` |
| Calls that went to it | `trunk.out:carrier-a` |
| Calls without any trunk | `trunk:none` |

## What the preview does not know

It looks at the newest 1,000 stored calls of the time that you choose, and at those in progress. Of a stored call it uses the first sender and the last receiver, so a new trunk can have more outgoing calls than it says when calls try several carriers. A line with a header needs the messages of the call; it reads those of 200 calls at most, and says how many it could not compare.

## With the API

`GET /trunks`, `GET /trunks/candidates`, `POST /definitions/preview` and `PUT /definitions` do the same. They are in the [API reference](../reference/api.md).
