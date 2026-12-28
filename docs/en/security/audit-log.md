---
title: Audit log
section: 9
status: complete
---

# Audit log

The collector writes a record of every action that changes who may connect or which data is kept. The records are in files of its state directory, so that they exist also when the database does not answer. Who searched and read calls is in the [access record](#access-record), which is separate. What somebody does in the web interface leaves the same records as in the API, with the token that they signed in with. Users are added with specification 008.

## What is recorded

| `action` | When | `target` |
|---|---|---|
| `token_create` | An enrollment token was created | The token ID, never its secret |
| `agent_revoke` | An agent was revoked | The node ID |
| `config_reload` | The configuration was read again. `changes` lists each retention that changed, with its old and new value | The configuration file |
| `storage_rehydrate` | A day was brought back from the archive | The day |
| `storage_restore` | A backup was restored | The storage and the time of the backup |
| `api_token.create`, `api_token.renew`, `api_token.revoke` | An API token was created, renewed or revoked. `api_token` has its name, permissions, nodes and expiry | The token ID, never its secret |
| `api_token.permissions` | The permissions of an API token were changed. `api_token` has them before and after | The token ID |
| `definitions.change`, `definitions.confirm`, `definitions.reset` | Trunks, numbers, rules or thresholds were changed, confirmed or returned to the defaults. `changes` lists each value before and after | The new version |
| `suppression.create`, `suppression.end` | A rule was suppressed for a time, or somebody ended that before. `changes` has the rule, the scope, the times and the reason | The suppression ID |
| `link.review` | Somebody confirmed or rejected a link between two legs, or undid it. `changes` has the state before and after | Both calls, by their internal ID |
| `statistics.recompute` | The statistics of a day were counted again | The day |

**The record comes first.** If it cannot be written, the action does not take place (AZ-1152) and the command says so.

## Read it

The files are `state.dir/audit/audit-0001.jsonl` and so on, with one JSON record per line:

```bash
sudo tail -n 20 /var/lib/aztarn/collector/audit/audit-0001.jsonl | jq .
sudo jq -r 'select(.action == "config_reload" and .changes) | [.at, .actor.user, .changes[]] | @tsv' /var/lib/aztarn/collector/audit/audit-*.jsonl
```

| Field | Content |
|---|---|
| `at` | Time, UTC |
| `actor` | User ID and name of the process that asked. For the web interface and the API, the name of the token in `user` and its ID in `api_token` |
| `action`, `target` | See above |
| `result` | `ok`, or `refused` with its `code` |
| `changes` | Settings that changed |
| `prev_sha256` | SHA-256 of the record before this one |

## Verify it

Each record holds the hash of the previous one, also from one file to the next, so a record that was changed or removed is detected:

```bash
aztarn collector status --diag | jq .audit
```

The result names the file and the line of the first difference. Somebody who controls the service user could write the whole chain again: copy the files to another host regularly if you need proof against that.

## Size

A file holds 16 MiB and at most 16 files are kept, enough for several hundred thousand records. Nothing is ever deleted or overwritten: when the last file is full, actions that need a record are refused until you make space. To do that, stop the collector, move the whole `audit` directory to a safe place, and start it. A new chain begins.

Moving only the oldest files is reported as a missing file by the verification.

## After a restore

A restore brings back the audit files of the backup and continues their chain with a `storage_restore` record. With `--replace`, the files that were on the host are kept beside them as `audit-replaced-TIME`, and also end with a record of the restore.

The [access record](#access-record) is kept in the same way as `access-replaced-TIME`. Nothing deletes these directories: remove them when your own rules allow it, because the access record holds numbers.

## Access record

Every search and every reading of raw SIP through the API leaves a record of who did it, from where, and what was asked. A search without its record does not take place: if it cannot be written, the request is refused (AZ-1341). Revoking a token still works then, because the audit files are separate.

The files are `state.dir/access/access-DAY-NUMBER.jsonl`, with one JSON record per line:

```bash
sudo jq -r 'select(.action == "search") | [.at, .who.name, .from, .object.query] | @tsv' /var/lib/aztarn/collector/access/access-*.jsonl
sudo jq -r 'select(.object.call == "CALL_UUID") | [.at, .who.name, .action] | @tsv' /var/lib/aztarn/collector/access/access-*.jsonl
```

| `action` | When |
|---|---|
| `search`, `transactions.search`, `live.search` | A search. Its next pages leave no other record |
| `call.read_raw` | A call was opened with its raw SIP |
| `live.subscribe`, `live.end` | A live stream began and ended |
| `deep_search.create`, `deep_search.cancel`, `deep_search.read_matches` | Deep searches |
| `correlation.pairs` | A program sent pairs of Call-IDs. Of the pairs there is only how many |
| `finding.acknowledge`, `finding.undo` | Somebody [acknowledged](../user-guide/findings.md) the findings of a rule in a call, or set them as pending again |
| `session.begin`, `session.end` | Somebody signed in to the web interface, and the session ended. `object` has its kind and the reason of the end: `sign_out`, `idle`, `max`, `token` (expired, revoked or renewed) or `limit` |
| `access.denied` | A sign-in that was not accepted (AZ-1400), a request without a valid token, or without the permission. The first of an address in a minute has its own record; the others are one record with `count` and `until` |

| Field | Content |
|---|---|
| `at`, `id` | Time, UTC, and ID of the request, which the answer also has |
| `who` | Kind, ID and name of the token. A token that is not valid is never written, not even in part |
| `from` | Address of the client |
| `object` | The query with its range, the saved search, the text of a deep search, or the call. Of the list of findings, also the state, the rule and the severity; of an acknowledgement, the call and the rule, not the note |
| `result`, `code`, `calls` | `ok`, `partial`, `refused` or `error`, with the AZ code, and how many calls were returned |
| `prev_sha256` | SHA-256 of the record before this one |

**It holds the numbers that people searched for.** Give access to it as you would to the calls. Backups include it.

It is kept for 90 days (`access_log.retention`) and up to 256 MiB (`access_log.max_bytes`). At that size the oldest file is deleted, and the event AZ-1340 names the period that was lost.

To check that nothing was changed or removed:

```bash
sudo aztarn collector access-record verify
```

It names the file and the line of the first difference and exits with 1. The oldest files are deleted by age, so the check begins with the first one that is left. That somebody deleted only the oldest ones cannot be seen: copy the files to another host if you need proof of that. A power failure can lose the records of the last second.
