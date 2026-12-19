# Feature Specification: Storage, Retention and Archive

**Feature Branch**: `003-storage-retention-archive`
**Created**: 2026-12-19
**Status**: Draft
**Input**: Persist closed calls cheaply and searchably: one row per call plus one compressed detail block, daily partitions, insert-only batched writes, retention by dropping partitions, minimal disk I/O, a standalone mode with SQLite, and an optional archive to S3-compatible storage.

## Context

Storage follows Constitution Principle V (Write Once, Read Cheap) and Principle III (Bounded Everything). PostgreSQL is the only server database (Principle XI). The storage layer sits behind an interface so that a future backend can be added only if a measured deployment needs it.

Related specifications: 002 (produces rows and blocks), 004 (reads them), 006 (aggregates), 008 (users, roles and audit tables), 011 (installation, backups).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - History is kept cheaply and opens instantly (Priority: P1)

An operator opens a call from last week. The call flow, RTP counters and RTCP reports appear immediately, exactly as they looked live. Disk usage grows by a few kilobytes per call, and the database host's disk is mostly idle.

**Why this priority**: History is half of the product's value; cheap storage is what allows long retention on small hosts.

**Independent Test**: Persist 1 million synthetic calls; measure bytes per call, write I/O per call, and the p95 time to open a random call.

**Acceptance Scenarios**:

1. **Given** a stored call, **When** it is opened, **Then** exactly one row and one detail block are read, and the call renders identically to its live version.
2. **Given** calls are closing continuously, **When** they are written, **Then** writes happen in batches at the configured interval, and no stored row is ever updated in place.

---

### User Story 2 - Retention is configurable per data type and costs nothing to apply (Priority: P1)

An operator sets call rows to 30 days, detail blocks to 15 days, per-minute aggregates to 13 months and non-INVITE aggregates to 7 days. Each night, expired days disappear without slowing the system.

**Why this priority**: Operators must control disk usage precisely, and retention must not cause I/O storms.

**Independent Test**: Configure short retentions, advance the clock, and verify expired partitions are dropped, no row-level deletes occur, and unexpired data is intact.

**Acceptance Scenarios**:

1. **Given** retention settings per data type, **When** a day expires, **Then** its partition (or SQLite file) for that data type is dropped as a whole.
2. **Given** a call whose detail block has expired but whose row has not, **When** it is opened, **Then** the call summary is shown with a clear notice that the detail is no longer available (or available in the archive if archiving is on).
3. **Given** partitions for future days, **When** midnight approaches, **Then** the next days' partitions already exist.

---

### User Story 3 - Run everything on one small server without PostgreSQL (Priority: P2)

An operator runs `aztarn standalone` on a lab server. It stores calls locally with SQLite, one file per day, with short retention, and offers the same features.

**Why this priority**: Enables local use and labs without extra services.

**Independent Test**: Run the standalone mode with golden captures; verify search, call view and retention behave the same as with PostgreSQL.

**Acceptance Scenarios**:

1. **Given** standalone mode, **When** calls close, **Then** they are written to the current day's SQLite file in batched transactions.
2. **Given** a day expires, **When** retention runs, **Then** that day's file is deleted.

---

### User Story 4 - Optionally keep history in S3 (Priority: P2)

An operator enables the archive, chooses which data types go to the bucket and for how long, and provides write-only credentials. Every night the previous day is exported as Parquet files. Months later, the operator can query an archived day with an external engine or rehydrate it into Aztarn to browse it.

**Why this priority**: Long-term, low-cost history and ransomware-resistant copies, without keeping large databases online.

**Independent Test**: Enable the archive against a local S3-compatible server; verify daily exports, file layout, integrity checksums, and rehydration of one day.

**Acceptance Scenarios**:

1. **Given** the archive is disabled (the default), **When** days pass, **Then** nothing is uploaded and no archive credentials are required.
2. **Given** the archive is enabled with selected data types, **When** the daily job runs, **Then** each selected data type for the previous day is uploaded as Parquet with a manifest and checksums, streaming without temporary files unless a bounded spool is configured.
3. **Given** credentials that only allow writing objects, **When** the job runs, **Then** it succeeds; the system never needs delete permission on the bucket.
4. **Given** an archived day, **When** an admin requests rehydration, **Then** that day becomes browsable in Aztarn with a configurable expiry.

### Edge Cases

- Collector restarts in the middle of a batch: no duplicates and no loss beyond the documented crash window (asynchronous commit).
- Clock changes around midnight; calls that start one day and end the next (stored by start time; documented).
- Disk nearly full: writes are refused before the disk fills (configurable free-space threshold), an alert fires, the live view continues.
- Archive upload failures: retried with backoff; local data is never deleted before the archive confirms, if the operator configured archive-before-drop.
- Very large detail blocks (calls with thousands of messages): capped and summarized per spec 002.
- Database migrations on upgrade with existing partitions.

## Requirements *(mandatory)*

### Functional Requirements

**Model**

- **FR-001**: The storage layer MUST persist, per closed call: one searchable summary row and one compressed detail block containing all SIP observations, RTCP reports, RTP series, clock corrections and correlation hints.
- **FR-002**: The summary row MUST include at least: call ID (internal), Call-ID, start and end time, duration, setup time (PDD), answer time, final status and close reason, who hung up, from and to numbers (normalized and raw), their reversed forms for suffix search, source and destination IPs and ports, trunk, nodes involved, User-Agents, codecs, per-direction RTP totals, loss, jitter, MOS when available, release initiator and release cause, finding rule IDs with their highest severity (as evaluated by the profile active at close), tenant, and correlation group.
- **FR-003**: Detail blocks MUST be compressed with zstd using a dictionary trained on SIP traffic; the dictionary version MUST be stored with each block so old blocks remain readable after dictionary updates.
- **FR-004**: The storage layer MUST store per-minute aggregates (spec 006) and non-INVITE aggregates in their own tables.
- **FR-005**: Users, roles, permissions, scopes, tokens, sessions, nodes, enrollment, alert rules, saved searches, settings and the audit log MUST be stored in PostgreSQL (or SQLite in standalone), separate from call data.

**Writing**

- **FR-006**: Call data MUST be insert-only. Writes MUST be batched (configurable interval and size) using the database's bulk load path.
- **FR-007**: The collector's database role MUST be able to insert call data and update only operational tables; the web role MUST be read-only on call data; the audit table MUST NOT allow updates or deletes by any application role.
- **FR-008**: Asynchronous commit MUST be configurable for the collector's role (default on), with the crash-loss window documented.
- **FR-009**: Detail blocks MUST be stored in a separate table from summary rows, with storage settings that avoid recompressing already-compressed data.
- **FR-010**: Each data table MUST be partitioned by day. The system MUST create partitions in advance (configurable number of days) and MUST freeze each completed day once, at a configurable low-traffic hour.
- **FR-011**: Indexes MUST be limited to what the search features require (time, numbers and reversed numbers, Call-ID, IPs, trunk, final status, tenant), defined per partition.
- **FR-012**: The system MUST stop accepting writes before the disk fills (configurable free-space threshold), alert, and resume automatically when space is available.

**Retention**

- **FR-013**: Retention MUST be configurable per data type: summary rows, detail blocks, per-minute aggregates, non-INVITE aggregates, on-demand captures, exports, audit log, and rehydrated archive days.
- **FR-014**: Retention MUST be applied by dropping whole partitions (or deleting whole SQLite files), never by row deletes.
- **FR-015**: If archiving is enabled with archive-before-drop, a partition MUST NOT be dropped until its archive upload is confirmed.

**Standalone**

- **FR-016**: Standalone mode MUST use SQLite in WAL mode with one database file per day per data family, batched transactions, and the same logical schema and features as PostgreSQL mode.

**Archive**

- **FR-017**: The archive MUST be optional and disabled by default, with configurable endpoint, bucket, prefix, region, credentials, data types, schedule, compression and object lifecycle hints.
- **FR-018**: The daily archive job MUST export each selected data type for the completed day as Parquet files with a manifest (row counts, checksums, schema version), streaming to the bucket in multipart uploads.
- **FR-019**: The archive MUST work with write-only credentials and MUST NOT require delete or list permissions beyond what upload verification needs.
- **FR-020**: Admins MUST be able to rehydrate an archived day into a temporary, read-only partition with an expiry, and query archived Parquet with external engines using the documented layout.

**Interface and operations**

- **FR-021**: All storage access MUST go through a storage interface that isolates the database engine, so an alternative backend can be added later without changing callers.
- **FR-022**: Schema migrations MUST be numbered, forward-only, embedded in the binary, applied at startup with a lock, and safe on databases with existing partitions.
- **FR-023**: A `aztarn backup` command MUST produce a consistent backup of configuration and operational tables, and optionally call data, with documented restore steps.
- **FR-024**: Storage metrics MUST be exposed: write batch size and latency, queue length, rows per second, bytes per call (rolling), partition count and sizes, free disk space, archive job results.

### Key Entities

- **Call summary row**, **Call detail block**, **Minute aggregate**, **Non-INVITE aggregate**, **Partition** (data type, day, state: open, frozen, archived, dropped), **Archive manifest**, **Rehydrated day**, **Dictionary version**.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Average stored size per call (row, indexes and detail) is documented from measurement on golden traffic and stays within a few kilobytes for typical calls.
- **SC-002**: Opening a stored call takes under 200 ms at p95 with 30 days of data at 2.4 million calls per day.
- **SC-003**: Applying retention on a day with 2.4 million calls completes in under 5 seconds and generates no row-level delete activity.
- **SC-004**: At 50 calls closing per second, the database host's write throughput stays within the documented estimate and the collector's write queue stays below 10% of capacity.
- **SC-005**: Archive export and rehydration of one day round-trip with identical row counts and checksums.
- **SC-006**: All functional tests pass identically on PostgreSQL and SQLite backends.

## Testing Requirements

- Contract tests for the storage interface run against PostgreSQL and SQLite.
- Migration tests from every previous schema version with populated partitions.
- Crash tests killing the collector mid-batch.
- Archive tests against a local S3-compatible server, including write-only credentials and upload failures.
- Benchmarks of bytes per call, write I/O per call and open-call latency.

## Documentation Requirements

- Storage model explained for operators; sizing guide with measured numbers; retention and archive configuration; database tuning recommendations for small hosts; backup and restore; querying archived Parquet with external tools; in English and Spanish.

## Assumptions

- PostgreSQL 14 or newer is available locally (installed by the server compose file) or externally.
- Object storage is S3-compatible.

## Out of Scope

- An alternative server database backend (deferred, Principle XI).
- Storing RTP payload outside on-demand capture (spec 010).
