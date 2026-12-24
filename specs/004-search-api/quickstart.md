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

Start a standalone collector and replay a call as in [003, section 9](../003-storage-retention-archive/quickstart.md#9-by-hand-standalone). The commands `aztarn collector` need its socket, `--socket $D/admin.sock`. Wait until the call has ended and its minute is over, then:

```bash
sudo aztarn collector api-token create --name try --permission calls.view --permission calls.view_raw --permission deep_search --permission settings.manage
read -rs AZ_TOKEN; export AZ_TOKEN      # paste it; it does not enter the shell history
api() { curl -sS -H @<(echo "Authorization: Bearer $AZ_TOKEN") "$@"; }
api -G http://127.0.0.1:9063/api/v1/calls --data-urlencode 'q=to:*0002' -d last=24h
api http://127.0.0.1:9063/api/v1/calls/CALL_UUID
api -G http://127.0.0.1:9063/api/v1/aggregates/calls -d last=24h -d step=1h -d by=outcome
```

Expected: the calls newest first with their absolute range; the messages in order; counts per hour, which include a minute about 15 seconds after it is over. `q=to:` answers 400 with the position. Without the token every address answers 401, except `/version` and `/openapi.json`.

## 4. Live calls (User Story 5)

```bash
api -N -G http://127.0.0.1:9063/api/v1/live/events --data-urlencode 'q=node:replay/0'
```

Expected: the current calls, `ready`, then changes, at most one per call and second. `q=duration:>1m` is refused with the reason.

## 5. Tokens and access (SC-010, SC-012)

```bash
make test SUITES=unit,integration RUN='Access|Token|Matrix|AccessLog'
sudo aztarn collector api-token list
sudo aztarn collector api-token revoke TOKEN_ID
sudo aztarn collector access-record verify --config $D/standalone.yaml --standalone
```

Expected: the matrix covers every endpoint of the table; the open stream of section 4 ends within 5 s of the revocation; the next request gets 401; with a full disk, searches are refused with AZ-1341 and the audit is untouched. The access record verifies; after changing a line with an editor, the command names that line and exits with 1.

## 6. Deep search (User Story 4, SC-003)

```bash
api -X POST http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' \
  -d '{"query":"to:*0002","last":"24h","text":"INVITE"}'
make test SUITES=integration RUN=APIGuides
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

## 9. Saved searches (User Story 6)

Before the revocation of section 5:

```bash
api http://127.0.0.1:9063/api/v1/saved-searches -H 'Content-Type: application/json' -d '{"name":"mine","query":"to:*0002","last":"24h","shared":true}'
api -G http://127.0.0.1:9063/api/v1/calls -d saved=SAVED_ID
make test SUITES=unit RUN='Saved|EndOfTheOwner|AnotherVersion'
```

Expected: the search runs with the permissions of the token that asks. After its token is revoked, a shared search stays and a private one is gone.

## 10. Together, under load (SC-003, SC-006)

```bash
make test SUITES=integration RUN=SearchLoad
```

Expected: while 250 calls per second arrive, searches, live streams and deep searches work together. Nothing is dropped, every call reaches the streams, and every search ends within its time limit plus one second.

## 11. A client from the document (SC-004)

```bash
docker run --rm -v "$PWD/build/client:/w" -v "$PWD/internal/api/openapi.json:/openapi.json:ro" openapitools/openapi-generator-cli generate -i /openapi.json -g go -o /w --additional-properties=packageName=aztarnclient,withGoMod=true
(cd build/client && GOFLAGS=-mod=mod go vet .)
```

Expected: the client compiles. With a token it reads calls, runs searches and saves them.

## 12. Documents in step (SC-004)

```bash
go run ./tools/docgen && git diff --exit-code docs internal/api/openapi.json
make check
```

Expected: no difference.
