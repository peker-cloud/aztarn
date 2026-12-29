---
title: Deep search
section: 6
status: complete
---

# Deep search

A [search](search.md) looks at the summary of each call: numbers, addresses, codes, times. A deep search looks inside the captured messages, for example for a header of your own system. That means reading and decompressing every call of the range, so it runs in the background, uses a small share of the server, and gives its matches while it works.

Use it when no field of the search language has what you need. When one does, a search answers at once.

## Before you begin

You need the permission `deep_search`, which includes seeing raw SIP. The role Operator has it, and a token can have it:

```bash
sudo aztarn collector api-token create --name deep --permission calls.view --permission calls.view_raw --permission deep_search
```

The screen **Deep search** and the API do the same. The examples of the API use the command `api` of its [guide](../integrations/api-guide.md#create-a-token).

## With the screen

1. Open **Deep search**, or press `g` and then `d`.
2. Write the **text to find**, or only the name of a **header**. The method and the response code narrow it to some messages: all of this must hold in the same one.
3. Under **Only in the calls that match**, write conditions of the [search language](search.md), such as `to:*0142`. They make it shorter.
4. Choose the period and select **Start**.

![A deep search with its state and its matches](../images/deep-search.png)

A search with `header:`, or with a text that has no field, cannot find it in the summaries. The search screen then says so and offers to prepare a deep search. It fills in this form and does not start anything.

The page of a deep search has its state, the reason when it is paused or was stopped, which part of the period was looked at, and its matches as they are found. You can leave it: the deep search goes on, and is in the list of **Deep search** when you come back. The page brings new matches until it has 100; the rest is on the next page.

Each match has the text around it, in one line, with ↵ where a line of the message ends. Open it, and the call appears at the message that matched. `Esc` goes back to the matches.

**Not looked into** counts the calls whose messages could not be read, with the reason. **Cancel** ends the deep search and keeps its matches. **Use these conditions again** fills in the form with them.

## Start one with the API

This looks for `7731` in the header `X-Campaign`, in the calls of the last day to numbers that end in 0142:

```bash
api http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' -d '{"query": "to:*0142", "last": "24h", "header": "X-Campaign", "text": "7731"}'
```

```json
{
  "id": "5f0c…", "state": "running", "reason": null, "position": null, "slow": false,
  "progress": {"calls": 0, "complete_from": "2026-12-23T16:00:00Z", "covered": 0, "read_bytes": 0},
  "matches": 0, "skipped": {}, "dropped_days": [], "expires_at": null
}
```

The example shows some of the fields. What you can ask for:

| Field | Meaning |
|---|---|
| `query` | A query in the search language. It reduces the calls that are read, so a number, an address or a node makes the deep search much shorter |
| `last`, or `from` and `to` | The range, as in a search. One hour by default, 7 days at most |
| `text` | What to find, up to 500 bytes. Upper and lower case are the same unless `case_sensitive` is true |
| `regex` | With `true`, `text` is a regular expression in the syntax of [RE2](https://github.com/google/re2/wiki/Syntax) |
| `header` | The message must have this header, and `text` is looked for only in its content. Short forms (`f` for `From`), repeated headers and headers in several lines count |
| `method` | Only requests with this method, and their answers |
| `code` | Only answers with this status |

`text`, `header` or a condition `header:` in the query is needed. All the conditions about the message must hold in the same message.

```bash
api http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' -d '{"last": "24h", "text": "campaign: 77(31|32)", "regex": true, "method": "INVITE"}'
api http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' -d '{"last": "24h", "query": "header:\"X-Campaign=7731\" code:486"}'
api http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' -d '{"last": "24h", "header": "X-Campaign", "code": 486}'
```

The header conditions of the query are `header:X-Campaign` (it is present) and `header:"X-Campaign=7731"` (its content has that text). A normal search refuses them.

## Follow it

```bash
api http://127.0.0.1:9063/api/v1/deep-searches
api http://127.0.0.1:9063/api/v1/deep-searches/JOB_ID
```

It goes from the newest call to the oldest. `complete_from` says from when on everything was looked at, and `covered` which share of the range that is.

| State | Meaning |
|---|---|
| `queued` | It waits for its turn; `position` says which |
| `running` | It works |
| `paused` | The collector is busy with the calls that arrive: its write queue fills (`write_queue`) or something was dropped (`drops`). It goes on by itself |
| `finished` | It looked at the whole range |
| `stopped` | It reached a limit, which `reason` names. Its matches are valid; from `complete_from` back, nothing was looked at |
| `failed` | The storage could not be read (`storage`) or the matches could not be written (`disk`) |
| `cancelled` | By a request, or because its token or account ended |
| `interrupted` | The collector stopped. A deep search does not start again by itself |

`skipped` counts the calls that could not be looked into, and why: their detail expired before the call did (`detail_expired`), was over the size limit (`detail_too_large`), cannot be read (`detail_unreadable`), or was dropped in the meantime (`day_dropped`). No match in them does not mean that the text was not there.

## Read the matches

You can read them while it works:

```bash
api http://127.0.0.1:9063/api/v1/deep-searches/JOB_ID/matches
```

```json
{
  "state": "finished",
  "matches": [
    {"call_uuid": "0198…", "first_at": "2026-12-23T15:41:07.12Z", "seq": 1, "late": false, "node": "edge-a", "message": "INVITE", "captured_at": "2026-12-23T15:41:07.12Z", "offset": 212, "context": "…X-Campaign: 7731…", "context_encoding": "utf8"}
  ],
  "next": null
}
```

There is one match for each message, with the text around it. Open the call with its `call_uuid`; `seq` is the number of the message there. While the deep search works, `next` is always present: ask again with it as `cursor` for what was found since then.

Each reading applies the permissions that you have at that moment. Matches are deleted 24 hours after the end (`expires_at`), and are not part of backups.

## Cancel one

```bash
api -X POST http://127.0.0.1:9063/api/v1/deep-searches/JOB_ID/cancel
```

It ends at once and keeps the matches that it has. Each one sees and cancels their own deep searches. With `settings.manage` as well, and without limits, those of everybody.

## Make it shorter

- Add conditions to `query`, and choose a shorter range.
- Look for a text of three letters or more. Without one the answer says `slow: true`: every message has to be decoded and read whole. That also happens with an expression such as `\d+`, which has no fixed text.
- One works for each person or token at a time, and two in total. The others wait.

## Limits and their cost

All deep searches together use at most half of one processor, the work of the database included, and read at most 32 MiB per second. A deep search ends after 30 minutes of work or 10,000 matches. These limits are in the section `deep_search` of the [configuration](../reference/configuration.md); `enabled: false` turns deep searches off and stops those that work.

At this share, a test computer looked at 100,000 short calls in 10 to 25 seconds, with PostgreSQL or SQLite. Calls with many messages and slow disks take longer.

Starting one, cancelling it and reading its matches leave a record of who did it and what was looked for.
