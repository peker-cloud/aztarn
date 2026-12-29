---
title: Search language
section: 6
status: complete
---

# Search language

One line of text finds calls: conditions of the form `field:value`, side by side. The same language works for stored calls, for calls in progress and for requests outside calls. This page explains it; the [API guide](../integrations/api-guide.md) shows how to send it, and [Screens](screens.md#search) how to search with the browser.

## Start here

| To find | Write |
|---|---|
| Calls to a number, by its last digits | `to:*0142` |
| Calls from or to a number, whole | `number:1155550142` |
| Calls that ended with an error of a server | `code:>=500` |
| Calls through a node | `node:edge-a` |
| Calls from an address or a network | `src:192.0.2.0/24` |
| Calls through a [trunk](../administration/trunks.md), on either side | `trunk:carrier-a` |
| Calls that no trunk had | `trunk:none` |
| Calls of a [tenant](../administration/tenants.md) | `tenant:acme` |
| Calls to a group of destinations | `destination:mobile` |
| One call by its Call-ID | `callid:first@example.com` |
| Answered calls shorter than 5 seconds | `duration:<5s` |
| Calls that took long to ring | `srd:>3s` |

An empty query finds every call of the time range.

## Combine conditions

```text
to:*0142 code:486
from:1155* -node:edge-b
code:486 OR code:603
(src:192.0.2.0/24 OR dst:192.0.2.0/24) release:network
from:1155* code:>=500 duration:<3s -ua:"probe"
```

- Side by side: all of them must hold.
- `OR`, in upper case: one of them is enough. It joins less than side by side, so use parentheses to group.
- `-` before a condition or a parenthesis: it must not hold.
- A value with spaces goes between quotes: `ua:"Example PBX"`. Inside quotes, write `\"` for a quote and `\\` for a backslash.

A text without a field is refused, because guessing a field would hide what was searched. The [search screen](screens.md#search) adds the field to a text that is only a number or a Call-ID, and shows it.

## Values

**Numbers** are compared by their digits, so spaces, dashes and `+` make no difference. `*` stands for any digits, at the beginning, at the end or at both:

```text
from:54115555*
to:*0142
number:*5550*
to:"+54 11 5555-0142"
```

When there are [rules for the form of the numbers](../administration/trunks.md#write-numbers-in-one-form), a whole number finds the calls in both forms: as you write it and as the general rules write it. A number with `*` is only looked for as you write it, so use the form that the rules give.

For the user part exactly as it was captured, with letters and their case, use `from.raw` and `to.raw`.

**Texts** ignore the case of the letters A to Z, except in `callid`, `from.raw` and `to.raw`. The whole value must be equal, unless there is a `*`. `ua` is different: a part of the User-Agent is enough.

**Comparisons** work for whole numbers, decimals and durations. A range includes both of its ends:

```text
code:400..499
loss:>1.5
duration:1m..5m
srd:>=250ms
```

Durations are written with `ms`, `s`, `m` or `h`. Without a unit they are seconds.

**The end of a call** has a field of its own. The time range of a search is about when calls began; `ended` finds those that ended in a time, whenever they began. The links of [alerts](../administration/alerts.md) use it:

```text
ended:2026-01-05T10:00:00Z..2026-01-05T10:05:00Z
```

**Addresses** can be a single one or a block, of IPv4 or IPv6:

```text
src:192.0.2.10
ip:198.51.100.0/24
dst:2001:db8::/32
```

## What was not measured

A call can lack a value: a call without RTP has no loss, and one that was never answered has no duration. Such a call never matches a condition on that field, not even a negated one. `none` finds it:

```text
number:none
-loss:none
code:200 codec:none
```

Some fields are defined and not measured by this version, such as `mos`. A filter on them finds nothing, and the answer names them in `not_measured`, so an empty result is not taken for an absence of calls.

## The legs of a whole call

`group:` with the identifier of any leg, as it is in the address of its page, finds all the [legs](../concepts/calls-legs-hops.md) that are linked with it, those in progress too. It can be combined with other conditions, and reach over several days:

```text
group:0198c2de-7a10-7b31-9f6e-2d1f6a3b5c40 code:>=500
```

When you cannot see the leg that you name, nothing is found, as if it did not exist. `group:none` is refused: to know that a call has no links, every call of the range would have to be read.

## Requests outside calls

Registrations and other requests outside calls have a search of their own, with fewer fields and with `method`. It finds what the collector stored in full: requests of HEP sources, with `non_invite.store_full`. Requests that agents observe are counted, not stored.

```text
method:REGISTER code:403
method:OPTIONS src:192.0.2.0/24
```

## Time range

A search covers a time range. Without one it is the last hour (`search.default_range`), and at most 7 days (`search.max_range`). A search that requires a whole number or a whole Call-ID, such as `number:1155550142`, can cover everything that is stored.

Results are the newest calls first. A search has a time limit (`search.timeout`, 10 seconds). When it is reached, you get what was found, marked as partial, with the time from which on every match is there. The search can be continued from that point.

## What is fast

An index answers these alone, over any number of calls: `from`, `to` and `number`, whole or with one `*`; a whole `callid`; `src`, `dst` and `ip`; `code`; and `trunk`, `trunk.in` and `trunk.out`. Other conditions read the calls of the range one after the other. Beside a fast one they cost little:

```text
to:*0142 ua:"Example PBX"
```

To make a search faster, shorten the range or add a fast condition. The answer is the same either way.

A text inside the messages, such as the content of a header, is found by a [deep search](deep-search.md).

## Save a search

A search that you repeat can be kept with a name.

### With the screen

Run the search, select **Save this search** and give it a name. Choose whether its period counts back from the moment when somebody runs it, or always is the one on the screen. Unless you mark **Everybody who can view calls sees it**, only you see it.

It appears in the sidebar of every screen, your own first and then those that others share, with their owner. The sidebar has up to 20; the search screen without a search has them all, with their query and period.

To change one, open it, change the conditions or the period, search, and select **Change**: it saves what is on the screen. The page says when that is not what is saved. If you changed the search in another window meanwhile, nothing is overwritten: the page shows how it is saved now and asks again.

### With the API

The examples use the command `api` of the [API guide](../integrations/api-guide.md#create-a-token):

```bash
api http://127.0.0.1:9063/api/v1/saved-searches -H 'Content-Type: application/json' -d '{"name": "Busy, last day", "query": "code:486", "last": "24h", "shared": true}'
```

```json
{
  "id": "0198…", "name": "Busy, last day", "query": "code:486", "range": {"last": "24h", "from": null, "to": null},
  "owner": {"kind": "token", "id": "5f0c…", "name": "dashboard"}, "shared": true, "version": 1, "error": null
}
```

`last` is computed each time you run it. For a fixed range use `from` and `to`. Run it with its `id`:

```bash
api http://127.0.0.1:9063/api/v1/saved-searches
api -G http://127.0.0.1:9063/api/v1/calls -d saved=SAVED_ID
```

Everybody who can view calls sees and runs a shared search. The results follow whoever runs it, not the owner: each one gets only the calls that it may see. Without `shared` only its owner sees it.

Only the owner changes or deletes it. A change replaces every value and names the `version` that you read, so that two people do not overwrite each other:

```bash
api -X PUT http://127.0.0.1:9063/api/v1/saved-searches/SAVED_ID -H 'Content-Type: application/json' -d '{"name": "Busy, last hour", "query": "code:486", "last": "1h", "shared": true, "version": 1}'
api -X DELETE http://127.0.0.1:9063/api/v1/saved-searches/SAVED_ID
```

- A person or a token can have 100 (`saved_searches.max_per_owner`).
- **When an account is deleted, its private searches are deleted**, and the shared ones pass to the administrator who deletes it. While it is disabled, all stay.
- **When a token without an owner is revoked, its private searches are deleted.** When it expires they stay for 90 days, and are there again after it is [renewed](../administration/sso-and-tokens.md#renew-a-token). The shared ones stay, and whoever has `settings.manage` can delete them. Before you replace a token, share what you want to keep, or save it again with the new one.
- When a later version cannot read a saved query, the search stays as it is and `error` says why.

## When a query is not valid

The error gives the position of the first part that is not valid, and what would be:

| Query | Reason |
|---|---|
| `to:` | The value is missing |
| `1155550142` | There is no field. Write `number:1155550142` |
| `too:*0142` | Unknown field; the nearest names are listed |
| `method:REGISTER` in a search of calls | The field belongs to another search |

Calls in progress answer the same language, see [Follow live calls](../integrations/api-guide.md#follow-live-calls).

Every field, with its type, its operators and where it works, is in the [API reference](../reference/api.md#search-fields).
