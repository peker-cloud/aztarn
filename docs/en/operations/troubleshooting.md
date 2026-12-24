---
title: Troubleshooting by symptom
section: 8
status: stub
---

# Troubleshooting by symptom

Find the symptom and go to its page. Every error carries an AZ code, explained in the [error code reference](../reference/error-codes.md).

| Symptom | Where |
|---|---|
| A node sends nothing, or its agent does not connect | [Agent troubleshooting](agent-troubleshooting.md) |
| Messages are missing, repeated or in an unexpected order; HEP does not arrive; the collector is not ready | [Collector troubleshooting](collector-troubleshooting.md) |
| Calls are not stored, the disk is full, a call opens without its messages | [Storage troubleshooting](storage-troubleshooting.md) |
| The API refuses a request, or a search is slow or incomplete | Below |

Symptoms of media and of the web interface are added with their specifications.

## The API refuses a request

| Status | What to check |
|---|---|
| The connection is closed or refused | The API listens only on the host by default. Without its own certificate it accepts only the proxies in `api.trusted_proxies`. `aztarn collector status` shows the address |
| 400 with AZ-1310 | The proxy does not send `X-Forwarded-Proto: https`, or the client reached it without encryption |
| 401 | The token expired, was revoked, or was not sent: `aztarn collector api-token list --all` |
| 403 | A permission is missing (AZ-1321), or the token is limited to nodes and asks about the whole installation (AZ-1322) |
| 404 for a call that exists | No node of the token observed it |
| 429 | Too many requests (AZ-1324) or live streams (AZ-1327). Wait the seconds of `Retry-After`, or close a stream |
| 503 with AZ-1307 | Too many searches at the same time, in total or for the token. Wait the seconds of `Retry-After` |
| 503 with AZ-1325 | The database does not answer. Live calls still work |
| 503 with AZ-1341 | The access record cannot be written: look at the free space and the permissions of `state.dir` |

A token that was revoked works again: a backup made before the revocation was restored on another host. Revoke it again; see [Backup and restore](backup-and-restore.md#restore-on-a-new-host).

## A search is slow or incomplete

- **The answer is marked as partial.** The search reached `search.timeout`. Everything from `complete_from` on is there, and the next page goes on from that point.
- **What makes it fast** is a number, a Call-ID, an address or a response code. A search only by User-Agent, codec or duration that few calls have reads every call of the range. Add a condition or shorten the range.
- **Every search is slow.** Compare `collector_search_seconds` with the load of the disk; see [Database tuning](database-tuning.md).
- **A deep search is paused.** The collector gives priority to the calls that arrive. It goes on by itself when the write queue empties.
- **A node has fewer calls in the counts than in a search.** Counts use the node that observed the call first; see [Monitoring](monitoring.md#counts-by-node).
