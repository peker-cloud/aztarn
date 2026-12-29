# Feature Specification: Storage, Retention and Archive

**Feature Branch**: `003-storage-retention-archive`
**Created**: 2026-12-19 (revised 2026-12-22)
**Status**: Draft
**Input**: Persist closed calls cheaply and searchably: one row per call plus one compressed detail block, daily partitions, insert-only batched writes, retention by dropping partitions, minimal disk I/O, a standalone mode with SQLite, and an optional archive to S3-compatible storage.

## Context

Storage follows Constitution Principle V (Write Once, Read Cheap) and Principle III (Bounded Everything). PostgreSQL is the only server database (Principle XI). The storage layer sits behind an interface so that a future backend can be added only if a measured deployment needs it.

The collector (002) already assembles calls, closes them once and hands them over in batches through its call sink. Until this feature exists, closed calls are kept only in memory. This feature makes them durable, bounds the disk they use and lets later features read them.

Related specifications: 002 (produces rows, detail blocks, late additions and aggregates), 004 (reads them), 006 (metrics, findings and quality aggregates), 007 (leg links), 008 (users, roles and audit), 009 (alert rules evaluate the events and metrics of this feature), 010 (captures and exports), 011 (installation, scheduled backups), 013 (preserved cases).

## Clarifications

### Session 2026-12-22

- Q: Do enrolled nodes, enrollment tokens and the collector's audit records move into the database, or stay in the collector's state directory? → A: They stay in the state directory. Enrolling and revoking agents does not depend on the database, and nothing has to be migrated. Backups include that directory.
- Q: When the disk is almost full, should Aztarn stop saving new calls, or delete the oldest stored days early to make room? → A: Stop saving and report it by default. A setting, off by default, allows dropping the oldest days early instead, always keeping a minimum number of days.
- Q: If the database is down when the collector starts, should the collector start anyway and wait for it, or refuse to start? → A: Refuse to start until the database is available; the service manager keeps retrying. A database that becomes unreachable later does not stop a running collector.
- Q: When the S3 archive is on, should old days be kept locally until their upload is confirmed, even if their retention has already ended? → A: Yes by default once the archive is enabled; it can be turned off.
- Q: Should the running collector also hold the database credentials that can create and delete whole days, or should a separate scheduled command do that work? → A: The collector holds both by default and uses the maintenance one only for those jobs. Optionally the maintenance credential is left out and a separate scheduled command does the work.
- Q: Should Aztarn encrypt backup files itself? → A: Not by default. Encryption is optional, and the command warns about the secrets inside an unencrypted backup.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - History is kept cheaply and opens instantly (Priority: P1)

An operator opens a call from last week. The call flow, RTP counters and RTCP reports appear immediately, exactly as they looked live. Disk usage grows by a few kilobytes per call, and the database host's disk is mostly idle.

**Why this priority**: History is half of the product's value; cheap storage is what allows long retention on small hosts.

**Independent Test**: Persist 1 million synthetic calls through the collector's sink, read them back through the storage interface, and measure bytes per call, write I/O per call and the p95 time to open a random call.

**Acceptance Scenarios**:

1. **Given** a stored call, **When** it is opened, **Then** one row and one detail block are read, plus its late additions if it has any, and the result holds the same messages, order, times, corrections, counters and reports as the live version at close.
2. **Given** calls are closing continuously, **When** they are written, **Then** writes happen in batches at the configured interval, and no stored row is ever updated in place.
3. **Given** a batch whose result was lost (connection cut during the write), **When** the collector writes it again, **Then** every call, addition and aggregate of the batch is stored exactly once.
4. **Given** a message that arrived after its call was written, **When** the call is opened, **Then** the message appears in its place and is marked as a late addition, and the stored row and block are unchanged.
5. **Given** the database is unreachable, **When** calls keep closing, **Then** they wait in the collector's bounded write queue, live monitoring continues, and they are written when the database returns.

---

### User Story 2 - Retention is configurable per data type and costs nothing to apply (Priority: P1)

An operator sets call rows to 30 days, detail blocks to 15 days, per-minute aggregates to 13 months and non-INVITE aggregates to 7 days. Each night, expired days disappear without slowing the system.

**Why this priority**: Operators must control disk usage precisely, and retention must not cause I/O storms.

**Independent Test**: Configure short retentions, advance the clock, and verify expired days are dropped, no row-level deletes occur, and unexpired data is intact.

**Acceptance Scenarios**:

1. **Given** retention settings per data type, **When** a day expires, **Then** that day of that data type is dropped as a whole.
2. **Given** a call whose detail block has expired but whose row has not, **When** it is opened, **Then** the summary is returned with an explicit "detail expired" state, and whether the archive holds that day.
3. **Given** the next days, **When** midnight approaches, **Then** the storage for them already exists.
4. **Given** the collector was stopped for several days, **When** it starts, **Then** it prepares the coming days before it writes, and applies the retention that is due.
5. **Given** a configuration where detail blocks are kept longer than call rows, **When** it is checked, **Then** it is refused with an explanation, because a detail block cannot be found without its row.

---

### User Story 3 - The disk never fills (Priority: P1)

Traffic doubles and the database volume approaches its limit. The system stops writing call data before the volume is full, says so, and keeps showing live calls. The operator frees space or shortens a retention, and writing resumes by itself.

**Why this priority**: A full volume can stop the database and everything else on a small host.

**Independent Test**: Run with a small volume, fill it to the threshold, and verify that writes pause, the condition is reported, the live view continues and writes resume after space is freed.

**Acceptance Scenarios**:

1. **Given** free space falls below the threshold, **When** a batch is due, **Then** it is not written, readiness reports the storage condition, and an event with the measured value and the threshold is recorded.
2. **Given** writes are paused, **When** a retention is shortened and reloaded, **Then** the days that are now expired are dropped at once and writes resume without a restart.
3. **Given** writes stay paused until the write queue is full, **When** more calls close, **Then** the oldest queued records are dropped and counted, as 002 defines.
4. **Given** early dropping is enabled, **When** free space falls below the threshold, **Then** the oldest days are dropped until space is above it, never below the minimum number of days, and each drop is recorded.

---

### User Story 4 - Run everything on one small server without PostgreSQL (Priority: P2)

An operator runs `aztarn standalone` on a lab server. It receives calls like the collector, stores them locally with SQLite, one file per day, with short retention, and offers the same features.

**Why this priority**: Enables local use and labs without extra services.

**Independent Test**: Run the standalone mode with golden captures; verify that stored calls, reads and retention behave the same as with PostgreSQL.

**Acceptance Scenarios**:

1. **Given** standalone mode, **When** calls close, **Then** they are written to the file of the day they belong to, in batched transactions.
2. **Given** a day expires, **When** retention runs, **Then** that day's file is deleted.
3. **Given** the process is killed during a write, **When** it starts again, **Then** the files open without manual repair and hold no partial batch.

---

### User Story 5 - Optionally keep history in S3 (Priority: P2)

An operator enables the archive, chooses which data types go to the bucket, and provides write-only credentials. Every night the most recent complete day is exported as Parquet files. Months later, the operator can query an archived day with an external engine or rehydrate it into Aztarn to browse it.

**Why this priority**: Long-term, low-cost history and ransomware-resistant copies, without keeping large databases online.

**Independent Test**: Enable the archive against a local S3-compatible server; verify daily exports, file layout, integrity checksums, and rehydration of one day.

**Acceptance Scenarios**:

1. **Given** the archive is disabled (the default), **When** days pass, **Then** nothing is uploaded and no archive credentials are required.
2. **Given** the archive is enabled with selected data types, **When** the daily job runs, **Then** each selected data type of every complete day not yet archived is uploaded as Parquet with a manifest and checksums, streaming without temporary files unless a bounded spool is configured.
3. **Given** credentials that only allow writing objects, **When** the job runs, **Then** it succeeds; the system never needs delete permission on the bucket.
4. **Given** an archived day and credentials that allow reading it, **When** an administrator requests rehydration, **Then** that day becomes readable in Aztarn, marked as rehydrated, until a configurable expiry.
5. **Given** an upload that fails or a file whose checksum does not match, **When** the job ends, **Then** the day is not marked as archived, the failure is reported, and the job tries it again.

---

### User Story 6 - Back up and restore (Priority: P2)

An operator schedules a nightly backup of configuration and operational data. After losing the host, the operator restores it on a new one and the system starts with the same settings and enrolled agents, and with the call data if it was included.

**Why this priority**: Without a tested restore, an upgrade or a hardware failure can cost the whole installation.

**Independent Test**: Back up a populated system while it is writing, restore it into an empty one, and compare contents.

**Acceptance Scenarios**:

1. **Given** a running system, **When** a backup is taken, **Then** it is consistent and neither ingest nor writes stop.
2. **Given** a backup from an older version, **When** it is restored with a newer version, **Then** the data is migrated and readable.
3. **Given** a restore onto a system that already holds data, **When** it is requested, **Then** it is refused unless the operator explicitly confirms the replacement.
4. **Given** no encryption key, **When** a backup is taken, **Then** it succeeds, only its owner can read it, and a warning names the secrets it contains.
5. **Given** an encrypted backup and a wrong key, **When** it is restored, **Then** it is refused and the target system is unchanged.

### Edge Cases

- Collector stops abnormally in the middle of a batch: the batch is stored completely or not at all; what was still in memory (calls in progress and the write queue) is lost, as 002 documents.
- Database host loses power: with asynchronous commit, batches confirmed within the documented window can be lost; stored data stays consistent.
- Calls that start one day and end the next belong to the day they started. Days are UTC days, so daylight saving changes have no effect.
- A call that started on a day that is already complete or whose storage no longer exists, or whose node reported an implausible time (far in the past or in the future): it is stored under the day it closed, with its times unchanged, and counted.
- Database migrations on upgrade with existing daily partitions, and an upgrade interrupted halfway.
- A binary older than the stored schema is started: it refuses to start and changes nothing.
- Two collectors are pointed at the same database by mistake: the second refuses to start.
- Archive upload failures: retried with backoff; with archive-before-drop, days that wait for the archive are kept and reported, and the free-space threshold still protects the disk.
- Very large detail blocks (calls with thousands of messages): capped and summarized per spec 002, and always readable.
- A detail block whose dictionary or schema version is unknown to the running version: reported as unreadable with its version, never shown partially or as empty.
- Database credentials expire or are revoked while running: handled as an unreachable database, with the reason reported.
- Host restart where the database takes longer to start than the collector: the collector stops with the reason and starts on a later attempt of the service manager, without operator action. Agents keep their bounded queues meanwhile; HEP sent in that time is lost.

## Requirements *(mandatory)*

### Functional Requirements

Numbers FR-001 to FR-024 are stable, because other specifications refer to them; later requirements continue the sequence inside their group.

**Model**

- **FR-001**: The storage layer MUST persist, per closed call: one searchable summary row and one compressed detail block containing all SIP observations exactly as captured, RTCP reports, RTP series, clock corrections and correlation hints.
- **FR-002**: The summary row MUST include at least: call ID (internal), Call-ID, start and end time, duration, setup time (PDD), answer time, final status and close reason, who hung up, from and to numbers (normalized and raw), their reversed forms for suffix search, source and destination IPs and ports, trunk, nodes involved, User-Agents, codecs, per-direction RTP totals, loss, jitter, MOS when available, release initiator and release cause, finding rule IDs with their highest severity (as evaluated by the profile active at close), tenant, and correlation group. A value that is unknown, or that belongs to a feature not yet available (trunk, MOS, findings, tenant, correlation group), MUST be stored as absent, never as zero or empty text.
- **FR-003**: Detail blocks MUST be compressed with zstd using a dictionary trained on SIP traffic; the dictionary version MUST be stored with each block so old blocks remain readable after dictionary updates. Dictionaries MUST be trained only on synthetic or anonymized traffic, because they are distributed with the product.
- **FR-004**: The storage layer MUST store per-minute aggregates (call outcomes from 002, quality aggregates from 006) and non-INVITE aggregates in their own tables. Corrections to a minute already written MUST be stored as additional rows and included when the minute is read.
- **FR-005**: Operational data (accounts, roles, tokens, sessions, saved searches, settings) MUST be kept separate from call data. This feature delivers that separate store with its access rules, migrations and backup; each later feature adds its own tables. Enrolled nodes, enrollment tokens, the internal certification authority and the collector's own audit records MUST stay in the collector's state directory (002), so that agents can enroll, connect and be revoked while the database is unreachable. Accounts, roles, tokens, sessions and the audit of users (004, 005, 008) are kept there as well, so that people can sign in, and every action leaves its record, while the database is unreachable. Alert rules, active alerts, silences and their history (009) are kept there too, so that an alert about the database can be sent.
- **FR-025**: Late additions (002) MUST be stored as separate records linked to their call, belong to the same day as the call for retention and archive, and be included whenever the call is read.
- **FR-026**: When storing non-INVITE transactions in full is enabled (002 FR-013, off by default), they MUST be stored with their own daily storage and retention, and with a configurable limit per day beyond which they are only counted.

**Writing**

- **FR-006**: Call data MUST be insert-only. Writes MUST be batched (configurable interval and size) using the database's bulk load path.
- **FR-007**: Database roles MUST be separated by function: the collector's role inserts call data and updates only operational tables; the web role is read-only on call data; a maintenance role, not used for ingest or for reading, owns the schema and is the only one that migrates, prepares and drops days. The audit table MUST NOT allow updates or deletes by any application role.
- **FR-008**: Asynchronous commit MUST be configurable for the collector's role (default on), with the crash-loss window documented. The window applies only to a failure of the database host, never to a restart of the collector.
- **FR-009**: Detail blocks MUST be stored in a separate table from summary rows, with storage settings that avoid recompressing already-compressed data.
- **FR-010**: Each data table MUST be partitioned by UTC day of the call's start. The system MUST create partitions in advance (configurable number of days, 7 by default) and MUST freeze each completed day once, at a configurable low-traffic hour. A day is complete when no call that started in it can still close or receive additions (the maximum call duration plus the late window of 002).
- **FR-011**: Indexes MUST be limited to what the search features require (time, numbers and reversed numbers, Call-ID, IPs, trunk, final status, tenant), defined per partition.
- **FR-012**: The system MUST stop writing call data before the disk fills, at a configurable free-space threshold (10 % by default), record an event with the measured value and the threshold, and resume automatically when space is available. When the database runs on another host and its free space cannot be measured, a configurable maximum size of the stored data MUST serve as the limit.
- **FR-035**: Stored days MUST NOT be dropped before their retention by default. An operator MAY enable early dropping: at the free-space threshold, the oldest day is dropped, detail blocks before summary rows, until space is above the threshold or only a configurable minimum of days remains (3 by default); writing then pauses as in FR-012. Each early drop MUST be recorded as an event with the data type, the day, the measured value and the threshold. Archive-before-drop (FR-015) also applies to early drops.
- **FR-027**: Writing the same batch again MUST NOT duplicate any record, and each batch MUST be stored completely or not at all.

**Reading**

- **FR-028**: The storage layer MUST let callers read a call by its internal ID with its detail and late additions, list summary rows within a time range with a limit and a cursor, and read aggregates within a time range. Every read MUST have a time limit and a maximum result size. The search language and the API belong to 004.
- **FR-029**: Reading a call MUST distinguish: found, summary only (detail expired), summary only (detail unreadable, with its version), summary only (detail not stored because it was over the size limit), and not found. Rehydrated calls MUST be marked as such.

**Retention**

- **FR-013**: Retention MUST be configurable per data type. Defaults: summary rows 30 days, detail blocks 15 days, per-minute aggregates 13 months, non-INVITE aggregates 7 days, non-INVITE transactions stored in full 3 days, audit log 12 months, rehydrated archive days 7 days. On-demand captures and exports (010) use the same mechanism when they exist. A detail retention longer than the row retention MUST be refused.
- **FR-014**: Retention MUST be applied by dropping whole partitions (or deleting whole SQLite files), never by row deletes. Each dropped day MUST be recorded in the log with its data type, day and size. A day MUST NOT be dropped by retention before it is complete (FR-010), even when its retention has ended.
- **FR-015**: Archive-before-drop MUST be on by default when the archive is enabled, and configurable. While it is on, a partition of a data type selected for the archive MUST NOT be dropped until its upload is confirmed, even after its retention. The status view MUST show the days kept for this reason. When it is off, a day dropped without a confirmed upload MUST be recorded as an event.

**Standalone**

- **FR-016**: Standalone mode MUST use SQLite in WAL mode with one database file per day per data family, batched transactions, and the same logical schema and features as PostgreSQL mode. It MUST accept the same agents and HEP sources as the collector and need no other service.

**Archive**

- **FR-017**: The archive MUST be optional and disabled by default, with configurable endpoint, bucket, prefix, region, credentials, data types, schedule, compression and object lifecycle hints.
- **FR-018**: The daily archive job MUST export each selected data type of each complete day (FR-010) as Parquet files with a manifest (row counts, checksums, schema version), streaming to the bucket in multipart uploads. The manifest MUST be written last, so its presence means that the day is whole.
- **FR-019**: The archive MUST work with write-only credentials and MUST NOT require delete or list permissions. Upload verification MUST rely on the checksums that the storage service confirms for each upload.
- **FR-020**: Administrators MUST be able to rehydrate an archived day into a temporary, read-only partition with an expiry, and query archived Parquet with external engines using the documented layout. Rehydration MUST use separate read credentials, provided only for that purpose, MUST verify the manifest's checksums before the day becomes readable, and MUST be refused when it would cross the free-space threshold.

**Interface and operations**

- **FR-021**: All storage access MUST go through a storage interface that isolates the database engine, so an alternative backend can be added later without changing callers.
- **FR-022**: Schema migrations MUST be numbered, forward-only, embedded in the binary, applied at startup with a lock, and safe on databases with existing partitions. By default the running service has the maintenance credential and opens a connection with it only while it migrates, prepares, freezes or drops days, or rehydrates.
- **FR-023**: `aztarn backup` MUST produce a consistent backup of configuration, the collector's state directory and operational data, and optionally call data, while the system runs; `aztarn restore` MUST restore it into an empty installation, or over existing data only after explicit confirmation. Backup files MUST be readable only by their owner. Encryption with a key or passphrase provided by the operator MUST be available and is off by default; without it, the command MUST warn that the file contains secrets and name their kinds (private key of the internal certification authority, credentials, call data when included). The key or passphrase MUST NOT be accepted as a command-line value, stored in the backup or logged. A damaged backup, or a wrong key, MUST be detected before anything is restored.
- **FR-024**: Storage metrics MUST be exposed: write batch size and latency, queue length, rows per second, bytes per call (rolling), partition count and sizes, free disk space, archive job results, and the age of the oldest complete day not yet archived.
- **FR-030**: Conditions that need attention (database unreachable, writes paused by the free-space threshold, storage for the coming days missing, retention or archive job failed) MUST be recorded as collector events with a stable code and shown in the status view; the first two MUST also make the collector not ready. Notifications belong to 009.
- **FR-031**: Every setting of this feature MUST follow the collector's configuration rules: one file, environment overrides, validation before start, and reload without restart for retention, thresholds and schedules. Database and archive credentials MUST come from the environment or from files readable only by the service, and MUST NOT appear in logs, status or the diagnostic bundle.
- **FR-032**: The connection to a database on another host MUST be encrypted and verify the server by default; an operator who disables this MUST do so explicitly.
- **FR-033**: Rehydration, restore and reloads that change a retention MUST leave a record in the collector's audit files. If the record cannot be written, the action MUST NOT take place.
- **FR-034**: Only one collector MUST write to a database at a time; a second one MUST refuse to start with an explanation.
- **FR-037**: An operator MUST be able to leave the maintenance credential out of the running service. A separate command, meant to be scheduled, then does all maintenance work (migrations, preparing, freezing and dropping days, archive jobs that depend on them). That command MUST receive the credential on its own, without the service's configuration naming it. In this setup the service MUST refuse to start while migrations are pending, and MUST record an event when the maintenance work is overdue: fewer than 2 days prepared, or an expired day still present after 48 hours that is not waiting for the archive (FR-015). Early dropping (FR-035) then happens only when the command runs.
- **FR-036**: The collector MUST refuse to start when its storage cannot be reached or used, before it accepts agents or HEP, with a stable error code, the reason and an exit status that lets the service manager retry. The delivered service definitions MUST keep retrying without a limit of attempts. When the storage becomes unreachable while running, the collector MUST keep running (User Story 1, scenario 5).

### Key Entities

- **Call summary row**: the searchable facts of one closed call; belongs to the day the call started.
- **Call detail block**: everything needed to show the call again; one per call, with its schema and dictionary version.
- **Late addition**: observations that arrived after the call was written; linked to one call.
- **Minute aggregate** and **Non-INVITE aggregate**: counts per minute, node and source; several rows may add up to one minute.
- **Non-INVITE transaction**: a request outside a call and its responses, stored only when enabled.
- **Partition**: one day of one data type; open, complete, frozen, archived or dropped.
- **Archive manifest**: what one archived day contains, with row counts, checksums and schema version.
- **Rehydrated day**: an archived day readable again until its expiry.
- **Dictionary version**: identifies the dictionary needed to read a detail block.
- **Backup**: a consistent copy of configuration, the collector's state directory and operational data, optionally with call data, with the version that produced it.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: The average stored size per call (row, indexes and detail) is documented from measurement on golden traffic and is at most 8 KB for a typical call (one INVITE dialog of up to 20 messages, seen by two nodes, with RTCP).
- **SC-002**: Opening a stored call takes under 200 ms at p95 with 30 days of data at 2.4 million calls per day.
- **SC-003**: Applying retention on a day with 2.4 million calls completes in under 5 seconds and generates no row-level delete activity.
- **SC-004**: At 50 calls closing per second, the database host's write throughput stays within the documented estimate and the collector's write queue stays below 10 % of capacity.
- **SC-005**: Archive export and rehydration of one day round-trip with identical row counts and checksums.
- **SC-006**: All functional tests pass identically with and without the database server (server and standalone modes).
- **SC-007**: Collector and database together on a host with 2 CPUs and 4 GB sustain 5,000 concurrent calls and 50 new calls per second for one hour without a drop (completes 002 SC-001).
- **SC-008**: After the database is unreachable for 5 minutes at 50 calls closing per second, every call closed in that time is stored exactly once.
- **SC-009**: When the volume reaches the free-space threshold, writes pause before free space falls more than 1 % of the volume below it, and resume within one minute after space is available.
- **SC-010**: An operator restores a backup on a new host by following the documented steps, and the restored content equals the original.

## Testing Requirements

- Contract tests for the storage interface run against PostgreSQL and SQLite.
- Golden captures: each call read back from storage equals its live version.
- Migration tests from every previous schema version with populated partitions, including an interrupted migration.
- Crash tests killing the collector mid-batch, and connection cuts between a write and its confirmation.
- Role tests: each role attempts what it must not be able to do; retention and migrations also run with the maintenance credential kept out of the service.
- Clock tests: midnight, calls that cross days, implausible times, several days stopped.
- Archive tests against a local S3-compatible server, including write-only credentials, upload failures and altered files.
- Backup and restore tests, including across versions, encrypted and unencrypted, damaged files and wrong keys.
- Benchmarks of bytes per call, write I/O per call and open-call latency.
- Fuzz targets for detail blocks, archive manifests and backup files, which are read from outside the process.

## Documentation Requirements

- Storage model explained for operators; sizing guide with measured numbers; retention and archive configuration; database roles and tuning recommendations for small hosts; the crash-loss window; backup and restore; querying archived Parquet with external tools; standalone mode; storage troubleshooting; in English and Spanish.

## Assumptions

- PostgreSQL 14 or newer is available locally (installed by the server compose file of 011) or externally, without extensions.
- Object storage is S3-compatible. Encryption at rest is provided by the volume, the database host or the bucket.
- One collector writes to one database (002: scale-out is deferred).
- Screens and API to browse stored calls come with 004 and 005. Until then, this feature is verified through the storage interface and the command line.
- Standalone mode receives calls from agents and HEP sources; to capture on the same host, the agent runs there as on any other node.
- The default retentions follow the example of User Story 2; the sizing guide helps operators to choose others.
- The archive is delivered last within this feature, as the implementation order allows.

## Out of Scope

- An alternative server database backend (deferred, Principle XI).
- Search language, deep search and API (004); quality metrics and findings (006); leg links (007); accounts, permissions and their tables (008); notifications (009).
- Storing RTP payload outside on-demand capture (010).
- Preservation of selected calls beyond their retention (013).
- Moving existing data between standalone and server modes.
- Deleting or changing individual stored calls.
