# Research: Search and API

Decisions for [spec.md](./spec.md). Each has the decision, the reason and what was rejected. Numbers marked *measured* come from the development machine on 2026-12-23 (R-22 says how); numbers marked *estimate* do not.

## R-01. One parsed query, three uses (FR-001, FR-002, FR-018)

- **Decision**: Package `internal/query` turns the text into a tree. The same tree is compiled to SQL for PostgreSQL, compiled to SQL for SQLite, and evaluated in memory on a live call. A hand-written recursive-descent parser records the position of every token.
- **SQL**: A compiler per dialect writes only constants of the catalog (column names, operators) and numbered parameters. It has no function that accepts text for the statement, and a test compares every generated statement with an allow-list of tokens.
- **Rationale**: One tree is the only way in which live and stored calls can share a language (User Story 5) without two sets of rules.
- **Rejected**: A parser generator (a build dependency for a grammar of 20 rules); evaluating everything in Go (reads all rows).

## R-02. Absent values (FR-016)

- **Decision**: Three-valued logic, as SQL has: a comparison with an absent value is *unknown*, its negation too, and only *true* matches. `field:none` is the one test that is never unknown. The evaluator implements the same table explicitly.
- **Lists** (`ua`, `codec`): an absent list is unknown. `EXISTS` over an absent list gives *false* in both databases, so its negation would match; the compiler therefore guards every list test with the absence of the column.
- **Fields with two sides** follow the rule of lists: absent only when neither side is known. The compiler writes for every condition when it is true and when it is false, and never puts `NOT` around a comparison that can be NULL.
- **Consequence**: `-(ua:x code:486)` can match a call without User-Agent when its code is not 486, because the second condition decides alone. The reference page explains it.

## R-03. Text comparison (FR-001, FR-018)

- **Decision**: Text fields ignore case for the letters A to Z only, except `callid`, `from.raw` and `to.raw`, which compare exactly: a Call-ID distinguishes case, and the raw fields exist to find what was captured. PostgreSQL uses `lower(column COLLATE "C")`, SQLite `lower()`, Go an ASCII fold. "Contains" uses `position` and `instr`, not `LIKE`, so `%` and `_` need no escaping.
- **Rationale**: Case rules for other letters depend on the locale of the database and on its version, and the two modes would differ. SIP tokens are ASCII.

## R-04. Numbers (FR-001)

- **Decision**: A value of `from`, `to` or `number` made of digits, separators, a leading `+` and wildcards is compared with the stored digits. Exact values and prefixes use the digits column, suffixes the reversed one; both as a range of text (`>= '8888'` and `< '8889'`), which works with parameters whatever plan the database keeps. A wildcard at both ends tests every row of the range. Any other value is compared with the user part as text.
- **Measured**: the same prefix as a `LIKE` parameter took 264 ms under a generic plan, because the index cannot be used; as a range, 2 ms.
- **006**: its normalization rules change what is stored and how a value is prepared, not the language.

## R-05. How a search runs: steps from newest to oldest (FR-003, FR-005, FR-019)

- **Decision**: The range is cut into time steps, newest first. Each step is one short read-only statement over the days whose stored start times touch it, with the time that is left as its limit. A step counts only when it ended.
  - A query with an indexed condition starts with steps of one day.
  - Any other query starts with one hour, and the next step is made longer or shorter to take about 250 ms, between one minute and one day.
  - **Every** step has a limit of a fifth of the time that the search has when its turn comes (2 s without a wait). One that reaches it is discarded and tried again eight times shorter, down to one minute; the last try gets all the time that is left. From one day that takes four cuts, so a page always reaches the smallest step. The cursor carries the size of the step, so the next page does not begin again with long ones.
  - If no step of a page ends even so, it is refused with AZ-1309 and not answered with the same cursor.
  - A page first reads the start times of the stored days. No statement runs for time in which no call starts, so an exact number over 400 days of range costs only the days that are stored.
  - **A requester with a limit to nodes** gets that shortcut only from which days are stored, never from when their calls start: otherwise the number of pages, `complete_from`, the cursor and the time would tell that calls exist which this requester may not see. Its steps run over whole stored days, also where no call starts. Which days are stored is no secret: every answer states `oldest_stored`.
  - A day dropped before the first step ended makes the page read the days again, at most three times; later it ends the page as partial (`day_dropped`).
  - A page that is full exactly at the end of a step has a cursor, although the rest of the range may have no match. Looking for one more would read the rest of the range.
- **Why the limit applies to indexed searches too**: `code:200 ua:"zzz"` has an indexed condition that matches most of a day. With fixed steps of one day it would never finish one under load, and continuing would repeat it forever.
- **Why**: A single statement that is stopped says nothing about what it covered. With steps, a partial answer states exactly the range completely searched, and the cursor continues from there. A requester who leaves frees the database within one step.
- **Measured** with the product (profile `search`, 2026-12-23; first page at p95 of 100 searches, broad ones the slowest of 3):

  | Search over one day | PostgreSQL, 2.4 million calls | SQLite, 500,000 calls |
  |---|---|---|
  | Exact number | 11 ms | 2 ms |
  | Number ending in 4 digits | 30 ms | 9 ms |
  | The same on either side | 24 ms | 7 ms |
  | Number beginning with 8 digits | 19 ms | 8 ms |
  | Call-ID | 11 ms | 2 ms |
  | Source address (about 1,900 and 400 calls) | 52 ms | 33 ms |
  | Response code of 1 in 200 calls | 11 ms | 21 ms |
  | Frequent response code | 10 ms | 3 ms |
  | Node of 1 in 3 calls | 11 ms | 3 ms |
  | Node that never matches, whole day | 1.6 s | 1.2 s |
  | Duration that never matches, whole day | 0.8 s | 0.8 s |
  | User-Agent that never matches, whole day | 1.9 s | 1.3 s |
  | Exact number over 400 days, with a limit to a node | 13 ms | 3 ms |
  | Codec of most calls | 10 ms | 4 ms |
  | Every code but a frequent one | 9 ms | 3 ms |
  | Codec that never matches, whole day | 1.5 s | 1.1 s |
  | Port that never matches, whole day | 1.1 s | 0.9 s |
  | Calls without a node, whole day | 1.2 s | 0.9 s |
  | Node outside the limit of the requester, whole day | 1.4 s | 1.2 s |
  | User-Agent beginning with a text that no element begins with, but lists contain, whole day | 5.0 s | 2.1 s |

  With a timeout of 1 s and three broad searches at a time, a search ended at most 0.11 s after its limit. The same conditions as in R-22 apply: a development machine, a warm cache and no calls arriving. Before the product existed, `unnest` over the User-Agents took 11 s for the day, and testing the list as text first 2.6 s.

- **The quick test for lists stays**: "Contains" on a list first tests the whole list as text and only then its elements. Its worst case is a text that is in the lists, but not where the condition asks for it: both tests run on every call, and the day takes 5.0 s in PostgreSQL and 2.1 s in SQLite instead of 1.9 s and 1.3 s. That is still one page. In the usual case of a text that is nowhere, it saves the test of the elements.
- **What it changes**: Seven days of a broad search without matches would take about 13 s, so it ends as partial at 10 s and can continue. That is the behavior FR-003 asks for.
- **A day dropped during a step**: the transaction still lists the day while PostgreSQL silently reads the others. After the statement the table of every chosen day is looked up in the present state; one that is gone or being detached gives `ErrDayDropped`.
- **Rejected**: A server-side cursor kept open between pages (holds a connection and a snapshot per reader); counting all matches (a total is never given; the answer says whether there are more).

## R-06. No new index at first (Principle V)

- **Decision**: 004 adds no index. The indexes of 003 cover numbers, Call-ID, addresses, code, trunk and tenant. Node, User-Agent, codec, port, duration and the others are filters over time steps, and the catalog says so (`indexed: false`).
- **Rationale**: One day has 1.1 GB of rows and 814 MB of indexes *(measured)*. Each further index costs writing on every call, and a filter that matches often already answers in milliseconds.
- **Trunk and tenant** have an index over the text as it is stored, which a comparison that ignores case cannot use. They are not measured yet, so their catalog entry says `indexed: false`; 006 and 008 decide between an index over the folded text and an exact comparison.
- **Revisit** when a measured installation searches rare values of one of these fields often.

## R-07. SQLite chooses the wrong index, so the program chooses (FR-018)

- **Measured** (one file of a million calls): for a number suffix SQLite walks the start times and takes 904 ms; with the number index, 37 ms. For a frequent response code it does the opposite and takes 2.2 s.
- **With the choice made by the program** (one file of 500,000 calls, profile `search`): a number suffix takes 9 ms at p95 and a frequent response code 3 ms.
- **Decision**: In SQLite, before a step with indexed conditions, a probe counts at most 2,000 entries of each index that could lead. The smallest under that limit leads the search: its row numbers are selected with `INDEXED BY`, one index per side or branch of an `OR`, and the rest is tested on those rows. Otherwise the start times do. PostgreSQL chose well in every case and is left alone.
- **Rejected**: `ANALYZE` on each file (statistics would not know today's file, and the choice would change with them).

## R-08. Cursor (FR-014)

- **Decision**: An opaque text with a format version, the absolute range, the position (start time and call UUID, or the end of the last complete step), the step size and a fingerprint of the query, the range, the endpoint and the token. It ends with an HMAC-SHA-256 over all of it. Another query, range or token, or a cursor that this collector did not issue, gets AZ-1306.
- **Why signed**: a search is recorded with its first page (FR-030). With a cursor that anybody can compute, a token could start at a second page and search without a record. Permissions and nodes are applied again on every page in any case.
- **Key**: 32 random bytes in `cursor.key` in the state directory, created at the first start. A restart keeps cursors valid; a restore over the installation can end them.
- **Relative ranges** become absolute on the first page and stay so, so pages do not move while calls arrive.

## R-09. Bounds on simultaneous searches (FR-019, SC-006)

- **Decision**: 3 searches at a time and 2 per token. A search waits at most 2 s for its turn and is then refused with the time to wait. The wait is part of the search timeout, so SC-006 holds from the moment of the request. The limit must be below `storage.postgres.reader_connections` (4), which leaves one connection to open calls; the configuration is refused otherwise, so `reader_connections` must be at least 2 while the API is enabled. SQLite has 4 fixed readers, so the limit there is 3. Deep searches have a reader of their own in both.
- The search timeout (10 s) replaces `storage.read_timeout` for searches only.

## R-10. Opening a call, wherever it is (FR-020)

- **Decision**: The call is looked for in the live index, then in the write queue, then in storage, which is the way it moves, so it is never missed between two of them. The live index gives it up only after the queue has it.
  - Live: the shard that owns the call copies it between two messages. One copy at a time per shard, 4 waiting.
  - Queue: the record already holds the encoded detail. The queue keeps the position of each waiting call and late addition, so a full queue is not read through.
  - Storage: late additions that still wait in the queue are added to the stored ones.
  - The duration of a call in progress is absent.
- **Rejected**: Retrying storage for a while on every unknown call (slow answers for every wrong address, and a difference in time that reveals something).

## R-11. Counts per minute (FR-005, FR-021)

- **Decision**: A new read, `SumAggregates`, groups in the database by time step and by the stored dimensions. It goes from newest to oldest by day like a search and can be partial. At most 1,500 time steps and 100 groups; the calls of further groups are added into one marked `other`. Too many steps is refused with the shortest step that fits.
- **Steps** are counted from the start of each day in the time zone of the request, so a day of 23 or 25 hours has fewer or more steps, and the last one of a day can be shorter. The range is widened to whole minutes, because a minute cannot be divided.
- **Reads** start with at most a day of steps, double while they are fast, and are cut when they reach their part of the time. What was added is valid, and `complete_from` tells how far it goes. When nothing could be added the answer is AZ-1309.
- **Groups** are chosen first, as the 100 largest of the whole range. When that takes too long, they are those of its newest part. Choosing them again in each read would mix different groups in one answer.
- Counts wait for a turn and end in the same time as searches (`search.*`).
- **One call, one node**: 002 counts a call once, under the node that observed it first. A filter by node, and a token limited to nodes, therefore count fewer calls than a search with the same nodes finds. The answer says `counted_by: first_node`, and the guide explains it. Counting per observing node would add the same call several times to every total.
- **Rejected**: Adding pages of rows in Go (a month has millions of rows).

## R-12. Deep search: one worker with a time budget (FR-007, FR-023, SC-003)

- **Decision**: One goroutine serves all jobs in turns, a batch of up to 200 calls each. After each batch it rests, so that its busy time stays under the configured share. **All** the time of a batch counts as busy, including the wait for the database, because the database works on the same server during it. A share above one core adds workers, four at most.
- **Rationale**: Processor time per goroutine cannot be read in Go, and the use by the database is invisible to the collector. Counting elapsed time never exceeds the share; it can only stay below it.
- **Keeping the share**: a turn on a job ends after 200 ms, or with the call or the read in progress. The worker then rests until the busy time of any 10 s, the next turn included, fits in the share.
- **Finding the calls**: the search of the query runs in steps from the newest call to the oldest. A step that takes over a second is cut and tried with an eighth of its time; steps then grow slowly again.
- **Reading**: over database connections of its own, which end when no job is left, without parallel query workers, so it never takes the turn of a search and one batch keeps at most one processor busy. A read rate limit (32 MiB/s) stands in for I/O priority, which neither database lets a reader lower.
- **Pause**: when the write queue is above 10 % or something was dropped in the last 30 s because there was no room for it: calls over the write queue or over the active calls, messages over the queue of HEP, batches that an agent could not send. Other drops, such as malformed packets, do not change with a pause. It goes on after 10 s below half of that.
- **Speed**, *measured* for a call of 28 observations (12 KB of SIP): 30 µs to decompress, 66 µs with decoding. With the database (profile `deep-search`, SQLite, 100,000 short calls of 1.4 KB of compressed detail, warm cache): 0.06 to 0.13 ms per call between runs, so 2.4 million such calls take 5 to 11 minutes at half a core. Calls with more messages take longer. PostgreSQL, with 300,000 calls: 0.09 ms per call, about 7 minutes for 2.4 million.
- **Rows of the search**: only UUID, day, start and nodes. Reading every column of a call took longer than reading its detail.

## R-13. Matching (FR-006, FR-022)

- **Decision**: Go's `regexp`, whose time is linear, and a folded search for plain text.
- **Measured** over 6 KB: a regular expression that ignores case takes 352 µs, a plain folded search 2 µs. Whole days with the first would not end within 30 minutes.
- **Therefore** a block is first tested, decompressed but not decoded, for a literal that every match must contain. For an expression it is taken from its syntax tree. A block without it is done. Expressions without such a literal are accepted and slow; the job says so when it is created.
- **Exactness**: Go also folds two letters outside ASCII onto `k` and `s`. A block that contains either skips the quick test.
- **Headers** are matched on parsed messages: repeated, compact and folded forms count. There the quick test also uses the name of the header, for headers without a compact form, and the longest part of the text without white space, because a folded line may be at any space.
- **Cost of the quick test**: it looks for the least frequent byte of the text. *Measured* over 9 KB: 1.7 GB/s, against 9 MB/s for the expression.
- All conditions of a job (text, header, method, code) must hold in the same message.

## R-14. Jobs survive a restart, but do not go on (FR-008, FR-024, User Story 4)

- **Decision**: One directory per job in the state directory: a small state file and an append-only file of matches. At start, a job that was running or queued becomes `interrupted`. Files are deleted when the job expires. At most 100 jobs and 256 MiB are kept; the oldest finished one goes first. A job that would still go over the space stops (`max_space`).
- They are temporary, so backups leave them out (FR-033).
- A match keeps the call, the message and up to 256 bytes around it. Reading matches applies the permissions of the reader at that moment.
- "Permission to manage jobs" is `manage settings` together with `deep search`, because 008 has no separate name for it.
- **Deep search needs `view raw SIP`** (FR-035): without it, trying texts one after another would tell what the messages contain. The built-in roles of 008 already have both or neither.

## R-15. Live calls (FR-015, SC-009)

- **Decision**: The `Filter` of 002 is replaced by a compiled query over the index row, and `Scope` is supplied by the access decision. The live fields are those the row has.
- **A call that stops matching** (it changes state, for example) must leave the subscriber's list. Each event carries the row before and after; if only the first matched, the subscriber gets `call_left`. This needs no memory per subscriber.
- **Reconnection**: a new stream always starts with the current calls. If the client names the last event it saw, a `gap` event comes first.
- Heartbeat every 15 s, 10 s to write an event, at most one hour per stream, then `end` and the client connects again.
- **No gap at the start**: the subscription begins before the current calls are read. What both contain is told apart by the number of the event and the revision of the row, so nothing is missing and nothing comes twice.
- **Cost**: subscribers share an event, its values for the query and its JSON. A stream that sent events collects those of the next 50 ms, and a quiet one sends at once.
- **Ring**: 8,192 events instead of 1,024. With 5,000 calls whose counters change every second, a burst filled the ring of a subscriber without a query, which then lost 5 to 6 % of the events. A place takes 16 bytes. A gap no longer pushes out other events.
- **One event per call and second**: messages and counters of the same second were two events in 002.
- **Source and destination** of the row are those of a stored call (the last receiver, not the first), so that `dst:` finds the same call before and after it closes.
- **A token that ends** while its stream opens: the stream is counted first and the token looked at again, so one of the two sees the other.

## R-16. HTTP API (FR-010, FR-013, FR-028)

- **Decision**: `net/http` with its own listener, `127.0.0.1:9063` by default, apart from health and metrics. JSON is written as a stream.
- One table declares each endpoint: method, path, permission, whether a token with nodes may use it, rate class, limits, request and answer types, and whether it leaves an access record. Router, access check, metrics, OpenAPI document and authorization tests are derived from it. Nothing else can register a path.
- **Answers**: `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'`, no CORS headers.
- An endpoint that does not declare who may use it stops the start of the API, and an action that it does not declare cannot be recorded.
- **An answer that began** and cannot be finished is cut at the connection, so that no client takes it for a whole one.
- **Compression** with the fastest level, from 1,400 bytes: less fits in one packet. The writers are used again, because each takes more than 1 MB.
- What the HTTP layer refuses before there is a request (a header over its size, a line that is not HTTP) has its own short text and not the structure of our errors.
- **Raw SIP** is a JSON string when it is valid UTF-8, and base64 otherwise; a field says which.

## R-17. OpenAPI (FR-011, SC-004)

- **Decision**: Generated from the endpoint table (`api.Describe`), the Go types and their comments, committed as `internal/api/openapi.json`, embedded and served. The generator is `tools/docgen/gen/api.go`, not a part of the binary, because it reads the source. A field comment is therefore a public description. `make check` fails when the document differs. Version 3.0.3, which client generators support best. The reference page is generated from it (`docgen:api`, already foreseen in `docs/map.yaml`).
- Tests check every real answer against its schema with a small checker of our own (`internal/testkit/openapi`). An answer field that the document does not name is an error there.
- **Known values** of a text are in its description and not an `enum`: a later version can add some, and generated clients refuse what an `enum` does not list.
- **Compatibility** (FR-029): a test compares the document with `internal/api/testdata/openapi-baseline.json`, the one of the last release, and refuses removed or changed fields, a value that can newly be null or absent, and a parameter or body field that is newly required. Texts may change. The baseline is replaced by the new document in the commit of a release, never to make the test pass. Until the first release it is the document of 004.
- **Rejected**: A handwritten document with a test (the test would need the same table); a framework (dependencies for what 200 lines do).

## R-18. Tokens (FR-034 to FR-037)

- **Decision**: `aztapi_<id>_<secret>`: 8 bytes of public ID and 32 random bytes. The SHA-256 of the secret is stored, which is enough for a random secret of that size, and compared in constant time. `aztarn collector api-token create | list | revoke` works through the admin socket, for root, with the audit written before the action as for enrollment tokens.
- Both parts are written in hexadecimal, so the text has a fixed form that a search in files or logs can find.
- **Records**: a revoked token is kept until its original expiry, at least 90 days after its end, because a restored backup could otherwise bring it back valid. At 1,000 records the oldest expired ones go first and then the oldest revoked ones. An expired token can still be revoked. A token file that cannot be read stops the start of the collector; a damaged file of last uses is ignored.
- **The ID in `revoke`** can be the whole token by mistake. The audit then has no target, so that no secret reaches it.
- **Revocation** is immediate, because the running collector applies it and holds the list in memory. Streams and jobs of the token end through the same call; a sweep every second covers expiry.
- **Last use** is kept in memory and written every 5 minutes to a file of its own, so that reading never rewrites the file with the hashes. After a crash it can be 5 minutes old.
- **A restore over an installation** (`--replace`) reads its token file first and marks as revoked every restored token that was revoked there. Revocations of tokens that the backup does not have are kept too, because a later restore of another backup could bring those back. The joined file replaces the previous one before anything else of the state directory changes. A token file that cannot be read stops the restore while nothing has changed.
> **Changed by 005** ([R-06](../005-web-ui/research.md#r-06-renewing-a-token-fr-032-fr-033-sc-012)): those tokens now come back expired and need a renewal.

- **A restore on a new server** cannot know what was revoked since the backup: those tokens are valid again. `aztarn restore` names how many valid API tokens came back and how to revoke them; the page on backups repeats it.

## R-19. One access decision (FR-026, FR-035)

- **Decision**: `internal/access` answers one question: may this identity do this, and with which data. The answer carries a `Scope`, and the reading functions require one, so code that forgets it does not compile. 008 adds other identities and scopes there.
- A scope of nodes becomes one more condition of every statement (`nodes` has one of them), a check on opened calls and a filter in the live hub.
- A call outside the scope gives the same 404 as an unknown one, after the same reads.
- Status, events, storage, enrollment and revocation of nodes describe the whole installation, so a token limited to nodes cannot use them.

## R-20. Network exposure and rate limits (FR-012, FR-027)

- **Decision**: A listener that is not on the local host needs `api.tls.cert_file` and `key_file`, or `api.trusted_proxies`. With only proxies declared, connections from any other address are closed, and the proxy must state that its client used HTTPS.
- The certificate is looked at every minute and on `SIGHUP`. A pair that does not load leaves the previous one in use and raises AZ-1311. The two files are not replaced at the same moment, so the event waits for the next look, a minute later, except on `SIGHUP`. At the start such a pair is an error. TLS 1.2 or newer.
- **Whether the API encrypts** is decided when it starts. A reload that removes the certificate keeps the previous one until a restart. A listener without a certificate accepts only the declared proxies, or only this host when none is declared, whatever a reload brings.
- AZ-1312 is raised once at 14 days and once after the end, for each certificate.
- The client address is the last one in `X-Forwarded-For` that is not a declared proxy. The last value of `X-Forwarded-Proto` must be `https`; otherwise the request is refused with AZ-1310.
- **Rates**: 20 requests per second and token with bursts of 60, and 100 per address. Failed authentications: 10 per minute and address. A token is checked before the limit of failures applies, which costs one hash, and failures do not count for the rate of the address, so failures from a shared address do not lock out valid tokens. The limit of the token is checked before that of the address, and a request that it refuses does not count for the address.

## R-21. Access record (FR-030)

- **Decision**: Files of JSON lines beside the audit, chained like it, one per UTC day and per 16 MiB, 90 days and 256 MiB. Whole files are deleted, never the one in use; the event names the period lost. Audit and access record share the chain in `internal/chain`.
- **The chain after a deletion** begins with what the first file that is left says of the line before it. A changed line or a missing file in between shows; that the oldest ones are gone cannot be told from a deletion by age.
- **After a stop of the machine** a line can be incomplete. Every start begins a new file, the chain goes on from the last complete line, and the check passes over the incomplete one. The same applies after a write that failed: what was written of the line is taken back, or a new file begins.
- **A clock that goes back** does not open a file of an earlier day: the order of the files is that of the chain.
- The record is written before the answer. It is forced to disk once per second and not per record: a synchronous write per search costs more than the search. A power failure can lose the last second; a crash of the collector loses nothing. Administrative actions keep their immediate write.
- **Which reads**: also `GET /live/calls`, which is a search, and the matches of a deep search, which contain raw SIP. Each first page is one record.
- **A restore over an installation** sets the access record aside as `access-replaced-TIME`, as 003 does with the audit. Without this it would be deleted with the rest of the state directory. Later restores and backups keep it; the retention does not apply to it.
- **A backup** reads each file up to the last whole record at its size when the state directory was listed, and leaves out a file that the retention deleted in between. It does not wait for a pause, because every search writes.
- **Access failures**: the first of an address in a minute is recorded, the others are counted and written as one record when the minute ends. At most 10,000 addresses at a time, the rest under one entry. IPv6 addresses count by their block of 64 bits, because one host can use all of them. A stop of the collector writes what was counted.
- **Rejected**: The audit files (they refuse when full, and many searches would block revoking a node); the call database (its reader cannot write, FR-033).

## R-22. Tests, benchmarks and what this machine can prove

- **Decision**:
  - *Correctness* (SC-007): the expected results are computed by a separate, plain reference in the tests, not by the evaluator, so that a shared mistake shows. Random queries also compare evaluator, PostgreSQL and SQLite with each other.
  - *Security* (SC-005, SC-010): fuzzing of parser, cursor and time range; a corpus of SQL injection; the authorization matrix generated from the endpoint table.
  - *Benchmarks*: `search` (SC-001, SC-002, SC-006), `deep-search` (SC-003), `api-open` (SC-008) and `live-api` (SC-009), with budgets.
- **Data**: `search` loads one full day of 2.4 million rows without detail (2 GB, about a minute). Thirty such days need more disk than this machine has free with detail. A search of one day reads the partitions of that day, so the number of days matters only for exact numbers over every day. The 30 days stay open until the reference hardware runs them, as in 003.
- **Opening through the API** (`api-open`, SC-008): a real collector over the data of `storage-open`, asked over HTTP one call at a time, with the raw SIP, the check of the token and the access record. With 331,395 calls in 30 days, 150,000 of them in the fullest (789 MiB), 1,000 calls chosen at random took 18.1 ms at p50, 25.9 ms at p95 and 31.4 ms at p99, with 16 KB each. 003 measured 21.2 ms at p95 for the storage alone when the day is not known, on data of the same size, so the storage takes most of it. The day of 2.4 million calls stays open until the reference hardware runs it, as in 003.
- **Live events through the API** (`live-api`, SC-009): the load of `collector-sustain` (more than 5,000 calls, 50 new ones per second, each on two nodes) with 100 subscribers of 25 tokens: 20 without a query, the others with nodes, a number suffix, a state or a block. In 60 s they got 11.5 million events of 558 bytes and lost none. From the capture of a message to the subscriber, without the steps of the clock (next points): 0.81 s at p50, 1.39 s at p95 and 1.48 s at p99. Up to two seconds of it are the batch of the agent and the coalescing per call, one second each. The collector used 50 to 73 % of one core and 324 to 353 MiB at the peak; without these subscribers, 26 % and 276 MiB.
- **Deep searches** (`deep-search`, SC-003), SQLite on this development machine: 100,000 calls in a day, 50 new short calls per second arriving through the router, indexed searches in turns of 20 s without and with a deep search. At most 49.3 % of a processor over 10 s; the p95 of the searches went from 4.3 to 4.7 ms (+9 %); 0 drops. Before, each search beside a deep search opened the file again, and its p95 grew by 70 %: a file now keeps two idle connections, for five minutes. The calls that arrive are short, not the 5,000 at a time of 003 SC-007, so that part of SC-003 stays open until the reference hardware runs it. PostgreSQL in a container on the same machine, with 300,000 calls (701 MiB): at most 49.6 % of a processor over 10 s; the p95 of the searches was 16.7 ms without and 15.6 ms with a deep search, so no increase; 0 drops.
- **Steps of the clock**: the clock of the virtual machine of this development machine is set forward by 1.1 s and then by 2.05 s about every 28 s. Each time the events under way look that much older, and the synthetic agents send what falls into the step at once. With that, `live-api` gives 2.5 s at p95 and 3.6 s at p99. The benchmark therefore compares the wall clock with the monotonic one and leaves out of a delay the time that did not pass; it reports the number of steps and also the delays with them. Without the steps: `live-api` as above, and for `collector-sustain` 0.50 s at p95 and 1.05 s at p99, so `live.latency` holds. On a host without steps both ways give the same.
- **Everything together** (`TestSearchLoad`, SQLite, 1 processor for the shards): 250 calls per second for 20 s beside 9 loops of searches of 3 tokens, 3 live streams and 80 deep searches one after another. No drop, the write queue at most 0.22 % full, the slowest search 16 ms, deep searches 30 % of a processor, and every call in the streams.
- **How the first numbers were taken** (those not marked with the profile `search`): PostgreSQL 17 in a container with 2 processors, 2.5 GB of memory and 512 MB of shared buffers, warm cache, one search at a time, no ingest at the same time. SQLite 3.38 through Python, not the driver of the product. They show the order of magnitude and guide the design; they do not close SC-001 or SC-002.

## R-23. Dependencies and size (Principles VII and XII)

- **Decision**: No new module. HTTP, TLS, JSON and regular expressions come from the standard library. `time/tzdata` is embedded (about 450 KB), because hosts and containers may lack the time zone files that ranges need.
- The agent must not import the new packages; a test checks its import graph. The growth of the binary is recorded here when it is done (it adds to the open point of 001 T110). Before this feature the Linux amd64 binary (`-trimpath`, `-s -w`, without cgo) has 27,984,032 bytes; with it, 29,946,016 (+1.96 MB, 7 %).

## R-24. Traffic outside calls and `method` (FR-001, FR-010)

- **Decision**: A stored call has no method of its own: its messages do. The catalog therefore says **where** each field works: stored calls, live calls, transactions outside calls, deep search. `method:` works for transactions, and in a deep search limits the message. In a normal search it is refused with that explanation, as `header:` is.
- Transactions are listed with the same language, steps and cursors, over their own columns. 003 keeps from when to when the calls of a day start, but not for transactions, and a late one can be stored under another day. Their search therefore goes by the stored days and skips only what was dropped.
