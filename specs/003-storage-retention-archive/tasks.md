---

description: "Task list for storage, retention and archive (003)"
---

# Tasks: Storage, Retention and Archive

**Input**: Design documents from `specs/003-storage-retention-archive/`

**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [quickstart.md](./quickstart.md)

**Tests**: Required. Constitution Principle VI and the spec's Testing Requirements make tests mandatory, and they are written before the code they verify. Go tests sit next to the code (`*_test.go`) with the 012 suite build tags; everything that needs a database carries the `storage` tag. Every test function carries `// Requirements: 003/FR-xxx`.

**Organization**: One phase per user story, in the plan's delivery order: US1, US2, US3, US4, US6, US5. The archive (US5) comes last, as `specs/README.md` allows.

**Upstream dependencies**: 002 (closer, write queue, admin, configuration, reload) and 012 (PostgreSQL and SQLite test kits, golden runner, bench harness) are in place.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on incomplete tasks)
- **[Story]**: User story the task belongs to (US1–US6)
- Every new source file, SQL files included, starts with the SPDX header
- Every new user-facing string gets an English and a Spanish catalog entry
- Field constraints are cited as `data-model.md` `Entity.field`; the data model is canonical

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Packages, codes, commands and test data that every story uses.

- [X] T001 [P] Create package skeletons with SPDX headers and package docs: `internal/calldetail`, `internal/storage` and `internal/storage/{contracttest,postgres,sqlite,maintain,archive,s3,backup}`, `internal/collector/noninvite`, `internal/testkit/s3`; add the `//aztarn:parser` marker only when a package gets its fuzz target
- [X] T002 [P] Register the codes AZ-1201 to AZ-1243 of [contracts/cli.md](./contracts/cli.md) in `internal/errcode/storage.go`, with en and es message keys in `internal/i18n/catalog/`
- [X] T003 [P] Add the command tree `standalone`, `storage` (`check`, `days`, `call`, `maintain`, `rehydrate`), `backup` and `restore` with help texts through the catalogs, each returning "not implemented" for now, in `internal/cli/{standalone,storage,backup}.go`, registered in `cmd/aztarn/main.go`
- [X] T004 Move `github.com/jackc/pgx/v5` and `modernc.org/sqlite` to product use in `go.mod`, and confirm their license entries in `tools/check/licenses.yaml` (R-24; the Parquet and age modules are added in the phases that use them)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Detail codec, summary fields, day rules, storage interface with its contract tests, and configuration. No database code yet.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests for the foundation (write first, see them fail)

- [X] T005 [P] Codec tests and `FuzzDecode` in `internal/calldetail/calldetail_test.go`: round trip with and without a dictionary; unknown schema or dictionary, damaged input and more than 64 MiB of output give "unreadable" with the version (AZ-1220), never a partial result; a dictionary number keeps its content (stored hash) (FR-001, FR-003, R-11)
- [X] T006 [P] Summary tests in `internal/collector/closer/summary_test.go`: setup time from 180, 183 or 200 and absent otherwise; answer and duration; who released; source and destination of the path; digits and reversed forms; codecs, User-Agents; RTP totals from one node per direction, never the sum; every unknown value nil; text over its limit cut at a character boundary (FR-002, R-12)
- [X] T007 [P] Day tests with the fake clock in `internal/storage/day_test.go`: UTC day of the start, calls that cross midnight, daylight saving changes without effect, implausible future and past times, a complete day, the completeness formula of R-02 at its exact limit (FR-010, FR-025)
- [X] T008 [P] Configuration tests in `internal/collector/config/storage_test.go`: every default, range and reload class of [contracts/configuration.md](./contracts/configuration.md); refused: no `storage`, neither or both of `*_env` and `*_file`, a credential file wider than 0600, details kept longer than calls, `postgres` without a disk limit, a remote host without `sslmode=verify-full`, archive endpoint without HTTPS; no secret in any message (FR-013, FR-031, FR-032)
- [X] T009 Contract tests for rules 1 to 9 of [contracts/storage-interface.md](./contracts/storage-interface.md) in `internal/storage/contracttest/contracttest.go`, as one exported function that takes a backend factory with fault injection; include absent values, microseconds, byte-for-byte raw SIP, corrections of a minute and late additions in another day (FR-004, FR-025, FR-027, FR-028, FR-029) (depends on T012)

### Implementation

- [X] T010 Implement encoding and decoding of detail blocks and late additions in `internal/calldetail/calldetail.go` with `data-model.md` `Call detail block.schema`, `Call detail block.dict_id`, `Call detail block.block`, `Late addition.schema`, `Late addition.dict_id` and `Late addition.block`; make `internal/collector/closer` use it instead of zstd (R-11)
- [X] T011 Write `tools/dicttrain/main.go` (synthetic traffic only, fixed seed, 64 KiB), produce `internal/calldetail/dict/0001.zdict`, and test that it holds no text of the golden corpus. Record the size of a typical call with and without it in research.md R-11; the dictionary is used whatever it saves (FR-003, constitution) (depends on T010)
- [X] T012 Define `Writer`, `Reader`, `Maintainer`, their types and errors in `internal/storage/storage.go` as in [contracts/storage-interface.md](./contracts/storage-interface.md) (FR-021, R-01)
- [X] T013 Implement the day of a record, completeness and `Date` in `internal/storage/day.go` (R-02)
- [X] T014 Extend `internal/collector/writeq/records.go`: `Day` and the summary fields on `CallRecord`, `Day` and `DetailDictID` on `LateAddition`, new `NonInviteTx`, and `Size` that includes the new fields; update the comment of `CallSink` to "committed" (depends on T013)
- [X] T015 Fill the summary fields and the day in `internal/collector/closer/summary.go`, and keep the day in the late index of `internal/collector/closer/late.go`. Apply `data-model.md` `Call summary row.answer_at`, `Call summary row.setup_ms`, `Call summary row.duration_ms`, `Call summary row.final_status`, `Call summary row.released_by`, `Call summary row.caller_digits`, `Call summary row.callee_digits`, `Call summary row.caller_rev`, `Call summary row.callee_rev`, `Call summary row.src_ip`, `Call summary row.dst_ip`, `Call summary row.src_port`, `Call summary row.dst_port`, `Call summary row.user_agents`, `Call summary row.codecs`, `Call summary row.rtp_fwd` and `Call summary row.rtp_rev`; count `collector_storage_redirected_total` (R-02, R-12) (depends on T014)
- [X] T016 Add the `storage.*` structs with `doc` tags, validation and secret loading (`_env`, `_file`) in `internal/collector/config/storage.go`; update `testdata/collector/valid.yaml` and `invalid.yaml`, and give the existing collector tests and bench profiles `storage.backend: memory` (FR-031)
- [X] T017 [P] Register the metrics of [contracts/metrics.md](./contracts/metrics.md) and the new drop reasons in `internal/collector/metrics/metrics.go`, with tests in `internal/collector/metrics/metrics_test.go` (FR-024)

**Checkpoint**: all existing suites pass, the closer fills the new fields, and the contract tests compile without a backend.

---

## Phase 3: User Story 1 – History is kept cheaply and opens instantly (Priority: P1) 🎯 MVP

**Goal**: The collector stores closed calls in PostgreSQL in idempotent batches and reads them back unchanged.

**Independent Test**: Synthetic and golden calls go through the collector's sink and are read back through the interface; bytes per call and the p95 time to open a random call are measured.

### Tests for User Story 1

- [X] T018 [P] [US1] Run the contract tests on PostgreSQL in `internal/storage/postgres/contract_test.go`, with a cut connection before, during and after the commit (US1 scenario 3, FR-027)
- [X] T019 [P] [US1] Migration tests in `internal/storage/postgres/migrate_test.go`: empty database, a test-only next version over populated days, an interrupted migration leaves nothing (AZ-1206), two processes at once, a newer schema changes nothing (AZ-1202), pending without the maintenance credential (AZ-1203) (FR-022)
- [X] T020 [P] [US1] Role tests in `internal/storage/postgres/roles_test.go`: read every table from the catalog and try what its class forbids for writer and reader, with a test table of the append-only class; the writer can extend the start range of a day but cannot change its state; a role with too many or too few rights gives AZ-1205; remote host without verification refused (FR-005, FR-007, FR-032)
- [X] T021 [P] [US1] Golden stage `internal/storage/goldenstage/stage_test.go`: every golden call read back equals its live version at close, late additions in their place and marked (US1 scenarios 1 and 4, FR-001, FR-025)
- [X] T022 [P] [US1] Start and outage tests in `internal/collector/integration_storage_test.go`: storage down at start exits 1 with AZ-1201 before any port is open; a second collector gets AZ-1204; storage lost while running keeps live events, fills the bounded queue, sets readiness `sink`, and everything is stored exactly once afterwards; the process killed in mid-batch leaves the batch whole or absent (US1 scenario 5, FR-034, FR-036, SC-008)

### Implementation for User Story 1

- [X] T023 [US1] Write `internal/storage/postgres/migrations/0001_initial.sql`: schemas `calls` and `ops`, partitioned tables, `STORAGE EXTERNAL`, the indexes of data-model.md, table classes and grants, with UPDATE on `ops.storage_day` for the writer limited to `min_start` and `max_start` (R-03, R-07, FR-009, FR-011). Constraints from `data-model.md`:
  - `Call summary row.day`, `Call summary row.call_uuid`, `Call summary row.call_id`, `Call summary row.start_at`, `Call summary row.end_at`, `Call summary row.partial`, `Call summary row.close_reason`, `Call summary row.outcome`, `Call summary row.release_status`, `Call summary row.q850_cause`, `Call summary row.release_reason`, `Call summary row.caller`, `Call summary row.callee`, `Call summary row.from_uri`, `Call summary row.to_uri`, `Call summary row.nodes`, `Call summary row.hops`, `Call summary row.retransmissions`, `Call summary row.flows`, `Call summary row.corrections`, `Call summary row.overflow`, `Call summary row.trunk`, `Call summary row.mos_x100`, `Call summary row.finding_rules`, `Call summary row.finding_severity`, `Call summary row.analysis_ref`, `Call summary row.correlation_group`, `Call summary row.tenant`, and the fields cited in T015
  - `Call detail block.day`, `Call detail block.call_uuid`, `Late addition.day`, `Late addition.addition_uuid`, `Late addition.call_uuid`
  - `Minute aggregate.day`, `Minute aggregate.row_id`, `Minute aggregate.minute`, `Minute aggregate.node_id`, `Minute aggregate.source_addr`, `Minute aggregate.name`, `Minute aggregate.count`, `Minute aggregate.correction`, used by both aggregate tables
  - `Non-INVITE transaction.day`, `Non-INVITE transaction.tx_uuid`, `Non-INVITE transaction.end_at`, `Non-INVITE transaction.node_id`, `Non-INVITE transaction.method`, `Non-INVITE transaction.final_status`, `Non-INVITE transaction.src_ip`, `Non-INVITE transaction.src_port`, `Non-INVITE transaction.dst_ip`, `Non-INVITE transaction.dst_port`, `Non-INVITE transaction.from_uri`, `Non-INVITE transaction.to_uri`, `Non-INVITE transaction.messages`, `Non-INVITE transaction.dict_id`, `Non-INVITE transaction.block`, `Non-INVITE transaction.start_at`
  - `Storage day.type`, `Storage day.day`, `Storage day.state`, `Storage day.origin`, `Storage day.min_start`, `Storage day.max_start`, `Storage day.rows`, `Storage day.bytes`, `Storage day.prepared_at`, `Storage day.frozen_at`, `Storage day.archived_at`, `Storage day.dropped_at`, `Storage day.archive_checksum`, `Storage day.expires_at`, `Storage day.drop_reason`
  - `Storage job.kind`, `Storage job.result`, `Schema version.version`
- [X] T024 [US1] Implement connections in `internal/storage/postgres/connect.go`: one DSN per role, credential files read again on each connection, TLS rule, `synchronous_commit` per `async_commit`, session advisory lock of the writer, errors without secrets (R-05, R-06, R-07, FR-008)
- [X] T025 [US1] Implement the migration runner in `internal/storage/postgres/migrate.go` with `data-model.md` `Schema version.version`, and `Prepare` (create and attach the coming days) in `internal/storage/postgres/days.go` (R-08, R-09, FR-010) (depends on T023, T024)
- [X] T026 [US1] Implement the writer in `internal/storage/postgres/writer.go`: one transaction with one COPY per table, `INSERT … ON CONFLICT DO NOTHING` without a conflict target after a unique violation, start range of the day, records of a day that is gone stored under the current one and counted, an absent block for `detail_too_large` (R-02, R-04, FR-006, FR-027) (depends on T025)
- [X] T027 [US1] Implement the reader in `internal/storage/postgres/reader.go`: `ReadCall` with and without day, additions merged and marked, `ListCalls` with cursor, `ReadAggregates`, `Days`, server-side time limit, pool of `reader_connections` (R-15, FR-028, FR-029) (depends on T025)
- [X] T028 [US1] Open storage before the listeners in `internal/collector/run.go`: connect, lock, version, migrate, prepare, rights test; stop with AZ-1201 to AZ-1206 and exit 1; close it after the write queue has drained (R-21, FR-036) (depends on T026, T016)
- [X] T029 [US1] Adapt `internal/collector/writeq/queue.go`: report the retry reasons `duplicate` and `unavailable`, keep the AZ-1160 event for an unreachable database with its reason, and measure `collector_storage_bytes_per_call`
- [X] T030 [US1] Add the `storage` section to `internal/collector/status.go` and to the diagnostic bundle, without credentials (contracts/cli.md, FR-030, FR-031)
- [X] T031 [US1] Implement `aztarn storage check` and `aztarn storage call UUID` (summary and ladder text, JSON names stable) in `internal/cli/storage.go`, with tests in `internal/cli/storage_test.go`; move the text layout of `internal/golden/ladder.go` to a new `internal/ladder/ladder.go` that both use, without changing any golden file (depends on T027)
- [X] T032 [US1] Add the profiles `storage-size` and `storage-open`, and `BENCH_SINK=postgres` for `collector-sustain`, in `tools/bench/storage.go` and `bench/profiles/`; report bytes per call, bytes written per call and per second, and the size of the data set; add the budgets of SC-001 (8,192 bytes per typical call) and SC-004 (write queue below 10 %, at most 6 MB/s written, the estimate of R-23) to `bench/budgets.yaml`; then run them and record the results (SC-001, SC-002, SC-004, R-23)

**Measured on the development machine** (2026-12-22, PostgreSQL 17 in a container, writing to the disk as in production; 7 GB of free disk, so the data sets are smaller than R-23 planned):

| Run | Data set | Result |
|---|---|---|
| `storage-size` | 20,000 calls of each kind in one day | typical call 2,457 bytes with indexes, 1,393 of them detail; 5,249 bytes written per call. Calls of the golden corpus: 2,180 bytes, 1,249 of them detail |
| `storage-open` | 331,395 calls in 30 days, 150,000 in the fullest; 790 MiB | p95 8.6 ms when the day is known, 21.2 ms when it is not |
| `collector-sustain` with `BENCH_SINK=postgres`, 120 s | 100,000 calls already in the day | 0 drops, write queue at most 0.04 % full, 1.13 MB/s written, 265 MiB peak, p99 live delay 1,337 ms |

Still open: SC-002 with a day of 2.4 million calls, and SC-004 late in such a day, where the larger indexes write more.

**Checkpoint**: a collector with PostgreSQL stores calls once, reads them back equal to live, and survives an outage. MVP. Until Phase 4 days are prepared only at start: a collector that runs longer than 7 days can no longer store calls.

---

## Phase 4: User Story 2 – Retention is configurable per data type and costs nothing to apply (Priority: P1)

**Goal**: Days are prepared, frozen and dropped as a whole, inside the service or by a scheduled command.

**Independent Test**: With short retentions and an advanced clock, expired days disappear, no row delete occurs and the other data is intact.

### Tests for User Story 2

- [X] T033 [P] [US2] Retention plan tests in `internal/storage/plan_test.go`: what is due per type and day, several days stopped, days that wait for the archive, rehydrated days, a day that has expired but is not complete (retention of 1 day) stays, `data-model.md` `Storage day.state` transitions and `Storage day.drop_reason` (FR-013, FR-015)
- [X] T034 [P] [US2] Day tests in `internal/storage/postgres/days_test.go`: a drop removes one type of one day; no row delete in `pg_stat_user_tables`; a long read does not block writes; an interrupted detach is finished by the next run; freeze happens once; detail expired reads as `detail_expired` and says if the archive holds the day (US2 scenarios 1 and 2, FR-010, FR-014, FR-029)
- [X] T035 [P] [US2] Maintenance tests with the fake clock in `internal/storage/maintain/maintain_test.go`: order of the steps, prepared before midnight, schedule in local time, two runs at once (exit 10), a failed step (AZ-1212) does not stop the others, fewer than 2 days prepared (AZ-1211), overdue without the credential (AZ-1216), AZ-1215 for a drop without confirmed upload (US2 scenarios 3 and 4, FR-030, FR-037)
- [X] T036 [P] [US2] Reload tests in `internal/collector/reload_storage_test.go`: a shorter retention writes its audit record and drops at once; without the audit record the reload is refused; details kept longer than calls refused (US2 scenario 5, FR-031, FR-033)

### Implementation for User Story 2

- [X] T037 [US2] Implement the retention plan as a plain function in `internal/storage/plan.go` with `data-model.md` `Storage day.state`, `Storage day.origin`, `Storage day.expires_at` and `Storage day.drop_reason` (R-09)
- [X] T038 [US2] Implement drop (detach concurrently, lock timeout and retries), freeze, sizes and history rows in `internal/storage/postgres/days.go`; log type, day and size of every drop (R-03, R-09, FR-014)
- [X] T039 [US2] Implement `maintain.Run` and its schedule in `internal/storage/maintain/maintain.go`, with `data-model.md` `Storage job.kind` and `Storage job.result` and the newest 10,000 jobs kept (R-09) (depends on T037, T038)
- [X] T040 [US2] Run maintenance from `internal/collector/run.go` and `reload.go` with a maintenance connection opened only for the job; name the changed retentions in the `config_reload` audit record; events AZ-1211, AZ-1212, AZ-1215 and AZ-1216 in `internal/collector/observe/events.go` (FR-022, FR-030, FR-033) (depends on T039)
- [X] T041 [US2] Implement `aztarn storage maintain` and `aztarn storage days` in `internal/cli/storage.go`, with exit codes of contracts/cli.md; add `--maintenance-dsn-file` as a shared option for every command that needs the credential, with a test in `internal/cli/storage_test.go` that the service runs without any key naming it (FR-037) (depends on T039)
- [X] T042 [US2] Add the profile `storage-retention` in `tools/bench/storage.go`: drop one day of 2.4 million calls, under 5 s and without row deletes, with its budget in `bench/budgets.yaml`; run it and record the result (SC-003)

**Measured on the development machine** (2026-12-22, 3 GB of free disk): a day of 200,000 calls, 468 MiB, was dropped in 188 ms with 400 KiB written and no rows deleted one by one. Still open: SC-003 with a day of 2.4 million calls, which needs about 7 GB (`make bench-system BENCH_PROFILE=storage-retention`).

**Checkpoint**: retention works with and without the maintenance credential in the service.

---

## Phase 5: User Story 3 – The disk never fills (Priority: P1)

**Goal**: Writes pause before the volume is full and resume by themselves; optional early dropping; bounded storage of full non-INVITE transactions.

**Independent Test**: On a small volume filled to the threshold, writes pause, the condition is reported, the live view continues, and writes resume after space is freed.

### Tests for User Story 3

- [X] T043 [P] [US3] Decision tests in `internal/storage/disk_test.go`: threshold and resume margin of R-10, maximum size, measurement that fails, early drop order (detail before rows), minimum days, days that wait for the archive (FR-012, FR-015, FR-035)
- [X] T044 [P] [US3] Collector tests in `internal/collector/integration_disk_test.go`: `ErrPaused` stores nothing, readiness `storage_paused`, AZ-1210 with value and threshold and no AZ-1160, live events continue, oldest queued records dropped and counted when the queue is full, resume after a shorter retention is reloaded and within one minute (US3 scenarios 1 to 4, SC-009)
- [X] T045 [P] [US3] Non-INVITE transaction tests in `internal/collector/noninvite/noninvite_test.go`: request and responses joined, stored at the final response or after 32 s, 10,000 open per shard, daily limit, agents contribute counts only, aggregates unchanged when stored or not (FR-026, R-14)

### Implementation for User Story 3

- [X] T046 [US3] Implement measuring in `internal/storage/diskfree_{linux,windows,other}.go` and the decision in `internal/storage/disk.go` (every 10 s for free space, every 60 s for stored size) (R-10)
- [X] T047 [US3] Return `ErrPaused` from the writer, handle it in `internal/collector/writeq/queue.go` as a pause, and add the readiness condition, the event AZ-1210 and the status values in `internal/collector/run.go` and `status.go` (depends on T046)
- [X] T048 [US3] Add early dropping to `internal/storage/maintain/maintain.go`, one event AZ-1214 per dropped day with type, day, value and threshold (FR-035) (depends on T046)
- [X] T049 [US3] Implement the tracker in `internal/collector/noninvite/noninvite.go`, wire it to the shards and to `non_invite.store_full`, and write `data-model.md` `Non-INVITE transaction.end_at`, `Non-INVITE transaction.method`, `Non-INVITE transaction.final_status` and the messages as a block; update the en and es catalog texts of the key, which now say "HEP sources only" (R-14, FR-026)
- [X] T050 [US3] Add the profile `storage-outage` (5 minutes at 50 calls per second without the database) in `tools/bench/storage.go`, with the budgets of no missing and no repeated call in `bench/budgets.yaml`; run it and record the result (SC-008)

**Measured on the development machine** (2026-12-22): 5 minutes without the database at 50 calls per second, 16,000 calls in all: none missing, none repeated, the write queue at most 12 % full and empty 30 s after the database was back (SC-008).

**Checkpoint**: a small volume never fills. The P1 stories are complete on PostgreSQL.

---

## Phase 6: User Story 4 – Run everything on one small server without PostgreSQL (Priority: P2)

**Goal**: `aztarn standalone run` gives the same behavior with SQLite files.

**Independent Test**: Golden captures through standalone mode; stored calls, reads and retention behave as with PostgreSQL.

### Tests for User Story 4

- [X] T051 [P] [US4] Run the contract tests and the golden stage on SQLite in `internal/storage/sqlite/contract_test.go` and `internal/storage/goldenstage/stage_test.go` (SC-006)
- [X] T052 [P] [US4] Crash tests in `internal/storage/sqlite/crash_test.go`: a child process killed before the journal row, between day files and before the journal row is removed; the next start opens without repair and holds no partial batch (US4 scenario 3, FR-027)
- [X] T053 [P] [US4] File tests in `internal/storage/sqlite/files_test.go`: the file of the call's day, one file per family, WAL mode, at most 16 open, idle files closed, `storage maintain` refused while the service runs (exit 10), a drop deletes the file with its `-wal` and `-shm`, lock file (AZ-1204), migration of day files when opened (US4 scenarios 1 and 2, FR-014, FR-016)
- [X] T054 [P] [US4] Standalone tests in `internal/collector/standalone_test.go`: defaults of R-22, the same agent and HEP listeners, the P1 storage, retention and disk tests of this feature also run on SQLite (FR-016, SC-006)

### Implementation for User Story 4

- [X] T055 [US4] Write `internal/storage/sqlite/migrations/{ops,calls,details,aggregates,noninvite,noninvitetx}/0001_initial.sql` with the constraints cited in T023, and the migration by `user_version` in `internal/storage/sqlite/migrate.go` (R-08, R-13)
- [X] T056 [US4] Implement files, lock and the batch journal in `internal/storage/sqlite/files.go` and `writer.go` (R-06, R-13) (depends on T055)
- [X] T057 [US4] Implement the reader and the day operations in `internal/storage/sqlite/reader.go` and `days.go` (depends on T055)
- [X] T058 [US4] Implement `aztarn standalone run` and `--check-config` with the standalone defaults in `internal/cli/standalone.go` and `internal/collector/config/storage.go`; add `testdata/collector/standalone.yaml` (R-22) (depends on T056, T057)

**Checkpoint**: one set of tests passes on both backends.

---

## Phase 7: User Story 6 – Back up and restore (Priority: P2)

**Goal**: A consistent backup while the system runs, and a restore that checks everything before it changes anything.

**Independent Test**: Back up a populated system while it writes, restore it into an empty one and compare the contents.

### Tests for User Story 6

- [X] T059 [P] [US6] Backup tests in `internal/storage/backup/backup_test.go` on both engines: contents of [contracts/backup-format.md](./contracts/backup-format.md), one moment for all tables and all SQLite files while a writer runs (every row has its detail, and neither the backup nor the writer waits for the other without end), mode 0600, an existing file kept, warning with the kinds of secrets, list of the files left out, `--with-secrets`, no passphrase in arguments or logs (US6 scenarios 1 and 4, FR-023)
- [X] T060 [P] [US6] Restore tests in `internal/storage/backup/restore_test.go`: equal contents, older schema migrated, newer refused (AZ-1243), target with data refused (AZ-1241) without `--replace`, running collector refused, damaged, cut or wrongly keyed file refused with the target unchanged (AZ-1242), audit record first and the chain continued (US6 scenarios 2, 3 and 5, FR-033, SC-010)
- [X] T061 [P] [US6] `FuzzReadBackup` in `internal/storage/backup/fuzz_test.go`: absolute paths, `..`, links, devices, unnamed entries and oversized output refused
- [X] T062 [P] [US6] Audit tests in `internal/collector/admin/audit_lock_test.go`: two processes append at once and the hash chain stays one chain (R-20)

### Implementation for User Story 6

- [X] T063 [US6] Add `filippo.io/age` to `go.mod` and its modules to `tools/check/licenses.yaml` (R-24)
- [X] T064 [US6] Add the file lock, the new read of the last line and the actions `storage_rehydrate` and `storage_restore` to `internal/collector/admin/audit.go` (R-20, FR-033)
- [X] T065 [US6] Implement the backup in `internal/storage/backup/backup.go` with `COPY … TO STDOUT` in one snapshot for PostgreSQL, and one snapshot over all files, page by page, for SQLite (R-19) (depends on T063)
- [X] T066 [US6] Implement verification and restore in `internal/storage/backup/restore.go` (depends on T065, T064)
- [X] T067 [US6] Implement `aztarn backup` and `aztarn restore` with prompts, exit codes and en and es texts in `internal/cli/backup.go`, with tests in `internal/cli/backup_test.go` (depends on T066)

**Checkpoint**: a backup restores on a second, empty installation with equal contents.

---

## Phase 8: User Story 5 – Optionally keep history in S3 (Priority: P2)

**Goal**: Complete days go to a bucket as Parquet with a manifest, with write-only credentials, and come back on request.

**Independent Test**: Against the local S3 server: daily exports, file layout, checksums and rehydration of one day.

### Tests for User Story 5

- [X] T068 [P] [US5] Implement the in-process S3 server in `internal/testkit/s3/s3.go`: checks signatures and part hashes, write-only and read-only credentials, injected failures, a changed part; `AZTARN_TEST_S3_*` selects a real server (R-17)
- [X] T069 [P] [US5] Client tests in `internal/storage/s3/s3_test.go`: published Signature Version 4 vectors, multipart, retries with backoff, abort, checksum answer compared, no listing or delete request ever sent, no credentials in errors (FR-019)
- [X] T070 [P] [US5] Archive tests in `internal/storage/archive/archive_test.go`: disabled by default and nothing sent; layout and manifest of [contracts/archive-layout.md](./contracts/archive-layout.md), manifest last; a failed upload leaves the day not archived (AZ-1213) and it is tried again; expired days wait with before-drop on; memory within the bound; files readable by an independent Parquet reader when one is installed, otherwise reported as skipped (US5 scenarios 1, 2, 3 and 5, FR-015, FR-017, FR-018)
- [X] T071 [P] [US5] Rehydration tests in `internal/storage/archive/rehydrate_test.go` on both engines: equal rows and content checksum, marked as rehydrated until its expiry, only missing types loaded, on SQLite beside a running writer, altered file (AZ-1231), not archived or no read credentials (AZ-1230), no space (AZ-1232), audit record first (US5 scenario 4, FR-020, FR-033, SC-005)
- [X] T072 [P] [US5] `FuzzManifest` and `FuzzParquet` in `internal/storage/archive/fuzz_test.go`: keys outside `v1/`, more than 4 MiB, unknown versions and altered files refused, within a memory limit

### Implementation for User Story 5

- [X] T073 [US5] Add `github.com/parquet-go/parquet-go` to `go.mod` and its modules to `tools/check/licenses.yaml` (R-24)
- [X] T074 [US5] Implement the client in `internal/storage/s3/{sign,client,multipart}.go` with the memory and spool limits of R-17
- [X] T075 [US5] Implement Parquet rows, content checksum and manifest in `internal/storage/archive/{rows,manifest}.go` (R-16) (depends on T073)
- [X] T076 [US5] Implement the archive job in `internal/storage/archive/archive.go`, call it from `internal/storage/maintain/maintain.go` as the last step, set `data-model.md` `Storage day.archived_at` and `Storage day.archive_checksum` after the manifest is stored, and add the archive metrics and the status count of waiting days (FR-015, FR-018, FR-024) (depends on T074, T075)
- [X] T077 [US5] Implement rehydration in `internal/storage/archive/rehydrate.go` with `data-model.md` `Storage day.origin` and `Storage day.expires_at`, attaching after every check passed (R-18) (depends on T076, T064)
- [X] T078 [US5] Implement `aztarn storage rehydrate` in `internal/cli/storage.go`, with its exit codes and tests (depends on T077)

**Checkpoint**: an archived day comes back with equal rows and checksum.

---

## Phase 9: Polish & Cross-Cutting Concerns

**Purpose**: Documentation, measurements and gates.

- [X] T079 [P] Write `docs/en/installation/database.md` (roles script, TLS, external database, no transaction pooler, crash-loss window, maintenance credential kept out of the service), update `docs/en/operations/database-tuning.md` (with `checkpoint_timeout`), and describe the database roles in `docs/en/security/threat-model.md`, all with Spanish versions; add the page to `docs/map.yaml`
- [X] T080 [P] Update `docs/en/administration/retention.md` (retention, disk limit, early dropping, separate maintenance command with its timer), `docs/en/concepts/aggregates.md` and `docs/en/installation/collector-configuration.md` (storage keys, `store_full` for HEP sources, unit file with unlimited attempts), with Spanish versions (R-21, FR-036)
- [X] T081 [P] Write `docs/en/administration/archive.md` (bucket, rights, lifecycle rule, layout, an external engine query, rehydration) with its Spanish version; add it to `docs/map.yaml`
- [X] T082 [P] Update `docs/en/operations/backup-and-restore.md`, `docs/en/installation/standalone.md`, `docs/en/security/audit-log.md` (the collector's audit files with the new actions) and `docs/en/operations/upgrade.md` (database migrations, a newer schema, a separate maintenance command; the rest belongs to 011), with Spanish versions
- [X] T083 [P] Write `docs/en/operations/storage-troubleshooting.md` with every code AZ-1201 to AZ-1243, and add the S3 variables to `docs/en/testing/prerequisites.md`, with Spanish versions; add the page to `docs/map.yaml`
- [X] T084 Update `docs/en/operations/capacity.md` and its Spanish version with the measured numbers, and state the size of each data set (depends on T032, T042, T050)
- [X] T085 Regenerate the references with `go run ./tools/docgen`, record the translations with `go run ./tools/check translated`, and update the status in `README.md` and `README.es.md` (depends on T079 to T084)
- [X] T086 Search logs, status, diagnostic bundle, events and process arguments of the storage tests for the test credentials in `internal/collector/secrets_storage_test.go` (FR-031)
- [X] T087 Run every fuzz target of this feature for 60 s on Linux and add findings as seeds under the `testdata/fuzz` directory of each package
- [X] T088 Run `collector-sustain` with `BENCH_SINK=postgres` for one hour, collector and database limited together to 2 CPUs and 4 GB; record drops, write queue and database write throughput in `docs/en/operations/capacity.md` (SC-004, SC-007)
- [X] T089 Run `go run ./tools/check`, all suites with `STRICT=1` on Linux, and the unit suite on Windows; compare with the three failures known before 003
- [X] T090 Run every section of [quickstart.md](./quickstart.md), correct it where it differs, and add a results table to `specs/003-storage-retention-archive/tasks.md` with each SC as measured, or as open with the reason (the full 30-day set of SC-002 stays open until the reference hardware runs it)

**Results** (2026-12-23, development machine: laptop processor of 2020, PostgreSQL 17 in a container)

| Criterion | Result | State |
|---|---|---|
| SC-001 size per call | 2,457 bytes for a typical call with indexes, 2,180 bytes for the golden mix, 20,000 calls each (limit 8 KB) | Met |
| SC-002 open a call | p95 8.6 ms with the day known, 21.2 ms without, with 331,395 calls in 30 days, 150,000 in the fullest (limit 200 ms) | Open: the full set of 2.4 million calls per day waits for the reference hardware |
| SC-003 drop a day | 188 ms for 200,000 calls, 468 MiB, no row deletes (limit 5 s) | Open: a day of 2.4 million calls was not measured; it needs about 7 GB |
| SC-004 writes and queue | 0.64 MB/s and a queue of at most 0.08 % over one hour, with 100,000 to 279,000 calls in the day (limits 6 MB/s and 10 %) | Met at that size; not measured late in a day of 2.4 million calls |
| SC-005 archive round trip | Equal rows and checksums on both engines (`internal/storage/archive`) | Met |
| SC-006 both modes | The contract tests and the golden stage pass on PostgreSQL and SQLite | Met |
| SC-007 one hour on 2 CPUs and 4 GB | 0 drops, at least 5,338 active calls, 179,191 calls stored, p99 live delay 994 ms; collector and database shared 2 CPUs and used less than 1.4 GB together. The benchmark's own subscriber missed 1 % of the live events | Met |
| SC-008 outage of 5 minutes | 16,000 calls, none missing, none repeated, queue at most 12 % full | Met |
| SC-009 full volume | On a volume of 10 GB, standalone: writes paused 0.09 % below the threshold and resumed 3.5 s after space was back. On one of 400 MB they paused 1.3 % below, because free space is measured every 10 s | Met on volumes of 10 GB or more, as the capacity page asks for |
| SC-010 restore | Standalone: restored by hand in an empty directory from the backup file alone. PostgreSQL: `TestBackupRestorePostgres` | Met; not repeated on a second machine |

The first one-hour run reported a p99 live delay of 10.4 s. The load generator sent calls by the monotonic clock and stamped them with the wall clock, which drifted apart by 0.17 s per minute in the virtual machine. It now uses one clock, and the second run is the one above.

The profiles `storage-size`, `storage-open`, `storage-retention` and `storage-outage` were run in phases 3 to 5 and not repeated here.

`make test` did not recognise files with the constraint `linux && integration`, reported that no integration tests exist and never ran them. It now runs them, each package in a network namespace of its own: 23 passed on Linux as root, none skipped.

Suites: unit passes on Windows; on Linux one test fails and one is skipped for lack of Chromium (`TestRepositorySite`, `TestMermaidInBrowser`), and one is skipped for lack of DuckDB. Storage passes with `STRICT=1`. The three checks that failed before 003 still do: `emails` (an old commit), `golden` (cases without review) and `govulncheck` (fixed in Go 1.27.5).

After 003 was merged: `govulncheck` passes with Go 1.27.5, `emails` passes with the address that GitHub uses for commits made on its website, and DuckDB 2.0.1 reads the archive (`TestIndependentReader`, and the query in `docs/en/administration/archive.md` on local files).

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (1)** → **Foundational (2)** → **US1 (3)** → **US2 (4)** → **US3 (5)**.
- **US4 (6)** needs US1 to US3, because the same tests run on the second backend.
- **US6 (7)** needs US4, because it covers both engines.
- **US5 (8)** needs US2 (states of a day), US4 (both engines) and the audit lock of US6 (T064).
- **Polish (9)** needs all stories. T079 and T080 can start after US3.

### Within Each User Story

- Tests are written first and fail before the implementation.
- Migrations before writer and reader, these before the service, the service before commands and benchmarks.
- `internal/cli/storage.go`, `internal/storage/postgres/days.go`, `internal/storage/maintain/maintain.go` and `tools/bench/storage.go` are touched by several tasks: one after another.

### Parallel Opportunities

- Setup: T001, T002 and T003.
- Foundational tests T005, T006, T007 and T008; then T017 beside the other implementation tasks.
- US1 tests T018 to T022; after T025, the writer (T026) and the reader (T027) are in different files.
- US2 tests T033 to T036; US3 tests T043 to T045, and T049 beside T046.
- US4 tests T051 to T054; the reader (T057) beside the writer (T056).
- US6 tests T059 to T062; US5 tests T068 to T072, and the client (T074) beside the rows (T075).
- Documentation T079 to T083.

## Parallel Example: User Story 1

```text
Task: "Contract tests on PostgreSQL in internal/storage/postgres/contract_test.go"
Task: "Migration tests in internal/storage/postgres/migrate_test.go"
Task: "Role tests in internal/storage/postgres/roles_test.go"
Task: "Golden stage in internal/storage/goldenstage/stage_test.go"

Then, after the migrations:
Task: "Writer in internal/storage/postgres/writer.go"
Task: "Reader in internal/storage/postgres/reader.go"
```

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Phases 1 and 2: codec, summary fields, interface, configuration.
2. Phase 3: PostgreSQL writer and reader, the collector uses them.
3. Stop and validate: golden calls equal after a round trip, bytes per call and open time measured.

The MVP has no retention: do not leave it running unattended before Phases 4 and 5.

### Incremental Delivery

1. US1: calls are stored and open again.
2. US2: old days leave as a whole.
3. US3: the disk is protected; the P1 scope is complete.
4. US4: the same on SQLite.
5. US6: backup and restore.
6. US5: archive and rehydration.
7. Polish: documentation, the one-hour run, gates.

## Notes

- [P] tasks touch different files and do not depend on incomplete tasks.
- Commit after each phase; the maintainer commits.
- PostgreSQL for the tests comes from the pinned container image (`make pull-test-images`) while Docker is running; without it, storage tests are reported as skipped.
- Tests use their own containers and databases, never one that is already running on the machine.
