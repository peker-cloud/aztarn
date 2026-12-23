---
title: Upgrade and rollback
section: 8
status: complete
---

# Upgrade and rollback

This page describes what an upgrade does to the stored data. The packages and the container files, with their own steps, are added with specification 011.

## Upgrade the collector

1. Make a [backup](backup-and-restore.md), and check it with `--verify-only`.
2. Replace the binary and restart the service:

   ```bash
   sudo install -m 0755 aztarn /usr/local/bin/aztarn
   sudo systemctl restart aztarn-collector
   ```

3. Look at the result:

   ```bash
   sudo aztarn collector status
   sudo aztarn storage check
   ```

On stop, the collector closes the calls in progress and stores what is queued. Agents keep what they capture meanwhile in their queue and send it when the collector is back.

## Migrations

A new version can bring changes to the database, called migrations:

- They are part of the binary and numbered. The collector applies the missing ones when it starts, before it opens any port.
- Each one is a single transaction. If it fails, nothing of it stays, the collector stops with AZ-1206, and the next start tries again.
- They do not rewrite the stored days, so they do not take longer with more history.

### With a separate maintenance command

If the service has no maintenance credential, it cannot migrate and stops with AZ-1203. Run the command between the two versions:

```bash
sudo systemctl stop aztarn-collector
sudo install -m 0755 aztarn /usr/local/bin/aztarn
sudo systemctl start aztarn-maintain.service
sudo systemctl start aztarn-collector
```

## Go back to the previous version

Migrations only go forward. An older binary does not start on a newer schema (AZ-1202), and changes nothing:

- **The upgrade had no migration**: install the previous binary and restart.
- **It had one**: install the previous binary and [restore](backup-and-restore.md#restore-over-existing-data) the backup from before the upgrade. Calls stored since then are lost, unless they are in the archive.

`aztarn storage check` shows the version of the stored schema and the one that the binary knows.
