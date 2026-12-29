---
title: Audit log
section: 9
status: complete
---

# Audit log

Aztarn writes down who did what, when and from where, in two records:

- the **administrative record**: every action that changes who may enter, what is defined or which data is kept;
- the [access record](#access-record): who signed in, searched, opened calls and read their SIP messages.

They are files in the state directory of the collector, so that they exist also when the database does not answer. They are separate, so that many searches never prevent an administrative action. Nothing in Aztarn changes a record or deletes a single one.

## Look something up

Open **Audit** in the web interface. It needs the permission `audit.view`, which the role Administrator has.

![Audit with its filters and the newest records of both](../images/audit.png)

- **Who opened a call?** Open the call and press **Who opened it**. The list has who opened it or read its messages, when and from which address.
- **What did somebody do?** Write their name in **Person** and choose the time. A name in the list does the same.
- **Who searched for a number?** Write it in **About**. It finds exact text inside a record: a call, a number, the name of a role.
- **Whole record** shows every part of it, as the API gives it.

A search takes 10 seconds at most. If the time is not enough for the range, the page says so and goes on from there with **Go on**. Reading the audit leaves a record too, once for each search.

**Export as CSV** and **Export as JSON** save what the filters give, up to 100,000 records, and leave a record of the export. In CSV, a text that a spreadsheet would run as a formula begins with an apostrophe.

Programs use `GET /api/v1/audit` and `GET /api/v1/audit/export`; see the [API](../reference/api.md).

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
| `alert_silence.create`, `alert_silence.end` | Alerts were silenced, or somebody ended that before. `changes` has what the silence covers, the times and the reason | The silence ID |
| `alert_destination.test` | A test was sent to a destination of alerts | The destination |
| `suppression.create`, `suppression.end` | A rule was suppressed for a time, or somebody ended that before. `changes` has the rule, the scope, the times and the reason | The suppression ID |
| `link.review` | Somebody confirmed or rejected a link between two legs, or undid it. `changes` has the state before and after | Both calls, by their internal ID |
| `statistics.recompute` | The statistics of a day were counted again | The day |
| `user.create`, `user.change`, `user.disable`, `user.enable`, `user.delete` | An account was created, changed, disabled, enabled or deleted. `changes` has its roles and limits before and after | The ID of the account |
| `user.password`, `user.second_factor`, `user.unlock`, `user.sessions_end` | A password or a second factor changed, an account did not have to wait any more, or its sessions were ended. Never the password or a code | The ID of the account |
| `role.create`, `role.change`, `role.delete` | A role was created, changed or deleted, with its permissions before and after | The ID of the role |
| `mapping.create`, `mapping.change`, `mapping.delete` | What a group of an identity provider gives was changed | The ID of the mapping |
| `api_token.owner` | A token was given to another person | The token ID |
| `sign_in.tokens` | Whether people sign in with a token was changed | The new value |
| `audit.export` | Records were exported. `changes` has the format and the filters | The period |
| `audit.expired` | The oldest records were deleted by age or size | The period |

**The record comes first.** If it cannot be written, the action does not take place (AZ-1152) and the command says so.

## Read the files

The files are `state.dir/audit/audit-0001.jsonl` and so on, with one JSON record per line:

```bash
sudo tail -n 20 /var/lib/aztarn/collector/audit/audit-0001.jsonl | jq .
sudo jq -r 'select(.action == "config_reload" and .changes) | [.at, .actor.user, .changes[]] | @tsv' /var/lib/aztarn/collector/audit/audit-*.jsonl
```

| Field | Content |
|---|---|
| `at` | Time, UTC |
| `actor` | `kind` is `user`, `token` or `process` (a command on the server), with `id`, the name in `user`, the address in `from` and the browser or program in `client`. `token` is the token that a person used |
| `action`, `target` | See above |
| `result` | `ok`, or `refused` with its `code` |
| `changes` | Settings that changed |
| `prev_sha256` | SHA-256 of the record before this one |

## Verify them

Each record holds the hash of the previous one, also from one file to the next, so a record that was changed or removed is detected. The file `end` beside them has the hash of the newest one. The collector checks both records once a day and when it starts, and **Audit** says when it did and what it found. To check them now:

```bash
sudo aztarn collector audit verify
sudo aztarn collector access-record verify
```

Each names the file and the line of the first difference, and exits with 1.

- When Aztarn deletes the oldest files, a record has their period and their last hash. Files that are missing without it are reported.
- Somebody who controls the service user could write the whole chain again, or delete `end` and then change the newest record. Send a [copy to syslog](#send-a-copy-to-syslog), or copy the files to another host, if you need proof against that.
- A power failure can lose the records of the last second of the access record. A change made in that second to a record that is not in `end` yet is not detected either.

## How long they are kept

| | Time | Size |
|---|---|---|
| Administrative record | `storage.retention.audit`, 365 days | `audit.max_bytes`, 256 MiB |
| Access record | `access_log.retention`, 90 days | `access_log.max_bytes`, 256 MiB |

At either limit the oldest files are deleted, and a record says which period they had: `audit.expired` or `records.expired`. By size, it is also the event AZ-1722 or AZ-1340. If that record cannot be written, nothing is deleted.

## Send a copy to syslog

It is off by default. A copy on another host shows what was there if somebody changes the files.

```yaml
audit:
  syslog:
    address: tls://syslog.example.com:6514   # or tcp:// or udp://
    ca_file: /etc/aztarn/syslog-ca.pem       # empty: the authorities of the system
```

Reload with `systemctl reload aztarn-collector`. Each record is one message of RFC 5424 with its JSON. **It has the numbers that people searched for**: use `tls://` unless the network is yours.

A server that does not answer stops nothing: 10,000 records wait in memory, and then the oldest are dropped and counted in `collector_audit_forward_dropped_total`. The files of the collector always have them all. With `tcp://` and `udp://`, what is sent while the server closes the connection can be lost without a count.

## After a restore

A restore brings back the audit files of the backup and continues their chain with a `storage_restore` record. With `--replace`, the files that were on the host are kept beside them as `audit-replaced-TIME`, and also end with a record of the restore.

The [access record](#access-record) is kept in the same way as `access-replaced-TIME`. Nothing deletes these directories: remove them when your own rules allow it, because the access record holds numbers.

## Access record

Every search, and every call that is opened or read, leaves a record of who did it, from where, and what was asked. A search without its record does not take place: if it cannot be written, the request is refused (AZ-1341). Revoking a token still works then, because the audit files are separate.

The files are `state.dir/access/access-DAY-NUMBER.jsonl`, with one JSON record per line:

```bash
sudo jq -r 'select(.action == "search") | [.at, .who.name, .from, .object.query] | @tsv' /var/lib/aztarn/collector/access/access-*.jsonl
sudo jq -r 'select(.object.call == "CALL_UUID") | [.at, .who.name, .action] | @tsv' /var/lib/aztarn/collector/access/access-*.jsonl
```

| `action` | When |
|---|---|
| `search`, `transactions.search`, `live.search` | A search. Its next pages leave no other record |
| `call.open` | A call was opened, without its raw SIP. Once an hour for each person and call |
| `call.read_raw` | The SIP messages of a call were read |
| `live.subscribe`, `live.end` | A live stream began and ended |
| `deep_search.create`, `deep_search.cancel`, `deep_search.read_matches` | Deep searches |
| `correlation.pairs` | A program sent pairs of Call-IDs. Of the pairs there is only how many |
| `finding.acknowledge`, `finding.undo` | Somebody [acknowledged](../user-guide/findings.md) the findings of a rule in a call, or set them as pending again |
| `alert.view` | Somebody opened an alert or its history |
| `session.begin`, `session.end` | Somebody signed in to the web interface, and the session ended. `object` has how they signed in, the kind of session and the reason of the end |
| `audit.search` | Somebody read the audit, with the filters |
| `sso.test` | Somebody looked at what a person of a provider would get |
| `records.expired` | The oldest records were deleted by age or size |
| `access.denied` | A sign-in that was not accepted (AZ-1400), a request without a valid token, or without the permission. The first of an address in a minute has its own record; the others are one record with `count` and `until` |

| Field | Content |
|---|---|
| `at`, `id` | Time, UTC, and ID of the request, which the answer also has |
| `who` | Kind (`user` or `token`), ID and name, and in `token` the token that a person used. A token that is not valid is never written, not even in part. A name that was typed to sign in is only written when there is an account with it |
| `from`, `client` | Address of the client, and its browser or program |
| `object` | The query with its range, the saved search, the text of a deep search, or the call. Of the list of findings, also the state, the rule and the severity; of an acknowledgement, the call and the rule, not the note |
| `result`, `code`, `calls` | `ok`, `partial`, `refused` or `error`, with the AZ code, and how many calls were returned |
| `prev_sha256` | SHA-256 of the record before this one |

**It holds the numbers that people searched for.** Give access to it as you would to the calls. Backups include it.
