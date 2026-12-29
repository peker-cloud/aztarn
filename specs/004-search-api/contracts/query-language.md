# Contract: Query Language

The same text works for stored calls, live calls, transactions and deep searches. Fields are never removed or given another meaning within `/api/v1` (FR-029).

## Grammar

```text
query     = [ or ]
or        = and { "OR" and }
and       = unary { unary }
unary     = [ "-" ] ( "(" or ")" | condition )
condition = field ":" ( "none" | compare | range | value )
compare   = ( ">" | ">=" | "<" | "<=" ) value
range     = value ".." value                  both ends included
value     = word | '"' text '"'               \" and \\ inside quotes
```

- Conditions side by side must all hold. `OR` is upper case and binds less than side by side.
- Field names ignore case. A word ends at a space or parenthesis.
- `*` at the start or end of a word is a wildcard. Inside a word it is refused; between quotes it is a plain character. `"none"` between quotes is the text.
- Text without a field is refused, and the error names `number:`, `callid:` and deep search. Guessing a field would hide what was searched.

## Values

| Type | Written as | Notes |
|---|---|---|
| number | `1144448888`, `+54 11…` between quotes, `54114*`, `*8888`, `*444*` | Compared by digits. Anything else is compared as the text of the user part |
| text | `kamailio*`, `"Example PBX"` | Ignores case of A to Z. Whole value, unless it has wildcards |
| address | `192.0.2.10`, `192.0.2.0/24`, `2001:db8::/32` | |
| integer, decimal | `486`, `>=500`, `400..499`, `>1.5` | |
| duration | `3s`, `250ms`, `5m`, `1h` | A number without unit is in seconds |
| time | `2026-01-05T10:00:00Z`, `"2026-01-05 07:00"`, `2026-01-05T07:00:00-03:00` | Since 009. Without an offset it is in UTC. Compared in microseconds |
| enum | one of the listed values | Another value is refused with the list |

`ua` differs: without wildcards it matches when the value **contains** the text, because its values are long.

## Absent values

A call without a value never matches a condition on it, negated or not. `field:none` finds those calls and `-field:none` the others. A filter on a field that this installation does not measure is accepted, and the answer lists the field under `not_measured`.

A field with two sides (`number`, `ip`, `port`, `loss`, `jitter`) or a list (`node`, `ua`, `codec`) is absent only when nothing of it is known. It matches when one of its known values does, and its negation matches when none of them does. A number that is written with letters has a value, but no digits: `-from:1144` finds it.

`release` with a word tests who ended the call, and with a number the cause; `release:none` finds the calls for which neither is known.

## Fields

*Where*: C stored calls, L live calls, T transactions outside calls. In a deep search every C field reduces the calls that are read. *Fast*: an index answers it alone.

| Field | Type | Where | Fast | Meaning |
|---|---|---|---|---|
| `from`, `to` | number | C L T | yes (C), no with `*…*` | Caller, callee |
| `number` | number | C L T | as above | Either side |
| `from.raw`, `to.raw` | text | C L T | no | User part exactly as captured, case included |
| `callid` | text | C L | exact only | Call-ID, case included |
| `src`, `dst` | address | C L T | yes; blocks in standalone only /8, /16, /24 and single addresses | First sender, last receiver |
| `ip` | address | C L T | as above | Either |
| `port` | integer | C L T | no | Either port |
| `node` | text | C L T | no | A node that observed the call |
| `code` | integer | C T | yes (C) | Final status of the INVITE; of the transaction |
| `method` | enum | T | no | In a deep search, a parameter of the job and not a field |
| `ua` | text | C | no | Any User-Agent of the call |
| `codec` | text | C | no | Any negotiated codec |
| `duration` | duration | C | no | From answer to end |
| `ended` | time | C | no | Since 009. When the last message or packet of the call was seen. The range of the search is by the start |
| `srd` (`pdd`) | duration | C | no | From INVITE to 180, 183 or 200 |
| `release` | enum or integer | C | no | `caller`, `callee`, `network`, or a Q.850 cause |
| `loss` | decimal, % | C | no | RTP packets lost of those expected, in either direction |
| `jitter` | duration | C | no | In either direction |
| `partial` | enum `yes`, `no` | C L | no | The start was not observed |
| `state` | enum | L | – | `trying`, `early`, `confirmed`, `terminating`, `failed` |
| `trunk`, `trunk.in`, `trunk.out` | text | C L | since 006 | Since 006. Either side of the call, or one. Compared exactly |
| `destination` | text | C | no | Since 006. Destination group when the call was stored. Compared exactly |
| `node.first` | text | C | no | Since 006. The node that observed the call first, under which the statistics count it |
| `media` | enum `both`, `one_way`, `no_media` | C | no | Since 006. `media:none` finds the calls where it could not be observed, or that were not answered |
| `mos` | decimal | C | no | Since 006 |
| `finding`, `severity` | text, enum | C L | yes | Since 006. In calls in progress, the findings so far. `severity` means at least that one, without suppressed ones |
| `group` | text | C L | yes | Since 007. Identifier of any call of the group, written complete; `none` is refused (AZ-1302) |
| `tenant` | text | C L | since 008 | Since 008. Either tenant of the call. Compared exactly. For who is limited to tenants or trunks, the names of others match nothing, and `none` nothing either |
| `header` | see below | deep search | – | `header:X-Campaign` (present), `header:"X-Campaign=7731"` (contains) |

`header:` is accepted only by deep searches, beside the other conditions: not negated and not inside `OR`.

Negative conditions and an `OR` with a slow branch are not fast. An answer never depends on this, only its time.

## Exact searches

A query that requires an exact `callid`, or an exact `from`, `to` or `number`, may cover every stored day. "Requires" means at the top level, or in every branch of an `OR`.

## Limits and errors

| Code | Meaning | Details |
|---|---|---|
| AZ-1300 | The query is not valid | `position`, `length`, `accepted` |
| AZ-1301 | Unknown field | `position`, the nearest names |
| AZ-1302 | The field does not work here | `position`, where it works |
| AZ-1303 | The query is too long, too deep or has too many conditions | the limit |
| AZ-1304 | The range is not valid | – |
| AZ-1305 | The range is longer than allowed | the maximum, and the address of the counts |

## Examples

```text
to:*8888
from:541144* code:>=500
node:sbc-1 code:>=500 duration:<3s -ua:"probe"
(src:192.0.2.0/24 OR dst:192.0.2.0/24) release:network
srd:>3s -codec:PCMU
number:none partial:yes
```
