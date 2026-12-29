---
title: Backup and restore
section: 8
status: complete
---

# Backup and restore

`aztarn backup` writes one file while the collector runs. `aztarn restore` checks the whole file first and then brings everything back, on the same host or on a new one.

## What a backup holds

| Content | Included |
|---|---|
| The configuration file | Always |
| The state directory: internal authority, enrolled nodes, accounts with their roles, tokens, audit files, access record, saved searches, preferences, and the trunks, numbers, rules and suppressions; also the alert rules, silences, active alerts and their history | Always. Without it every agent has to enroll again |
| Operational data in the database | Always |
| Stored calls with their findings, acknowledgements and links between legs, and the statistics of quality and concurrent calls | With `--with-calls` |
| Credential files that the configuration names | With `--with-secrets`; without it, the command lists them |

Everything stored is from one moment, also while calls are being written. Deep searches and their matches are not included, and neither are the sessions of the web interface.

## Make a backup

```bash
sudo aztarn backup --out /var/backups/aztarn-$(date +%Y%m%d).tar.zst.age --recipient age1pq1EXAMPLE
```

- The file has mode 0600, appears only when it is complete, and never replaces another one. `--out -` writes to a pipe.
- PostgreSQL needs the maintenance credential. If it is not in the configuration, add `--maintenance-dsn-file`.
- In standalone mode, the command finds `/etc/aztarn/standalone.yaml` by itself.
- With `--with-calls`, expect about the size of the stored details. On a large installation the [archive](../administration/archive.md) suits call history better, because it uploads each day once.

For a daily backup, run it from a timer, copy the file to another host, and delete old ones there.

### Encryption

Every backup holds the private key of the internal authority, hashes of the passwords and of the enrollment and API tokens, and the secrets of the second factors. The access record has the queries of the searches, with their numbers. Without encryption the command prints a warning with what is inside. There are two ways to encrypt:

- **A public key** (recommended): this host can make backups and cannot read them. Create the pair on another machine with `age-keygen -pq -o backup-key.txt`, keep that file there, and use the printed `age1pq1…` value with `--recipient`.
- **A passphrase** in a file with mode 0600: `--passphrase-file /etc/aztarn/backup-passphrase`. Keep a copy elsewhere: without it nobody can open the backup.

A key or passphrase is never accepted as the value of an argument, because other users of the host can see those.

## Check a backup

```bash
sudo aztarn restore --in aztarn-20261220.tar.zst.age --identity-file backup-key.txt --verify-only
```

It reads the whole file, compares every part with the manifest and changes nothing. Try a real restore on a spare host now and then: a backup that nobody has restored is an assumption.

## Restore on a new host

1. Install the same version of Aztarn, or a newer one, and create the service user and its directories:

   ```bash
   sudo install -m 0755 aztarn /usr/local/bin/aztarn
   sudo useradd --system --no-create-home --shell /usr/sbin/nologin aztarn
   sudo install -d -m 0750 -o root -g aztarn /etc/aztarn
   sudo install -d -m 0755 -o aztarn -g aztarn /var/lib/aztarn
   ```

2. With PostgreSQL, create the roles and the empty database as in [Database](../installation/database.md#roles), and put the credential files in place. With `--with-secrets` they come from the backup.

3. Restore. Without a configuration file on the host, the one of the backup is used and written:

   ```bash
   sudo aztarn restore --in aztarn-20261220.tar.zst.age --identity-file backup-key.txt
   ```

4. The command lists the files that the configuration names and that do not exist here. Create them, and give the service user what it has to read:

   ```bash
   sudo chown aztarn:aztarn /etc/aztarn/*
   ```

5. Start the collector and look at it:

   ```bash
   sudo systemctl start aztarn-collector
   sudo aztarn collector status
   sudo aztarn storage days
   ```

6. Agents reconnect by themselves if the new host has the name or address that they use. They keep their certificates.

7. Look at the API tokens that the command listed. A new host cannot know what was revoked or renewed after the backup, so every token comes back expired. Renew those that are still in use, and give the new token to its owner. Their saved searches and preferences stay:

   ```bash
   sudo aztarn collector api-token renew ID
   ```

   People sign in to the web interface again, with the password and the second factor of the backup: a backup has no sessions.

   To see all of them:

   ```bash
   sudo aztarn collector api-token list --all
   ```

### Alerts after a restore

The alerts that were active in the backup end with the reason "A backup was restored", and nobody is notified of them: they are about another moment. The rules then begin as after any start: those about calls after one whole window. Silences are still in force until their end.

The destinations need their secrets, which are files outside the state directory: they are among the ones that step 4 names. To try a restore on a spare host without sending anything, take `alerts.destinations` out of its configuration.

## Restore over existing data

Without `--replace`, a restore into a system that holds data changes nothing and exits with 12. With it, the state and everything stored are replaced:

```bash
sudo systemctl stop aztarn-collector
sudo aztarn restore --in aztarn-20261220.tar.zst --replace
sudo systemctl start aztarn-collector
```

- It asks for the name of the host; `--yes` is for scripts.
- Call data that is stored now is removed, also when the backup has none.
- The configuration file of the host stays. If the one of the backup differs, it is written beside it as `collector.yaml.from-backup`.
- The audit files and the access record that were there are kept; see [Audit log](../security/audit-log.md#after-a-restore).
- Accounts that were disabled or deleted here stay so, also when the backup has them as active.
- API tokens that were revoked here stay revoked, also when the backup has them as valid. Tokens that were renewed here since keep their newer secret. Tokens created after the backup are gone, and everybody signs in to the web interface again.

## Versions and interruptions

- A backup of PostgreSQL restores into PostgreSQL, and one of SQLite into SQLite.
- A backup of an older version is migrated after loading. One of a newer version is refused (AZ-1243).
- If a restore stops half way, for example because the disk is full, run it again with `--replace`. With PostgreSQL the collector does not start on a partial restore.

| Exit code of `restore` | Meaning |
|---|---|
| 0 | Restored, or verified with `--verify-only` |
| 1 | It could not be done, for example because the collector is running |
| 9 | The audit record could not be written; nothing was changed |
| 12 | The target already holds data (AZ-1241) |
| 13 | The backup is damaged or incomplete, or the key does not match (AZ-1242) |
