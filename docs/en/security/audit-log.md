---
title: Audit log
section: 9
status: complete
---

# Audit log

The collector writes a record of every action that changes who may connect or which data is kept. The records are in files of its state directory, so that they exist also when the database does not answer. The audit log of users and what they looked at is added with specification 008.

## What is recorded

| `action` | When | `target` |
|---|---|---|
| `token_create` | An enrollment token was created | The token ID, never its secret |
| `agent_revoke` | An agent was revoked | The node ID |
| `config_reload` | The configuration was read again. `changes` lists each retention that changed, with its old and new value | The configuration file |
| `storage_rehydrate` | A day was brought back from the archive | The day |
| `storage_restore` | A backup was restored | The storage and the time of the backup |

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
| `actor` | User ID and name of the process that asked |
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

The access record of the API, which tells who searched and read calls, is kept in the same way as `access-replaced-TIME`. Nothing deletes these directories: remove them when your own rules allow it, because the access record holds numbers.
