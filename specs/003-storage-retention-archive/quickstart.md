# Quickstart: Validate Storage, Retention and Archive

Every section states what must be true afterwards. Contracts: [contracts/](./contracts/). Run on Linux from the repository root.

## Prerequisites

- The Go toolchain and module cache of 012 (`make doctor`).
- One PostgreSQL option of the test harness (`docs/en/testing/prerequisites.md`):

  ```bash
  sudo apt install postgresql && export AZTARN_PG_BIN=$(ls -d /usr/lib/postgresql/*/bin | tail -1)
  # or: make pull-test-images, with Docker or Podman running
  ```

- Without PostgreSQL, its half of the suite is reported as skipped; `STRICT=1` turns that into a failure.
- Archive tests bring their own S3 server. To use a real one, set `AZTARN_TEST_S3_ENDPOINT`, `_BUCKET`, `_ACCESS_KEY` and `_SECRET_KEY`.

## 1. Contract tests on both backends (SC-006)

```bash
STRICT=1 make test SUITES=storage
make test SUITES=unit,golden
```

Expected: the same test names pass for `postgres` and `sqlite`; every golden call read back equals its live version.

## 2. Roles (FR-007)

```bash
make test SUITES=storage RUN='Roles|Migrat'
```

Expected: the writer cannot read, change or drop call data, nor change the state of a day; the reader cannot write; migrations work with populated days and after an interruption.

## 3. Idempotency and outages (SC-008)

```bash
make test SUITES=storage RUN='Idempotent|Crash|Outage'
make bench-system BENCH_PROFILE=storage-outage
```

Expected: every call exactly once after cut connections, killed processes and 5 minutes without the database.

## 4. Retention and disk protection (SC-003, SC-009)

```bash
make test SUITES=storage RUN='Retention|Days|Disk|EarlyDrop'
make bench-system BENCH_PROFILE=storage-retention
```

Expected: only whole days disappear; writes pause at the threshold and resume within a minute; a day of 2.4 million calls is dropped in under 5 s.

## 5. Size and open time (SC-001, SC-002)

```bash
make bench-system BENCH_PROFILE=storage-size
make bench-system BENCH_PROFILE=storage-open
```

Expected: at most 8 KB per typical call; p95 under 200 ms. The report states the size of the data set used (research R-23).

## 6. The collector with the database (SC-004, SC-007)

```bash
BENCH_SINK=postgres AZTARN_BENCH_COLLECTOR_WINDOW_S=3600 make bench-system BENCH_PROFILE=collector-sustain
```

Run it as root. The profile limits only the collector. For SC-007 the database shares its CPUs: start a container of the pinned image with `--cpuset-cpus 0,1 --memory 2560m`, name it in `AZTARN_TEST_PG_DSN`, and run the benchmark with `taskset -c 2-7` where no systemd user manager answers, so that the collector is pinned to CPUs 0 and 1.

Expected: no drops in one hour; the write queue stays below 10 %. A shorter window is a smoke test and does not close SC-007.

## 7. Archive (SC-005)

```bash
make test SUITES=storage RUN='S3|Archive|Rehydrate'
```

Expected: write-only credentials are enough to archive; failed uploads leave the day not archived; a rehydrated day has the same rows and content checksum; an altered file is refused.

## 8. Backup and restore (SC-010)

```bash
make test SUITES=storage RUN='Backup|Restore'
```

Expected: a restored system equals the original; damaged files, wrong keys and populated targets are refused without changes.

## 9. By hand, standalone

```bash
make build
D=$(mktemp -d); mkdir -m 700 $D/state $D/data
cat > $D/standalone.yaml <<Y
agents: {listen: "127.0.0.1:9060", server_names: [collector.example.com]}
state: {dir: $D/state}
admin: {socket: $D/admin.sock}
timeouts: {close_grace: 1s}
hep:
  listen: {udp: "127.0.0.1:9064"}
  sources: [{name: replay, addresses: [127.0.0.1/32], no_key: true}]
storage: {sqlite: {dir: $D/data}}
Y
F="--standalone --config $D/standalone.yaml"
./build/aztarn standalone run --config $D/standalone.yaml &
./build/aztarn replay --hep udp://127.0.0.1:9064 --speed max --start-at $(date -u +%FT%TZ) testdata/golden/basic-call/capture.pcapng
sleep 8
./build/aztarn storage days $F
sqlite3 $D/data/calls-*.db 'SELECT hex(call_uuid) FROM call'     # the UUID; hyphens are optional
./build/aztarn storage call UUID $F
./build/aztarn backup --out $D/aztarn.tar.zst --with-calls $F
./build/aztarn restore --in $D/aztarn.tar.zst --verify-only $F
```

Expected: the call is stored after it closes and shows the ladder of the capture; the backup warns about its secrets and verifies. To restore as on a new host, stop the process, move `standalone.yaml`, `state` and `data` away, and run `restore` without `--verify-only`: the configuration, the state and the call are back.

## 10. Start without storage (FR-036)

Stop PostgreSQL and start the collector: it exits with 1 and AZ-1201 before it opens a port. Start PostgreSQL: the next attempt of the service manager works.
