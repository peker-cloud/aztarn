# Quickstart: Validate Search and API

Every section states what must be true afterwards. Contracts: [contracts/](./contracts/). Run on Linux from the repository root; the test database is that of [003](../003-storage-retention-archive/quickstart.md#prerequisites).

## 1. Query language (FR-001, FR-002, FR-016, FR-017)

```bash
make test SUITES=unit RUN='Query|Catalog|Compile'
make fuzz FUZZ=Query
```

Expected: every example of the reference page parses; each mistake gives its position; no statement contains user text; the fuzz target ends without findings (SC-005).

## 2. The same results everywhere (SC-007)

```bash
STRICT=1 make test SUITES=storage RUN='Search|Sum|Transactions'
```

Expected: for every field and combination, PostgreSQL, SQLite and the evaluator equal the reference; pages neither repeat nor lose a call while others are written.

## 3. A search by hand (User Stories 1 to 3)

Start a standalone collector with traffic as in [003](../003-storage-retention-archive/quickstart.md), then:

```bash
sudo aztarn collector api-token create --name try --permission calls.view --permission calls.view_raw --permission deep_search
read -rs AZ_TOKEN; export AZ_TOKEN      # paste it; it does not enter the shell history
api() { curl -sS -H @<(echo "Authorization: Bearer $AZ_TOKEN") "$@"; }
api -G http://127.0.0.1:9063/api/v1/calls --data-urlencode 'q=to:*8888' -d last=24h
api http://127.0.0.1:9063/api/v1/calls/CALL_UUID
api -G http://127.0.0.1:9063/api/v1/aggregates/calls -d last=24h -d step=1h -d by=outcome
```

Expected: the calls newest first with their absolute range; the messages in order; counts per hour. `q=to:` answers 400 with the position. Without the token every address answers 401, except `/version` and `/openapi.json`.

## 4. Live calls (User Story 5)

```bash
api -N -G http://127.0.0.1:9063/api/v1/live/events --data-urlencode 'q=node:sbc-1'
```

Expected: the current calls, `ready`, then changes, at most one per call and second. `q=duration:>1m` is refused with the reason.

## 5. Tokens and access (SC-010, SC-012)

```bash
make test SUITES=unit,integration RUN='Access|Token|Matrix|AccessLog'
sudo aztarn collector api-token list
sudo aztarn collector api-token revoke TOKEN_ID
```

Expected: the matrix covers every endpoint of the table; the open stream of section 4 ends within 5 s of the revocation; the next request gets 401; with a full disk, searches are refused with AZ-1341 and the audit is untouched.

## 6. Deep search (User Story 4, SC-003)

```bash
api -X POST http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' \
  -d '{"query":"to:*8888","last":"24h","header":"X-Campaign","text":"7731"}'
make test SUITES=integration RUN=DeepSearch
make bench-system BENCH_PROFILE=deep-search
```

Expected: progress and matches while it runs; cancelled within one second; paused while the write queue fills; interrupted after a restart; the processor share is respected over every 10 seconds.

## 7. Network (FR-027)

```bash
AZTARN_COLLECTOR_API_LISTEN=192.0.2.5:9063 aztarn collector --check-config
```

Expected: refused with AZ-1310. With a certificate it is accepted, and a renewed one is used within a minute without a restart.

## 8. Speed (SC-001, SC-002, SC-006, SC-008, SC-009)

```bash
make bench-system BENCH_PROFILE=search
make bench-system BENCH_PROFILE=api-open
make bench-system BENCH_PROFILE=live-api
```

Expected: the budgets of `bench/budgets.yaml`. The report states the size of the data set: one full day here, 30 days on the reference hardware (research R-22).

## 9. Documents in step (SC-004)

```bash
go run ./tools/docgen && git diff --exit-code docs internal/api/openapi.json
make check
```

Expected: no difference.
