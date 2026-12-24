---
title: API guide
section: 10
status: complete
---

# API guide

The collector answers a REST API at `http://127.0.0.1:9063/api/v1`. This guide goes from a token to an opened call with `curl`. The [API reference](../reference/api.md) lists every endpoint, parameter and field.

## Before you begin

The API listens only on the host of the collector. Run the examples there, or reach it through SSH:

```text
ssh -L 9063:127.0.0.1:9063 collector.example.com
```

To serve it on the network, the collector needs a certificate (`api.tls`) or a declared reverse proxy (`api.trusted_proxies`). It refuses to start otherwise (AZ-1310), because tokens and call data would travel unprotected.

## Create a token

```bash
sudo aztarn collector api-token create --name first-steps --permission calls.view --permission calls.view_raw
```

The command shows the token once. Put it in a variable without leaving it in the history of the shell, and define a short command that sends it:

```bash
read -rs AZ_TOKEN
api() { curl -sS --compressed -H @<(echo "Authorization: Bearer $AZ_TOKEN") "$@"; }
```

After `read`, paste the token and press Enter. The header goes through a file descriptor, so other users of the host do not see the token in the list of processes. This needs `bash`. Permissions, expiry and revocation are in [Tokens](../administration/sso-and-tokens.md).

## Find a call

```bash
api -G http://127.0.0.1:9063/api/v1/calls --data-urlencode 'q=to:*0142' -d last=24h
```

```json
{
  "calls": [
    {"call_uuid": "0198…", "first_at": "2026-12-22T15:41:07.12Z", "caller": "1155550100", "callee": "1155550142", "final_status": 486, "duration_ms": null}
  ],
  "range": {"from": "2026-12-21T16:00:00Z", "to": "2026-12-22T16:00:00Z", "default": false},
  "partial": false, "complete_from": "2026-12-21T16:00:00Z", "not_measured": [], "next": null
}
```

The example shows some of the fields. `q` is the [search language](../user-guide/search.md); let `curl` encode it with `--data-urlencode`. What is not known is `null`.

The time range is `last`, or `from` and `to`. A time carries its offset, or is local with `tz`:

```bash
api -G http://127.0.0.1:9063/api/v1/calls -d last=30m
api -G http://127.0.0.1:9063/api/v1/calls --data-urlencode 'from=2026-12-22T09:00:00-03:00' --data-urlencode 'to=2026-12-22T12:00:00-03:00'
api -G http://127.0.0.1:9063/api/v1/calls -d from=2026-12-22 -d to=2026-12-23 -d tz=America/Argentina/Buenos_Aires
```

Answers are always in UTC.

## Open a call

Use a `call_uuid` of the search:

```bash
api http://127.0.0.1:9063/api/v1/calls/CALL_UUID
```

```json
{
  "state": "stored",
  "call": {"call_uuid": "0198…", "final_status": 486},
  "detail_state": "found",
  "flows": [],
  "messages": [{"seq": 1, "method": "INVITE", "observations": [{"node": "edge-a", "raw": "INVITE sip:1155550142@example.org SIP/2.0…"}]}]
}
```

`state` tells where the call is: `live`, `closing` (waiting to be stored) or `stored`. Messages come in causal order, each with what every node saw. Without the permission `calls.view_raw` the text of the messages is left out and `raw_withheld` says so. You can leave it out yourself:

```bash
api -G http://127.0.0.1:9063/api/v1/calls/CALL_UUID -d raw=false
```

## Read every page

A page has 100 calls, or up to 500 with `limit`. While `next` is not `null` there is more. Repeat the request with it, and change nothing else:

```bash
api -G http://127.0.0.1:9063/api/v1/calls -d last=24h -d limit=2
api -G http://127.0.0.1:9063/api/v1/calls -d last=24h -d limit=2 -d cursor=NEXT
```

The pages keep the range of the first one: calls that arrive meanwhile neither repeat nor displace others.

When `partial` is `true`, the time of the search ran out before the whole range was read. `complete_from` is the time from which on every match was returned, and `next` continues there.

## Count calls

```bash
api -G http://127.0.0.1:9063/api/v1/aggregates/calls -d last=24h -d step=1h -d by=outcome
```

```json
{
  "step": "1h", "by": ["outcome"], "groups": [{"outcome": "486"}], "counted_by": "first_node",
  "partial": false, "points": [{"at": "2026-12-22T15:00:00Z", "group": 0, "count": 2}]
}
```

`group` is the position in `groups`, from 0. A step without calls has no point. Counts are fast over any range, because they are kept by minute: a call is counted when it ends, in the minute in which it started, and a minute appears about 15 seconds after it is over. A call is counted under the node that observed it first, so a node can show fewer calls here than a search finds for it.

Registrations and other requests outside calls are counted apart. Those of HEP sources can also be searched, when the collector stores them in full (`non_invite.store_full`):

```bash
api -G http://127.0.0.1:9063/api/v1/aggregates/outside-calls -d last=24h -d by=method
api -G http://127.0.0.1:9063/api/v1/transactions -d last=24h --data-urlencode 'q=method:REGISTER'
```

## Nodes and collector

```bash
api http://127.0.0.1:9063/api/v1/nodes
```

The state of the collector needs the permission `settings.manage`, and enrolling an agent needs `nodes.manage`:

```bash
api http://127.0.0.1:9063/api/v1/collector/status
api -H 'Content-Type: application/json' -d '{"node": "edge-c", "ttl": "24h"}' http://127.0.0.1:9063/api/v1/enrollment-tokens
```

## Errors

Every error has the same form, with a code that the [error reference](../reference/error-codes.md) explains:

```bash
api -G http://127.0.0.1:9063/api/v1/calls --data-urlencode 'q=to:'
```

```json
{"error": {"code": "AZ-1300", "message": "the query is not valid at 3: …", "request_id": "01KD…", "details": {"position": 3, "length": 0}}}
```

`request_id` is also in the header `X-Request-Id` and in the log of the collector.

| Status | What to do |
|---|---|
| 400 | Correct the request. `details` gives the position in the query |
| 401 | The token is not valid, expired or was revoked. The answer does not tell which |
| 403 | The token lacks the permission that the message names |
| 404 | It does not exist, or the token may not see it |
| 429, 503 | Wait the seconds of the header `Retry-After` and repeat |

A token may send 20 requests per second, and three times as many for a moment (`api.rate`). Each token runs two searches at a time (`search.max_per_identity`).

## Write a client

- Ignore fields and values that you do not know. Later versions can add some, and never remove one within `/api/v1`.
- Do not take `null` for 0: the value was not measured.
- Generate the types from the OpenAPI document, which needs no token:

```bash
curl -sS -o aztarn-openapi.json http://127.0.0.1:9063/api/v1/openapi.json
```

## What is recorded

Searching calls and opening them with their messages leaves a record: which token, when, from which address, and the query. Counting does not. If the record cannot be written, the request is refused (AZ-1341).
