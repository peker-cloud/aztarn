---
title: Threat model
section: 9
status: complete
---

# Threat model

This page says what Aztarn protects, from whom, and by which means. It covers the agent, the collector, the storage and the API; users, sessions and the web interface are added with specification 008.

## What is protected

| Asset | Where it is |
|---|---|
| Call data: numbers, addresses, raw SIP | The database or data directory, the optional archive, backups with `--with-calls` |
| The internal certification authority and the enrolled nodes | `state.dir` of the collector, and every backup |
| Credentials: database, archive, HEP keys | Files with mode 0600 or environment variables |
| The history itself | The database: it must not disappear because one component was taken over |
| The audit files | `state.dir`; see [Audit log](audit-log.md) |
| Who searched for what | The access record in `state.dir`, saved searches and the matches of deep searches. They hold numbers and, in the matches, pieces of SIP |
| API tokens | Only their hashes, in `state.dir`. The token is shown once |

## Who is considered

| Attacker | What limits them |
|---|---|
| Somebody on the network path | TLS 1.3 with mutual authentication between agent and collector; `sslmode=verify-full` for a remote database; HTTPS for the archive |
| Somebody who can reach the collector's ports | Agents need a certificate of the internal authority. HEP needs a known address and, if configured, a key. No HEP port opens by itself |
| Somebody who can reach the API | It listens only on the host by default and refuses to start on another address without encryption. Everything but the version and the document of the API needs a token. Failed attempts are limited to 10 per minute and address, and recorded |
| Somebody who holds a token | Its permissions, its nodes and its expiry. A call that it may not see answers like one that does not exist. Requests, streams and searches are limited per token, each search has a time limit, and everything it searches or reads is recorded |
| Somebody who sends a crafted query | The parser is fuzzed and bounded, and the text of a query reaches the database only as a parameter, never as SQL. Expressions run in linear time |
| Somebody who sends crafted SIP, RTP or HEP | Every parser is fuzzed and bounded; tables and queues have limits and count what they refuse |
| Somebody who controls a monitored node | The agent opens no port and accepts only the instructions of its protocol. Its certificate can be revoked. It can send false data about its own node, not read data of others |
| Somebody who controls the collector process | The database roles below |
| Somebody who can change files in the archive or a backup | Every file is verified against its manifest before anything is loaded; encrypted backups cannot be changed without the key |

## Database roles

The collector does not own what it writes. PostgreSQL enforces this, not Aztarn:

| Role | Rights | If its credential is stolen |
|---|---|---|
| `aztarn_writer` | INSERT on call data; reads the operational tables, and updates only the range of start times of a day | False calls can be added. Stored calls cannot be read, changed or deleted, and a day cannot be marked as archived to have it dropped |
| `aztarn_reader` | SELECT | Stored calls can be read, and nothing changed |
| `aztarn_maintenance` | Owns the tables | Everything can be read and erased |

By default the collector holds all three, and opens the maintenance connection only while it works. For more separation, [keep the maintenance credential out of the service](../installation/database.md#keep-the-maintenance-credential-out-of-the-service): a taken-over collector can then add and read calls, but not erase them.

`aztarn storage check` compares the rights of each role with the expected ones, and the collector refuses to start with a difference (AZ-1205).

With SQLite there are no roles: whoever controls the service user controls the data. An archive with write-only credentials keeps a copy out of their reach.

## The API

- **A stolen token works until it is revoked or expires.** The database does not limit it: the collector reads with `aztarn_reader`, and decides what each token sees. After a revocation the next request is refused, and live streams end within 5 seconds.
- **A token limited to nodes** sees each call that one of its nodes observed, complete, including what other nodes observed. It does not keep customers apart.
- **Reading is recorded** in the [access record](audit-log.md#access-record), and nothing is read without its record.
- **Deep searches and searches** have their own limits of processor, connections and time, so that nobody can stop the capture of calls with them.
- **A token with `nodes.manage`** can enroll and revoke agents. Create it only for a program that does that.
- **A reverse proxy** sees everything in clear. Whoever controls an address in `api.trusted_proxies` can write any client address into the access record.

[Hardening](hardening.md#the-api) says what to do about each.

## The archive

The credentials that upload can only write. They cannot list, read or delete, so a stolen one exposes no calls. It could overwrite objects: turn on versioning or object lock in the bucket if that matters to you. The credentials that read are separate, and are needed only on the day somebody brings data back.

## Backups

A backup always holds the private key of the internal authority, and also the hashes of the API tokens, the access record and the saved searches. Whoever reads it can create certificates that agents and the collector accept. Encrypt it with `--recipient`, so that not even the host that makes it can read it. See [Backup and restore](../operations/backup-and-restore.md#encryption).

## What is not covered

- Root on the host of the collector or of the database: root can read memory, files and credentials.
- Encryption of the database files: use an encrypted volume.
- What a person with a valid token does with the answers.
- Proof against somebody who controls the service user: that person can write the chains of the audit files and of the access record again.
- The content of calls on the network: Aztarn does not change how your SIP and RTP are transported.
