# Implementation Plan: Storage, Retention and Archive

**Branch**: `003-storage-retention-archive` | **Date**: 2026-12-22 | **Spec**: [spec.md](./spec.md)

**Note**: This template is filled in by the `/speckit-plan` command; its definition describes the execution workflow.

## Summary

The collector's write queue (002) gets a real sink. A storage package with three small interfaces (write, read, maintain) has two backends: PostgreSQL for servers and SQLite for `aztarn standalone run`.

- **Writing.** Each batch is one transaction with bulk loads into tables partitioned by UTC day. A batch whose result was lost is written again, and records already stored are skipped.
- **Retention.** Whole days are dropped per data type. A separate maintenance credential prepares, freezes and drops days, either inside the service or through a scheduled command.
- **Disk.** Writes pause before the volume fills. Dropping the oldest days early is optional.
- **Reading.** A call is read as one row, one block and its late additions. Search and the API stay in 004.
- **Archive.** Complete days are written as Parquet and uploaded with a small S3 client of our own; `aztarn storage rehydrate` brings a day back.
- **Backup.** `aztarn backup` and `aztarn restore` are built into the binary, with optional encryption.

Decisions are in [research.md](./research.md) (R-01 to R-24).

## Technical Context

**Language/Version**: Go 1.27 (pinned through `toolchain` in `go.mod`), `CGO_ENABLED=0`.

**Primary Dependencies**:

- Already in `go.mod`, until now only for tests: `github.com/jackc/pgx/v5`, `modernc.org/sqlite`.
- Already in the product: `github.com/klauspost/compress`, `google.golang.org/protobuf`, `go.yaml.in/yaml/v3`, `golang.org/x/sys`.
- New: `github.com/parquet-go/parquet-go` (archive files) and `filippo.io/age` (optional backup encryption). Licenses in R-24.
- No S3 library: six operations on the standard library (R-17).

**Storage**: PostgreSQL 14 or newer without extensions; SQLite in WAL mode, one file per day and data type (constitution 1.0.3); optional S3-compatible bucket. Enrolled nodes, tokens, the internal CA and the collector's audit files stay in the state directory (spec Clarifications).

**Testing**: The `storage` suite of 012 runs one set of contract tests over both backends, with crash, role, migration, clock and archive tests; golden calls read back from storage; fuzz targets for every format read from outside; benchmark profiles (R-23).

**Target Platform**: Linux amd64 and arm64. Everything except disk measurement and file locks is independent of the system; both have Windows versions for development.

**Project Type**: Extension of the collector service, plus the subcommands `standalone`, `storage`, `backup` and `restore` of the single binary.

**Performance Goals**:

- At most 8 KB per typical call, with indexes (SC-001).
- Open a call under 200 ms at p95 (SC-002).
- Drop a day of 2.4 million calls in under 5 s (SC-003).
- 50 calls closing per second with the write queue below 10 % (SC-004), and one hour at 5,000 concurrent calls without a drop on 2 CPUs and 4 GB, database included (SC-007).

**Constraints**:

- Insert-only call data; no row deletes; every table bounded by retention and disk limits ([data-model.md](./data-model.md#bounds)).
- The service never needs more than INSERT to store calls.
- Archive and maintenance run beside ingest on 2 CPUs: bounded memory (about 100 MiB at most while archiving) and one job at a time.
- No secret in logs, status, diagnostic bundle or command arguments.

**Scale/Scope**: 2.4 million calls per day; 37 functional requirements, 6 user stories, 10 success criteria.

No item is left as NEEDS CLARIFICATION. The two open points of the plan draft are settled as proposed there: backup is built into the binary (R-19), and the 30-day data set is measured at a smaller size here and in full on the reference hardware (R-23).

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| # | Principle | How this plan complies | Status |
|---|---|---|---|
| I | Trace Fidelity | Raw SIP is stored and read back byte for byte. Captured and corrected times and corrections are kept. Redirected calls keep their times (R-02). Unknown values are absent; an unreadable block is reported, never shown as empty (R-15). | Pass |
| II | Edge Processing / Minimal Footprint | Nothing changes on agents. The archive and rehydration are outside the ingest path. | Pass |
| III | Bounded Everything | Retention per type, free-space or size limit, prepared days, read limits, open files, archive memory and spool, manifest and backup limits. PostgreSQL is refused without a disk limit (R-10). | Pass |
| IV | Secure by Design | Three database roles with separate credentials; role tests over the catalog (R-07). TLS with server verification for remote databases. Parameterized SQL only; table names come from constants and dates. Write-only archive credentials, separate read ones. Archive, manifest and backup readers are fuzzed. Audit before action (R-20). | Pass |
| V | Write Once, Read Cheap | One row and one block, insert-only, daily partitions, drops of whole days, minimal indexes, batched bulk load. | Pass |
| VI | Test-First with Golden Captures | Contract tests are written before the backends; golden calls must be equal after a round trip; benchmarks and fuzzing cover budgets and formats. | Pass |
| VII | One Language, One Binary | Pure Go drivers and libraries. The only new non-Go code is SQL migrations, which the constitution allows. | Pass |
| VIII | English First, Localized Always | Codes AZ-1200 to AZ-1299; command output and catalog texts in en and es. | Pass |
| IX | Configurable with Safe Defaults | Same file, environment and reload rules as 002 ([contracts/configuration.md](./contracts/configuration.md)). PostgreSQL needs two things for which no safe value can be guessed: credentials and one disk limit. The installer (011) generates them; standalone needs none. | Pass |
| X | Documentation Is Part of Done | Pages below, in en and es; generated references. | Pass |
| XI | Simplicity and Deferred Options | PostgreSQL and SQLite only, as the constitution names them. No migration library, no S3 library, no extension. No search language (004). | Pass |
| XII | Neutral and Independent | Two new modules with accepted licenses (R-24). The dictionary is trained on synthetic traffic only. | Pass |
| XIII | Observable Itself | Metrics, status, readiness and events for writes, days, disk, jobs and archive ([contracts/metrics.md](./contracts/metrics.md)). | Pass |
| XIV | Measure, Explain, Never Decide | Early dropping and the archive are off by default. Conditions are recorded as events with value and threshold; nobody is notified (009). | Pass |
| XV | Professional Vocabulary | States such as `paused`, `detail_expired` and `unavailable`; no judgment words. | Pass |

**Gate result (pre-research)**: PASS. No exception needed.

**Gate result (after `/speckit-analyze`)**: PASS. The wording "one database file per day" of the Technology Constraints contradicted retention per data type; constitution PATCH 1.0.3 (2026-12-22) settles it. The dictionary of R-11 is always used, as the same table requires.

**Gate result (post-design)**: PASS. Two costs are recorded under Complexity Tracking; neither breaks a principle.

## Project Structure

### Documentation (this feature)

```text
specs/003-storage-retention-archive/
├── plan.md              # This file
├── research.md          # Phase 0: decisions R-01..R-24
├── data-model.md        # Phase 1: tables, states, bounds
├── quickstart.md        # Phase 1: validation guide
├── contracts/
│   ├── storage-interface.md  # Writer and Reader, rules every backend passes
│   ├── configuration.md      # storage.* keys
│   ├── cli.md                # standalone, storage, backup, restore; error codes
│   ├── archive-layout.md     # Parquet files, manifest, rights (public format)
│   ├── backup-format.md      # backup file
│   └── metrics.md
├── checklists/requirements.md
└── tasks.md             # Phase 2 (/speckit-tasks; not created here)
```

### Source Code (repository root)

```text
internal/
├── calldetail/                  # detail block codec, embedded dictionaries (used by closer and readers)
│   └── dict/0001.zdict
├── storage/
│   ├── storage.go               # Writer, Reader, types, errors
│   ├── day.go, plan.go, disk.go # day of a record, completeness, retention plan, free-space decision
│   ├── contracttest/            # the contract tests both backends run
│   ├── postgres/                # writer, reader, maintenance, roles; migrations/*.sql
│   ├── sqlite/                  # day files, batch journal; migrations/*.sql
│   ├── maintain/                # order and schedule of the maintenance steps
│   ├── archive/                 # Parquet rows, manifest, archive and rehydrate jobs
│   ├── s3/                      # client: SigV4, multipart
│   └── backup/                  # backup and restore
├── ladder/                      # text ladder of a call, shared by `storage call` and the golden runner
├── testkit/s3/                  # in-process S3 server: signatures, write-only credentials, failures
├── cli/storage.go, backup.go, standalone.go
└── collector/
    ├── closer/                  # summary fields of R-12, day of the call, calldetail
    ├── noninvite/               # full non-INVITE transactions
    ├── writeq/                  # NonInviteTx, Day, pause handling
    ├── admin/                   # audit file lock, new actions
    ├── config/                  # storage.* keys, standalone defaults
    └── run.go, reload.go, status.go   # opening storage before listeners, retention reload, status
tools/
├── dicttrain/                   # builds a dictionary from synthetic traffic
└── bench/                       # storage-size, storage-open, storage-retention, storage-outage; BENCH_SINK=postgres
docs/{en,es}/
├── concepts/aggregates.md               # how a minute is read
├── installation/standalone.md, collector-configuration.md (storage keys, unit file)
├── installation/database.md             # new: roles script, TLS, external database
├── administration/retention.md          # retention, disk limit, early dropping
├── administration/archive.md            # new: bucket, rights, layout, external engines, rehydration
├── operations/backup-and-restore.md, database-tuning.md, capacity.md (sizing with measured numbers)
├── operations/storage-troubleshooting.md  # new
├── operations/upgrade.md                # database migrations (the rest belongs to 011)
├── security/threat-model.md, audit-log.md # database roles; new audit actions
└── testing/prerequisites.md             # S3 variables
```

**Structure Decision**: Storage is a package of its own and not part of `internal/collector`, because 004 and later features read from it. The codec of the detail block moves out of the closer for the same reason. Engine-independent rules are plain functions, so the backends contain only what differs.

## Delivery order

1. Codec and dictionary, summary fields, storage interface with contract tests.
2. PostgreSQL: migrations, roles, writer, reader; the collector uses it (User Story 1).
3. Maintenance and retention (User Story 2), then disk protection (User Story 3).
4. SQLite and standalone mode (User Story 4).
5. Backup and restore (User Story 6).
6. S3 client, archive and rehydration (User Story 5), last, as `specs/README.md` allows.
7. Documentation, benchmarks, the one-hour run.

Full non-INVITE transactions (FR-026) come after step 3, because nothing depends on them.

## Changes to 002

- `contracts/call-sink.md`: a write returns when the batch is committed, not when it is durable (R-05); records carry their day; `NonInviteTx` is added.
- Collectors need a storage configuration from now on. A configuration without `storage` is refused with an explanation. No version was released, so nothing has to be migrated.
- The unit file in the documentation gets unlimited restart attempts (R-21).

## Complexity Tracking

No constitution violations. Three notes, recorded so the gates are honest:

| Item | Why | Simpler alternative rejected because |
|---|---|---|
| Parquet library adds 10 MiB to the binary | External engines must be able to read the archive (User Story 5) | JSON or CSV files are larger and slow to query; our own writer would carry the interoperability risk |
| SQLite writes each batch twice (journal in `ops.db`) | SQLite in WAL mode does not commit several files atomically, and retention needs one file per type | One file per day for all types could not expire detail before rows (FR-013) |
| SC-002 with 30 days at 2.4 million calls per day is not measured on the development machine | About 500 GB of data | A smaller set is measured here and its size stated; the full set stays open until the reference hardware runs it (R-23) |
