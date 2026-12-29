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
| The web interface does not open, asks to sign in, or does not change | [Below](#the-web-interface) |

Symptoms of media are added with their specification.

## The API refuses a request

| Status | What to check |
|---|---|
| The connection is closed or refused | The API listens only on the host by default. Without its own certificate it accepts only the proxies in `api.trusted_proxies`. `aztarn collector status` shows the address |
| 400 with AZ-1310 | The proxy does not send `X-Forwarded-Proto: https`, or the client reached it without encryption |
| 401 | The token expired, was revoked, or was not sent: `aztarn collector api-token list --all` |
| 403 | A permission is missing (AZ-1321), or the token or person has limits and asks about the whole installation (AZ-1322) |
| 404 for a call that exists | It is outside the limits of the token or person |
| 429 | Too many requests (AZ-1324) or live streams (AZ-1327). Wait the seconds of `Retry-After`, or close a stream |
| 503 with AZ-1307 | Too many searches at the same time, in total or for the same token or person. Wait the seconds of `Retry-After` |
| 503 with AZ-1325 | The database does not answer. Live calls still work |
| 503 with AZ-1341 | The access record cannot be written: look at the free space and the permissions of `state.dir` |

A token that was revoked works again: a backup made before the revocation was restored on another host. Revoke it again; see [Backup and restore](backup-and-restore.md#restore-on-a-new-host).

## The web interface

| You see | What to check |
|---|---|
| The page does not open from another computer | The API listens only on its host by default. Use SSH, or [open it to the network](../installation/collector-configuration.md#open-the-api-to-the-network) |
| A line of JSON with AZ-1320 in place of the sign-in page | `ui.enabled` is `false` |
| The name and password are not accepted (AZ-1701) | The answer is the same for a name that does not exist, a wrong password, a disabled account and one that waits after 5 failed attempts. **Access** tells which. If no administrator can enter, see [Account recovery](../security/account-recovery.md) |
| Single sign-on is refused | See [If somebody cannot enter](../administration/sso-and-tokens.md#if-somebody-cannot-enter) |
| The token is not accepted (AZ-1400) | It was not copied whole, or it expired or was revoked. The answer is the same for all of these: `aztarn collector api-token list --all` tells which |
| The sign-in page comes back again and again behind a proxy | The proxy removes the cookie, or does not send `X-Forwarded-Proto: https` |
| A form is refused with AZ-1401 | The proxy changes the `Host` header. Pass it on as the browser sent it |
| A screen is not in the menu | Your role lacks its permission. A monitoring screen has only the live panel (AZ-1402) |
| Everybody has to sign in again | The collector was restarted: sessions are kept in memory |
| The live panel says that its values are not current | The connection was lost, or it is the fifth panel of the same person or token (AZ-1327): the limit is `api.max_streams_per_identity`. Behind a proxy, turn its buffering off |
| The live panel changes every 5 seconds only | The collector is busy with the calls that arrive, and says so. See [Collector troubleshooting](collector-troubleshooting.md) |
| Times are some hours off | Look at the time zone, beside each time. It is that of the browser unless the [preferences](../user-guide/screens.md#preferences) say another |
| The page asks to be loaded again | The collector was updated while the page was open |

## A search is slow or incomplete

- **The answer is marked as partial.** The search reached `search.timeout`. Everything from `complete_from` on is there, and the next page goes on from that point.
- **What makes it fast** is a number, a Call-ID, an address or a response code. A search only by User-Agent, codec or duration that few calls have reads every call of the range. Add a condition or shorten the range.
- **Every search is slow.** Compare `collector_search_seconds` with the load of the disk; see [Database tuning](database-tuning.md).
- **A deep search is paused.** The collector gives priority to the calls that arrive. It goes on by itself when the write queue empties.
- **A node has fewer calls in the counts than in a search.** Counts use the node that observed the call first; see [Monitoring](monitoring.md#counts-by-node).
