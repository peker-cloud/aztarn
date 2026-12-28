# Research: Storage, Retention and Archive

Decisions for [plan.md](./plan.md). Each entry gives the decision, why, and what else was considered.

## R-01. Storage interface and packages (FR-021)

- **Decision**: One package, `internal/storage`, defines three small interfaces ([contracts/storage-interface.md](./contracts/storage-interface.md)):
  - `Writer`: the collector's `CallSink` (write a batch, ready);
  - `Reader`: read a call, list rows, read aggregates;
  - `Maintainer`: migrate, prepare, freeze, drop, measure.

  Two backends implement them: `internal/storage/postgres` and `internal/storage/sqlite`. The bounded in-memory sink of 002 stays as `storage.backend: memory`, for tests and evaluation only. Rules that do not depend on the engine (day of a record, completeness, retention plan, free-space decision) are plain functions in `internal/storage`, tested once.
- **Rationale**: Contract tests run the same cases against each backend (SC-006). Three interfaces match the three database roles, so a caller cannot reach more than its role allows.
- **Alternatives considered**: An ORM or query builder (new dependency, hides the bulk path). One large interface (mixes roles).

## R-02. The day a record belongs to (FR-010, FR-025, edge cases)

- **Decision**:
  - Every call table has an explicit `day` column (UTC date), which is the partition key. It is decided once, when the call closes, by the closer: the UTC day of the call's corrected start.
  - If that day is implausible (later than tomorrow) or already complete, the day of the close is used. The times of the call are stored unchanged, and `collector_storage_redirected_total` counts it.
  - The late index of 002 keeps the day next to the call UUID, so a late addition carries the same day as its call.
  - A day is **complete** at `day end + timeouts.max_duration + timeouts.close_grace + assembly.late_window + 1 h`. The hour covers batches waiting in the write queue.
  - If a record waited in the queue so long that its day was archived or dropped meanwhile, the writer stores it under the current day and counts it.
- **Rationale**: Partitioning by the timestamp itself would leave no place for calls with impossible times. The explicit column makes the rule visible, testable and equal in both engines.
- **Consequence for 004**: a search by start time also has to look at redirected calls. The writer records the smallest and largest start time of each day in `storage_days`, so a reader selects days by that range and not by the date alone.
- **Alternatives considered**: Partition by close time (days complete at midnight, but almost every search is by start time and would read two days). A default partition (blocks concurrent detach and grows without limit).

## R-03. PostgreSQL layout (FR-001, FR-002, FR-004, FR-009 to FR-011)

- **Decision**:
  - Schema `calls` (call data, partitioned by `LIST (day)`): `call`, `call_detail`, `call_addition`, `minute_aggregate`, `non_invite_aggregate`, `non_invite_tx`. Schema `ops` (operational): `schema_version`, `storage_day`, `storage_job`; later features add their tables there.
  - Primary keys start with `day`, as partitioned tables require: `(day, call_uuid)`, `(day, addition_uuid)`, `(day, row_id)`.
  - `call_detail.block` uses `STORAGE EXTERNAL`: out of line, never compressed again.
  - Partitions are created as plain tables and attached, which does not block writers.
  - Insert-triggered autovacuum is off per partition (`autovacuum_vacuum_insert_threshold = -1`); ANALYZE stays on. A complete day gets one `VACUUM (FREEZE, ANALYZE)`.
  - Only the B-tree indexes listed in [data-model.md](./data-model.md#indexes). Columns that are absent until 006 to 008 have partial indexes (`WHERE … IS NOT NULL`), which cost nothing while empty.
- **Rationale**: Native partitions and COPY need no extension (constitution). LIST by day gives exact pruning.
- **Alternatives considered**: BRIN on time (small, but too coarse for the 500 ms search budget with sorted pages). A GIN index on all addresses of a call (large, slow to write; deep search in 004 covers it).

## R-04. Idempotent batches in PostgreSQL (FR-006, FR-027, SC-008)

- **Decision**: One transaction per batch, with one `COPY` per table. If it ends with a unique violation, some records were already stored: the batch is rolled back and written again in one transaction with multi-row `INSERT … ON CONFLICT DO NOTHING`. The queue already repeats a batch whose result it does not know, so nothing else is needed.
- **Rationale**: The normal path is one COPY without extra work. The slow path runs only after a lost confirmation. The plan draft proposed a staging table; plain inserts do the same for 500 records without the right to create temporary tables.
- **Alternatives considered**: Always `INSERT … ON CONFLICT` (more CPU on every batch). A ledger of batch IDs (batches change between attempts, because the queue may add or drop records).

## R-05. Commit durability and the sink contract (FR-008)

- **Decision**: `storage.postgres.async_commit` (default true) sets `synchronous_commit = off` for the writer's transactions. The call sink contract changes from "returns only after the batch is durable" to "returns only after the batch is committed". The documented window is three times the server's `wal_writer_delay`, 600 ms with its default.
- **Rationale**: This was a contradiction between 002's contract and FR-008. With asynchronous commit, a crash of the collector or of a database session loses nothing that was confirmed; only a crash of the database server or its host can lose the window, and the data stays consistent.
- **Alternatives considered**: Synchronous by default (a disk flush per batch; small hosts with slow disks pay for a risk most operators accept, and it can be turned on).

## R-06. Single writer (FR-034)

- **Decision**: The writer uses one dedicated connection that holds a session advisory lock. Batches are written on that same connection, so losing the lock and losing the ability to write are the same event. A second collector gets AZ-1204 and exits. In standalone mode, a lock file in the data directory does the same.
- **Consequence**: a connection pooler in transaction mode is not supported for the writer; the documentation says so.
- **Alternatives considered**: A lease row with a heartbeat (updates, clocks, and a window where two writers believe they own it).

## R-07. Roles and credentials (FR-007, FR-022, FR-032, FR-037)

- **Decision**: Three roles with separate credentials, each from an environment variable or a file:

  | Role | Can | Used by |
  |---|---|---|
  | writer | INSERT into `calls`, read `ops.storage_day`, INSERT and UPDATE the operational tables that need it | the write queue |
  | reader | SELECT | reads (004, 005) |
  | maintenance | owns the schemas | migrations, days, archive reads, rehydration, restore |

  - On `ops.storage_day` the writer may read every column and update only `min_start` and `max_start`. It cannot add a day or change the state of a day: a writer that could mark a day as archived could make maintenance drop it.
  - Checked against PostgreSQL 17: INSERT alone is enough for COPY and for `ON CONFLICT DO NOTHING` without a conflict target; naming the target would need SELECT, so R-04 never names it. The stored size can be read without rights on the tables.
  - The maintenance credential comes from the configuration, or from `--maintenance-dsn-file` of the commands that need it (`storage check`, `maintain`, `rehydrate`, `backup`, `restore`). When it is kept out of the service, the option is the only place that names it, and the service cannot read that file.
  - Migrations grant rights to the configured role names. Creating the roles is a documented SQL script, run by the installer in 011.
  - Tables are created by class (`call data`, `operational`, `append-only`), and the class decides the grants. The role test reads every table from the catalog and tries what its class forbids, so a table added by a later feature is covered without a new test.
  - A TCP host that is not a loopback address needs `sslmode=verify-full`, unless `storage.postgres.allow_insecure_tls` is true.
- **Rationale**: Principle IV names exactly these roles. An insert-only role cannot drop or create days.
- **Alternatives considered**: One role (a taken-over collector could erase history). `SECURITY DEFINER` functions for maintenance (the writer could then call them).

## R-08. Migrations (FR-022)

- **Decision**: Numbered SQL files embedded per engine (`migrations/0001_*.sql`). Each runs in its own transaction, together with its row in `schema_version`, under an advisory lock. Changes to partitioned tables are made on the parent.
  - The service migrates at start when it has the maintenance credential. Otherwise it stops with AZ-1203 while any is pending.
  - A schema newer than the binary stops it with AZ-1202 and changes nothing.
  - SQLite: each file stores its version in `user_version`. Day files are migrated when they are opened; a migration of a day file may only add tables or columns, so it is instant.
- **Rationale**: About 150 lines of code; a migration library would bring drivers for engines we do not use.
- **Alternatives considered**: `golang-migrate`, `goose` (dependencies without a need).

## R-09. Maintenance (FR-010, FR-014, FR-015, FR-030, FR-037)

- **Decision**: One function, `maintain.Run`, does in order: migrate, prepare the coming days (7), drop expired days, drop expired rehydrated days, freeze complete days, archive complete days.
  - In the service: at start (before listeners open: migrate, prepare, drop), every 10 minutes for prepare and drop when there is something due, and at `storage.maintenance.at` (03:30, local time) for freeze and archive. A reload that shortens a retention triggers drops at once.
  - Without the maintenance credential in the service: `aztarn storage maintain --maintenance-dsn-file F`, one run, for a timer that runs as another user. The service then only watches `storage_day` and records AZ-1216 when the work is overdue.
  - Dropping: `DETACH PARTITION … CONCURRENTLY`, then `DROP TABLE`, with a lock timeout of 2 s and retries, so a long read never blocks writes. An interrupted detach is finalized by the next run.
  - A day is dropped by retention only when it has expired **and** is complete (R-02). With a retention of 1 day, a day expires at its end plus 24 h and is complete about an hour later, because a call may last 24 h. Early dropping never touches a day that is not complete either.
  - With SQLite the service always does this work itself; `aztarn storage maintain` runs only while the service is stopped, and otherwise ends with exit code 10.
  - Every step can be repeated: the state of a day in `storage_day` changes only after the step succeeded. One exception: a drop first marks a `prepared` day as `frozen`, so that the writer sends waiting records to the current day while the tables disappear, also when a long read makes the drop take several runs.
  - Two runs exclude each other with a session lock; the start of the service migrates and prepares without it and leaves the drops to the other run.
- **Alternatives considered**: `pg_cron`, `pg_partman` (extensions). Dropping without detach (needs a lock that stops writes).

## R-10. Free space (FR-012, FR-020, FR-035, SC-009)

- **Decision**: Two limits, and PostgreSQL needs at least one of them (the configuration check fails otherwise):
  - `storage.disk.path`: a path on the database volume that the collector can see; free space must stay above `storage.disk.min_free_pct` (10);
  - `storage.disk.max_bytes`: a maximum for the stored data, from the sum of `pg_total_relation_size` over our partitions, for a database elsewhere.

  SQLite uses its data directory by default. Free space is measured every 10 s and stored size every 60 s. Below the limit, `Write` returns `ErrPaused`; writing resumes at the threshold plus one percentage point, or 1 % below the maximum size.
  - The write queue treats `ErrPaused` as a pause, not as a sink failure: it reports AZ-1210 and not AZ-1160.
  - With early dropping on, the maintainer first drops the oldest day, detail before rows, down to `storage.disk.early_drop_min_days` (3).
  - Early dropping takes detail, rows and full non-INVITE transactions, not the counts per minute: they are small, and dropping months of them would free nothing. The minimum counts the newest days that are stored. It continues until writes can resume, one day and type at a time, with a measurement after each.
  - A measurement that fails keeps the last value for 5 minutes. When no configured limit can be measured, writes pause with the reason `not_measured`, because nothing would protect the disk. A database that does not answer is not such a case: it takes no writes either.
  - A paused queue tries again every 5 s, and the stored size is read every 10 s while writes are paused, so writes resume within a minute (SC-009). A stop does not wait for a pause to end.
- **Rationale**: The database cannot report the free space of its volume without a superuser or an extension. Asking the operator for one value is honest; guessing would leave the disk without protection. The installer (011) fills it in.
- **Numbers**: at 50 calls/s and 8 KB, data grows by 0.4 MB/s, so 10 s is far below the 1 % that SC-009 allows on any real volume.
- **Alternatives considered**: A default maximum size (either stops too early on large disks or too late on small ones).

## R-11. Detail compression and dictionaries (FR-003)

- **Decision**:
  - Package `internal/calldetail` owns encoding and decoding of detail blocks, for the closer and for every reader. The closer stops using zstd directly.
  - Dictionaries are files embedded in the binary, named by number (`dict/0001.zdict`); `detail_dict_id` is that number and 0 stays "no dictionary". A dictionary is never changed or removed; a better one gets the next number.
  - `tools/dicttrain` builds one with `github.com/klauspost/compress/dict`, only from `internal/synth` traffic, 64 KiB, from a fixed seed. A test checks that no golden or captured text is in it.
  - Decoding is limited: 64 MiB output, and an unknown dictionary or schema gives "unreadable" with the version (AZ-1220).
- **Rationale**: Most calls are short, and a short text compresses poorly without a dictionary. The library is already a dependency.
- **Measured** (`go run ./tools/dicttrain -measure`, 600 synthetic calls that were not used for training): a typical detail block has 3,304 bytes uncompressed (median), 917 without the dictionary and 512 with it, 44 % less; on average 941 and 536 bytes. Dictionary 1 has 49 KB, from 1,200 synthetic calls. It is used whatever it saves, because FR-003 and the constitution require it. Synthetic calls have few headers, so real traffic compresses differently: a later dictionary can add header variety to `internal/synth` and take the next number.
- **Dictionary IDs in the frames**: zstd reserves low numbers for public dictionaries, so dictionary *n* carries the ID 32768 + *n* inside its frames; the stored `dict_id` is *n*.
- **Alternatives considered**: Training on each installation (blocks would be unreadable elsewhere, and the dictionary would contain customer data).

## R-12. Summary fields (FR-002)

- **Decision**: The closer fills the fields that 002 data can answer and leaves the others absent. New in 003: start, answer and end time, setup time, duration, who ended the call, source and destination address and port, User-Agents, codecs, per-direction packets, bytes, loss and jitter.
  - **Setup time** is from the INVITE to the first 180, 183 or 200; absent when none arrived.
  - **Source and destination** are the sender of the first observed INVITE hop and the receiver of the last hop on its path.
  - **Totals per direction** come from the node that saw the most packets of that direction, never the sum of nodes, which would count the same packet twice.
  - **Numbers**: the raw user part, plus a digits form (separators and a leading `+` removed) when it is a number, and its reverse for suffix search. 006 replaces the digits form with its normalization rules for new calls.
  - Trunk, MOS, findings (006), correlation group (007) and tenant (008) are nullable columns from the start, so those features need no rewrite of old days.
- **Rationale**: A column that arrives later would be missing in all history; a nullable column costs one bit.
- **Links found after the close** (007) and re-evaluations (006) are stored by those features in their own tables: rows are never updated.

## R-13. SQLite layout (FR-016, FR-027)

- **Decision**: Under `storage.sqlite.dir`: `ops.db` plus one file per day and family: `calls-YYYY-MM-DD.db`, `details-…`, `aggregates-…`, `noninvite-…`, `noninvitetx-…`. Late additions are in the details file. WAL mode, `synchronous=FULL`, one writer.
  - **Batch journal.** SQLite in WAL mode is atomic per file, but not across attached files if the host stops during the commit. The batch is therefore first stored in `ops.db`, in one transaction and as one row per 16 MiB, then applied to the day files with `ON CONFLICT DO NOTHING`, up to four files at the same time and those of calls after all the others, then the journal is emptied. At start, before the next batch and before a drop, what is still there is applied again.
  - `synchronous=FULL` syncs every commit. With `NORMAL`, a power failure could keep the emptied journal and lose a part of a day file.
  - A day file is created with its first record: a day without a file holds nothing.
  - Files are opened on demand, at most 16 at once, and closed after 5 minutes without use, so a drop can delete them.
- **Rationale**: Retention per data type means separate files, and a batch touches several of them. The journal gives "completely or not at all" with the idempotent keys that exist anyway. It writes each batch twice, which is acceptable at the size standalone mode is for.
- **Alternatives considered**: Rollback-journal mode, whose multi-file commit is atomic (FR-016 and the constitution require WAL, and readers would block the writer). One file per day for everything (detail could not expire before rows).

## R-14. Full non-INVITE transactions (FR-026)

- **Decision**: With `non_invite.store_full: true`, a tracker in each shard groups a request and its responses by top Via branch, CSeq and node, and emits a `NonInviteTx` record at the final response or after 32 s. At most 10,000 open transactions per shard. After `storage.non_invite_tx.max_per_day` (1,000,000), transactions are only counted. The aggregates count every message as before, stored or not.
  - An agent sends non-INVITE requests as counts and not as messages (001). Full transactions therefore exist only for HEP sources; the documentation and the catalog text of the key say so.
  - The Call-ID is part of the key too: old clients send no Via branch. At most 32 messages and 64 KiB are kept of one transaction and 32 MiB per shard; the other messages are only counted in it. The daily count starts again when the collector restarts.
- **Alternatives considered**: One row per message (the reader would have to pair them).

## R-15. Reads (FR-028, FR-029)

- **Decision**: `ReadCall(ref)` takes the call UUID and, when known, its day. Without the day it looks in the primary key of each stored day, at most one probe per day. Lists are ordered by `(start, uuid)` with that pair as the cursor and at most 1,000 rows. Every read has a server-side timeout (`storage.read_timeout`, 5 s). PostgreSQL reads use a pool of 4 connections.
- The result state is `found`, `detail_expired`, `detail_unreadable`, `detail_too_large` or `not_found`, plus `rehydrated` and `archived`. A block over 16 MiB is not stored: its detail row is written with an absent block, so a reader can tell this case from an expired day.
- 003 adds no search language and no HTTP endpoint (004). For verification and support it adds `aztarn storage call UUID [--json]`, limited to root and the service user.

## R-16. Archive files (FR-017, FR-018)

- **Decision**: Parquet through `github.com/parquet-go/parquet-go` (Apache-2.0).
  - Layout: `<prefix>/v1/<type>/day=YYYY-MM-DD/part-0000.parquet` and `<prefix>/v1/manifest/day=YYYY-MM-DD.json`, written last.
  - **Detail** is archived as the plain, uncompressed `CallDetail` Protobuf in a binary column, compressed by Parquet's own zstd. An archive must be readable without our dictionaries years later, and compressing many calls together is also smaller. Rehydration compresses with the current dictionary.
  - The manifest holds, per table: rows, files with size and SHA-256, a content checksum (SHA-256 over the rows in key order in a canonical encoding), and the schema version. SC-005 compares the content checksum, which does not depend on compression.
  - Row groups of at most 64 MiB, files of at most 1 GiB, so memory stays bounded.
  - No page statistics for text and messages: the library writes the smallest and largest value of a page four times in its header, in full, which doubled a file of large messages.
  - The write credentials cannot read the manifest that is already there. The entry of each uploaded type is therefore kept in `storage_day.archive_entry`, and a type that is uploaded later is added to the others.
  - A day is read twice where the files are not in key order: once for the file, once for the content checksum. The number of rows of both and of the frozen day must be equal.
- **Measured**: a program using this library is 10.0 MiB larger (3.9 to 13.9 MiB, stripped, linux/amd64). It is accepted: writing and reading Parquet correctly for other engines is not something to reimplement.
- **Alternatives considered**: `apache/arrow-go` (larger, more dependencies). Archiving the stored blocks as they are (external engines could not read them). Our own Parquet writer (about 1,000 lines plus a reader, and interoperability at our own risk).

## R-17. S3 client (FR-018, FR-019, FR-020)

- **Decision**: A small client in `internal/storage/s3` on the standard library: PUT, multipart create, upload, complete and abort, GET, with Signature Version 4.
  - Each part is hashed before it is sent and the hash is part of the signature (`x-amz-content-sha256`), so the service rejects a changed part. The `x-amz-checksum-sha256` answer is compared when the service sends it. A day is confirmed when every upload answered success and the manifest was stored; nothing has to be listed or read.
  - Parts of 16 MiB in memory, at most 2 at once, or a bounded spool directory when configured. Retries with backoff, 5 per part.
  - Rights needed: `s3:PutObject`. Aborting uses `s3:AbortMultipartUpload` when allowed; the documentation gives a lifecycle rule that removes unfinished uploads otherwise.
  - Tests: the published signature test vectors, and an in-process server in `internal/testkit/s3` that checks signatures, enforces write-only credentials and injects failures. The suite also runs against a real server when `AZTARN_TEST_S3_ENDPOINT` is set.
- **Rationale**: Six operations. `minio-go` adds 2.7 MiB and 17 more modules, of which we already have a few; the AWS SDK more.
- **Alternatives considered**: `minio-go` (complete and well tested, but most of it unused); the AWS SDK.

## R-18. Rehydration (FR-020, FR-033)

- **Decision**: `aztarn storage rehydrate DAY [--types …] [--ttl D]` runs in its own process, so its memory and time are not the collector's. It reads the manifest with the read credentials, checks free space for the size it states, downloads and verifies every file, loads the rows into standalone tables, and attaches them only after all checks passed.
  - A rehydrated day replaces an expired one. If rows of that day are still stored, only the missing types are loaded.
  - The files come from outside. Before the library reads a page, its header is checked, because the library takes the memory that a header claims. After loading, the rows are read back from the storage and their content checksum is compared with the manifest, and with the one that was kept when the day was uploaded here.
  - Space: a type that was stored here needs the size it had; otherwise 6 times its files (details and transactions 1.5 times, they stay compressed), plus the largest file for the download.
  - With SQLite it works beside the running service: it writes new day files under a temporary name, renames them after every check, and registers the day in `ops.db` in one short transaction. It does not need the lock of the writer, because it never touches a file that the service writes.
  - `storage_day` marks it as `rehydrated` with its expiry; maintenance drops it like any other day and never archives it again.
- **Alternatives considered**: Inside the collector (a day of 2.4 million calls would compete with ingest on 2 CPUs).

## R-19. Backup and restore (FR-023, SC-010)

- **Decision**: Built into the binary, as proposed in the plan draft.
  - One file: a tar stream compressed with zstd, with `manifest.json` last (versions, schema, parts with rows and SHA-256). Contents: the configuration file, the state directory, the operational tables, and with `--with-calls` the call data.
  - **PostgreSQL**: `COPY … TO STDOUT` in text format inside one read-only `REPEATABLE READ` transaction, so everything is from the same moment. **SQLite**: also one moment for all files. The backup takes the write lock of `ops.db`, where every batch begins and ends. With that lock it opens a read transaction on every file that can still change, and releases the lock (milliseconds). A batch that was interrupted between two files is in the journal of `ops.db`, travels with it, and is finished when the restored storage opens. Each file is then streamed page by page (`sqlite_dbpage`) inside its transaction, without a temporary copy. Complete days do not change and are copied one after another. The backup holds the maintenance lock (`maintenance.lock` in the data directory, `pg_advisory_lock` in PostgreSQL), so no day is dropped meanwhile. Without call data, `ops.db` is copied with `VACUUM INTO` and its journal emptied, because old pages of the file can hold parts of calls.
  - **Encryption**: optional, with `filippo.io/age` (BSD-3-Clause; adds 0.3 MiB and `golang.org/x/crypto`). A passphrase from a file or a prompt, or a post-quantum public key (`age1pq…`; `age` deprecated the older kind, and backups can be kept for years), so the host that makes the backup cannot read it.
  - **Restore** reads the whole file once and verifies it before it changes anything, needs a stopped collector (the writer lock), creates the schema at the backup's version, loads, and then migrates. Entries are read a second time while they load and compared again. SQLite files are written beside the stored ones and moved in at the end. PostgreSQL loads each table of a day in its own transaction, because one transaction would need more locks than a server allows by default; the operational tables with the schema version come last, so no collector starts on a partial restore, and the restore can be repeated.
  - **Configuration**: the file of the host decides where the backup goes and stays; the one of the backup is written beside it (`.from-backup`) when it differs. Without a file on the host, the one of the backup is used and written.
  - **History**: both commands are recorded in `storage_job`. They do not count as maintenance in the status, so a nightly backup does not hide that maintenance stopped.
  - Files a backup refers to but does not contain, such as `hep.*.key_file`, credential files and TLS keys outside the state directory, are listed in the output. `--with-secrets` includes them.
- **Rationale**: `pg_dump` must match the server version and would have to exist in every image and package.
- **Alternatives considered**: Wrapping `pg_dump` (the draft's other option). Our own encryption format (never).

## R-20. Audit from several processes (FR-033)

- **Decision**: Rehydrate and restore run outside the collector and need its audit files. `admin.FileSink` takes an exclusive file lock for each append and reads the last line again when the file has changed, so the hash chain stays one chain. New actions: `storage_rehydrate`, `storage_restore`; `config_reload` names the retentions that changed. After a restore, the chain continues from the restored files, starting with the restore record. With `--replace` the record also goes to the audit files that are replaced, which are kept as `audit-replaced-TIME`.
- **Alternatives considered**: Sending the record through the admin socket (a restore happens while the collector is stopped).

## R-21. Start and stop (FR-036)

- **Decision**: The order at start is: configuration, state directory, storage (connect, lock, version, migrate, prepare days, one test of each role's rights), then listeners. Any failure ends with exit code 1 and AZ-1201 to AZ-1206. The unit file uses `Restart=on-failure`, `RestartSec=5` and `StartLimitIntervalSec=0`, so attempts are not limited; the page `installation/collector-configuration.md` is updated, because its present unit stops after five quick failures.
  - `--check-config` does not connect. `aztarn storage check` does: it tests each role and prints what is missing.

## R-22. Standalone mode (FR-016)

- **Decision**: `aztarn standalone run` is the collector with other defaults: `storage.backend: sqlite`, configuration in `/etc/aztarn/standalone.yaml`, and shorter retentions (rows and detail 7 days, minute aggregates 90 days). It reads the same keys and the same `AZTARN_COLLECTOR_` variables. `aztarn collector status` and the other admin commands work with it. The `aztarn storage` commands take `--standalone` for its defaults and file; without `--config` they use that file by themselves when it is the only one on the host. With SQLite the service always does its own maintenance.
- **Alternatives considered**: A separate program or configuration format (two things to document for the same service).

## R-23. Tests, benchmarks and what this machine can prove (SC-001 to SC-010)

- **Decision**:
  - The `storage` suite runs one set of contract tests over both backends. PostgreSQL comes from the harness of 012 (a DSN, local binaries or a container).
  - Crash tests kill a child process at named points. Clock tests use the fake clock. Fuzz targets: detail block, archive manifest, Parquet input to rehydration, backup header.
  - Benchmark profiles: `storage-size` (bytes per call), `storage-open` (p95), `storage-retention` (drop time), `storage-outage` (5 minutes without the database), and `collector-sustain` with `BENCH_SINK=postgres`.
- **Budgets**: SC-001, SC-003, SC-004 and SC-008 get entries in `bench/budgets.yaml`, measured by their profiles, so a regression fails the benchmark.
- **Estimate for SC-004** (50 calls per second, 8 KB per call): 0.4 MB/s of data and 0.4 MB/s of write-ahead log. Index pages come on top: numbers and addresses arrive in random order, and PostgreSQL writes each touched page whole after a checkpoint, once in the log and once in the table. Late in a full day that is about 12,000 pages per index and eight indexes, or about 770 MB twice per checkpoint. The estimate is therefore at most 6 MB/s with the default `checkpoint_timeout` of 5 minutes and 2 MB/s with 30 minutes, which the tuning page recommends. The budget is 6 MB/s; T032 measured 1.13 MB/s with 100,000 calls already in the day; the estimate for a full day of 2.4 million is not measured yet.
- **Data set size**: 30 days at 2.4 million calls per day is 72 million calls, about 500 GB at 8 KB. The development machine had 7 GB of free disk at T032 and measured 331,395 calls in 30 days, 150,000 of them in the fullest day; `AZTARN_BENCH_STORAGE_CALLS` sets that size. Opening a call reads by primary key in one day, so its cost depends on the size of a day and on the cache, not on the number of days. The full data set is left for the reference hardware and stays reported as not done until then.
- **State of this machine**: the storage suite uses the pinned PostgreSQL image through Docker, from Windows and from WSL. Without Docker it needs local binaries; [quickstart.md](./quickstart.md#prerequisites) has the commands.

## R-24. Dependencies and licenses (Principle XII)

| Module | License | Why |
|---|---|---|
| `github.com/jackc/pgx/v5` | MIT | already present (tests), now in the product |
| `modernc.org/sqlite` | BSD-3-Clause | already present (tests), now in the product |
| `github.com/klauspost/compress` | BSD-3-Clause, Apache-2.0, MIT | already present |
| `github.com/parquet-go/parquet-go` | Apache-2.0 | new; brings `parquet-go/bitpack` (Apache-2.0), `parquet-go/jsonlite` (MIT), `pierrec/lz4` (BSD-3-Clause, BSD-2-Clause), `andybalholm/brotli` (MIT), `twpayne/go-geom` (BSD-2-Clause) |
| `filippo.io/age` | BSD-3-Clause | new; brings `filippo.io/hpke` and `golang.org/x/crypto` (BSD-3-Clause) |

All are on the constitution's accepted list and pure Go. `tools/check/licenses.yaml` gets the exact expressions when the modules are added.
