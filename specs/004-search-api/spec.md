# Feature Specification: Search and API

**Feature Branch**: `004-search-api`
**Created**: 2026-12-19
**Status**: Draft (revised 2026-12-23)
**Input**: Fast, bounded search over calls by any meaningful field, a background deep search inside raw SIP, saved searches, and a complete, documented REST API that exposes everything the web UI can do.

## Context

Search is where existing tools fail: unbounded queries over raw messages exhaust CPU and memory and time out. Aztarn searches call summary rows only, always within a time range, with pagination and timeouts (Principles III and V). Free text inside raw SIP is an explicit background job.

The collector already receives calls (002) and stores them (003), but nobody can look for a call yet: 003 only reads one by its internal ID or lists a time range. This feature adds the search, and the API that the web UI (005) and scripts use. It is the first part of Aztarn that people reach over the network to read calls.

Some searchable values are produced by later features: trunks, normalized numbers, quality metrics and findings (006), correlation groups (007) and tenants (008). The search language defines their fields now, so that queries do not change later, and says when a value is not measured yet (FR-016).

Related specifications: 002 (live events and the index of active calls), 003 (storage and its reading interface), 005 (web UI), 006 (metrics, findings, trunks, normalization), 007 (correlation groups), 008 (users, permissions, scopes, tokens and audit), 009 (alerts that use saved searches), 010 (exports from search results), 012 (security tests and benchmarks), 013 (cases that use saved searches).

## Clarifications

### Session 2026-12-23

- Q: Users, roles and tokens belong to spec 008, which is not built yet. How is the API protected until then? → A: This feature provides basic API tokens, created on the server with a command, each with its permissions, optional node limits and an expiry. Spec 008 later adds users, roles, SSO and sessions on top, and existing tokens keep working (decision D18).
- Q: What happens to the record of who searched for what when its storage fills up? → A: Searches and readings of calls go to an access record separate from the audit of administrative actions, kept 90 days by default and limited in size. When it is full the oldest entries are deleted and that is reported. A search is refused only if its record cannot be written at all.
- Q: What is the longest time range someone can choose for a broad search? → A: 7 days by default, configurable. Exact numbers and Call-IDs can be searched over every stored day. Without a range, the last hour is searched.
- Q: How much of the server may deep searches use while they run? → A: Half of one processor core by default for all of them together, configurable. They still pause when the collector is under pressure.
- Q: Who provides the encrypted connection when the API is opened to other computers? → A: Either the collector, with a certificate that the operator provides, or a reverse proxy declared in the configuration. Without one of the two, the API does not open to the network. The collector does not create its own certificate.
- Q: How much of a call does a token limited to one node see, when other nodes observed it too? → A: The whole call, if at least one of its nodes observed it: half a call flow can mislead. Keeping customers apart is the purpose of tenants (008), not of node limits.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Find a call in seconds (Priority: P1)

A support engineer receives a complaint about a call to a number ending in 8888 around 15:40 yesterday. They search `to:*8888` with a 30-minute range, get the matching calls in well under a second, and open one to read its messages.

**Why this priority**: Finding a specific call is the most frequent task.

**Independent Test**: Load 30 days at 2.4 million calls/day; run a battery of typical queries; verify correctness and p95 latency.

**Acceptance Scenarios**:

1. **Given** a time range and a number with a leading or trailing wildcard, **When** the search runs, **Then** matching calls are returned sorted by start time (newest first) with cursor pagination.
2. **Given** a search without a time range, **When** it is submitted, **Then** the default range (configurable, last hour) is applied and stated in the answer.
3. **Given** a query that would exceed the server timeout, **When** it runs, **Then** it stops at the timeout and returns the calls found so far, flagged as partial, with the time range that was completely searched and a suggestion to narrow the range.
4. **Given** a call in the results, **When** the engineer opens it, **Then** they get its summary, its messages in causal order as captured, its measurements, and every clock correction with its source and size.
5. **Given** a call whose detail expired, was too large or cannot be read, **When** it is opened, **Then** the summary is returned with the reason the detail is absent.
6. **Given** new calls are stored while the engineer moves through the pages, **When** they ask for the next page, **Then** no call is repeated and none that was in the range at the start is missing.

---

### User Story 2 - Combine filters (Priority: P1)

An engineer searches `node:sbc-1 code:>=500 duration:<3s -ua:"probe"` for today and gets only the calls that meet every condition. When later features provide trunks and findings, the same language accepts `trunk:carrier-a finding:media.one-way srd:>3s`.

**Why this priority**: Diagnosis starts from patterns, not single calls.

**Independent Test**: For each filter field, verify results against a reference computed directly from the golden data set.

**Acceptance Scenarios**:

1. **Given** combined filters, **When** the search runs, **Then** results satisfy all filters (AND), and `OR` groups and negation (`-field:value`) are supported.
2. **Given** calls outside the data the requester may see, **When** any search runs, **Then** those calls are excluded on the server and nothing in the answer reveals that they exist.
3. **Given** a query with a mistake, **When** it is submitted, **Then** the answer names the mistake and its position, and lists the accepted values when they are a closed set.
4. **Given** a filter on a value that this installation does not measure yet, **When** the search runs, **Then** the answer says so, and a call without the value never matches, also under negation.

---

### User Story 3 - Automate with the API (Priority: P1)

An engineer writes a script that uses an API token to search calls, fetch a call's messages and read the call counts per minute, using the published API description.

**Why this priority**: The API is how every other part of the product reads data: the web UI, integrations and automation (Principles IX and X).

**Independent Test**: Generate a client from the API description and run the documented examples against a test instance.

**Acceptance Scenarios**:

1. **Given** a token with permission to view calls, **When** the script calls search and call detail, **Then** it receives the same results the UI would show for that scope.
2. **Given** a missing, expired or revoked token, **When** it is used, **Then** the answer is "not authenticated" with a stable error code and no data.
3. **Given** a token without permission to view raw SIP, **When** it opens a call, **Then** the summary and measurements are returned without message contents.
4. **Given** a token that exceeds its request rate, **When** it sends another request, **Then** it is refused with the time to wait, and other tokens are not affected.
5. **Given** an administrator with access to the server, **When** they create a token with a command, **Then** its secret is shown once, and the token has only the permissions, nodes and expiry they chose.
6. **Given** a token limited to some nodes, **When** it asks for a call that none of them observed, **Then** the answer is the same as for a call that does not exist.
7. **Given** a token limited to one node, **When** it opens a call that this node and another one observed, **Then** it receives the complete call flow.

---

### User Story 4 - Search inside raw SIP when needed (Priority: P2)

An engineer needs every call yesterday whose INVITE carried a custom header `X-Campaign: 7731`. They start a deep search for that text over a 24-hour range; it runs in the background with its progress visible, can be cancelled, and lists matches as they are found.

**Why this priority**: Rare but essential; must not harm the system.

**Independent Test**: Run deep searches over large ranges while measuring system load; verify limits, progress, cancellation and correctness.

**Acceptance Scenarios**:

1. **Given** a deep search request, **When** it starts, **Then** it runs in the background within its resource limits, reports progress and partial results, and stops at its configured time or result limit, saying which limit stopped it.
2. **Given** a running deep search, **When** the user cancels it, **Then** it stops within one second and keeps the matches already found until they expire.
3. **Given** several users start deep searches, **When** the concurrent limit is reached, **Then** new jobs are queued with their position shown, up to a maximum queue length.
4. **Given** a range in which some calls have no readable detail, **When** the deep search ends, **Then** it reports how many calls it could not look into and why.
5. **Given** the collector restarts while a deep search runs, **When** it is back, **Then** the job is shown as interrupted with the matches it had recorded, and it does not start again by itself.

---

### User Story 5 - Watch calls in progress with the same filters (Priority: P2)

An operator follows live calls to one destination with the filter they use in search. Calls appear, change and close on their screen without asking again.

**Why this priority**: The live panel (005) and external dashboards depend on it, and one language for live and stored calls avoids learning two.

**Independent Test**: Subscribe with several filters during a replay; compare the events received with those computed from the replay.

**Acceptance Scenarios**:

1. **Given** a filter, **When** a call in progress starts to match it, **Then** the subscriber receives it, with at most one update per call per second.
2. **Given** a subscriber that loses the connection, **When** it reconnects, **Then** it receives the current state of the matching calls, and is told if events were missed.
3. **Given** a subscriber that reads too slowly, **When** its buffer fills, **Then** it is told that events were dropped, and neither the collector nor other subscribers are affected.
4. **Given** a filter that calls in progress cannot answer (for example the final duration), **When** the subscription is requested, **Then** it is refused with the reason.

---

### User Story 6 - Keep and share searches (Priority: P3)

An engineer saves the search they run every morning with a name and shares it with their team.

**Why this priority**: Convenience on top of search; alerts (009) and cases (013) build on it later.

**Independent Test**: Save, list, run, change, share and delete searches with two identities; verify visibility and that results follow the reader's permissions.

**Acceptance Scenarios**:

1. **Given** a saved search with a relative range ("last 24 hours"), **When** it is run, **Then** the range is computed at that moment.
2. **Given** a shared search, **When** another person runs it, **Then** results follow that person's permissions, not the owner's.

### Edge Cases

- Ambiguous or malformed queries, and queries that are too long, too deeply nested or have too many conditions: a clear error with the position, never a server error.
- Numbers in different formats: today a number matches by its digits, ignoring separators and a leading `+`. When 006 adds normalization rules, `to:1144448888` also matches `+541144448888` if the rules say so. The value exactly as captured is searchable with `to.raw:` and `from.raw:`.
- Wildcards at both ends, or with very few digits: accepted within the timeout and possibly partial; never an unbounded scan.
- Very broad queries over long ranges: refused with a pointer to the counts per minute (FR-005).
- Results spanning retention boundaries: calls whose detail expired are listed with a flag. A range that starts before the oldest stored day says so.
- Days brought back from the archive (003) are searched like any other, and their calls are marked.
- A day dropped by retention while a search or a deep search reads it: the answer is partial and says so.
- Late messages stored after a call closed: included when the call is opened and in deep searches.
- Time zones: a request states its time zone or offset; without one, UTC is used. The answer states the range in absolute time. Days with a clock change have 23 or 25 hours.
- Access record at its size limit, or its disk full: old records give way in the first case; in the second, requests that need a record are refused, and revoking a token from the server still works if its own record can be written.
- Certificate missing, unreadable or not matching its key: at start, the configuration is refused; on renewal, the previous one stays in use and the condition is reported.
- Storage unreachable: search answers "temporarily unavailable" with a stable code; live calls keep working.
- Regular expressions designed to consume CPU: matching time grows linearly with the text.
- Captured content with invalid text or control characters: returned without altering it, in a form that says how it is encoded.
- The same header repeated in a message, in compact form, or folded over lines: all are matched by `header:`.

## Requirements *(mandatory)*

### Functional Requirements

Numbers FR-001 to FR-015 are stable, because other specifications refer to them; later requirements continue the sequence inside their group.

**Search language**

- **FR-001**: The system MUST provide a search language with field filters (`from`, `to`, `number` (either side), `callid`, `ip` (either side), `src`, `dst`, `port`, `trunk`, `node`, `code`, `method`, `ua`, `codec`, `duration`, `srd` (alias `pdd`), `finding` (rule ID), `severity`, `mos`, `loss`, `jitter`, `release` (initiator or cause), `tenant`, `group`, `header`), comparisons for numeric fields (`field:>value`, `<`, `>=`, `<=`, and ranges), address blocks for IP fields, prefix and suffix wildcards on numbers and text fields, quoted phrases, `OR` groups with parentheses and negation.
- **FR-002**: The language MUST compile to parameterized queries; user input MUST NEVER be concatenated into SQL.
- **FR-016**: Every field MUST be in a catalog, published through the API, with its type, operators, whether searches on it are fast on their own (indexed), where it works (stored calls, live calls, traffic outside calls, deep search), and whether this installation measures it. A field used where it does not work MUST be refused with that explanation. A call without a value MUST NOT match a filter on it, negated or not; `field:none` finds the calls without the value.
- **FR-017**: The length, nesting and number of conditions of a query MUST be bounded. Errors MUST give the position and a stable code.
- **FR-018**: A search MUST give the same calls in server and standalone modes.

**Search**

- **FR-003**: Every search MUST include a time range (explicit or default), a page size with a maximum (default 50, maximum 500), cursor pagination and a server-side timeout (default 10 seconds); queries exceeding the timeout return partial results flagged as partial, with the range that was completely searched, and can continue from there. Continuing MUST always advance: a search that cannot cover even its smallest step within the timeout ends with an error that says so.
- **FR-004**: Search MUST read only call summary rows (and their indexes); detail blocks are read only when a call is opened or exported, or by a deep search.
- **FR-005**: Searches over call rows MUST be limited to a maximum range (configurable, default 7 days), except those by an exact Call-ID or an exact number, which MAY cover every stored day. Questions about longer ranges (counts, rates, trends) MUST be served from the per-minute aggregates, and a search refused for its range MUST state the maximum and point to them.
- **FR-006**: The `header:` filter MUST be executed as a deep search, combined with the other filters of the query to reduce the calls it reads. A normal search that contains it MUST be refused with that explanation, never turned into a job by itself.
- **FR-019**: The number of searches running at the same time MUST be bounded, globally and per requester. A search whose requester disconnects MUST stop.
- **FR-020**: Opening a call MUST return what 003 FR-029 distinguishes (found, or why the detail is absent), its late additions, whether it was brought back from the archive, and the clock corrections with their source and size (Principle I). A call that is still in progress MUST be readable by the same address.
- **FR-021**: Aggregates MUST be readable by time range, grouped by the dimensions that are stored (today node, source address and outcome; later features add theirs), at a resolution of a minute or coarser, with a maximum number of points.

**Deep search**

- **FR-007**: Deep search MUST run as a background job that decompresses detail blocks within the requested range, matches text or regular expressions with linear-time matching, reports progress and partial results, and respects configurable limits on processor use, parallelism, disk read rate, duration, results, range and concurrent jobs per user (per token until 008) and globally. Defaults: half of one processor core for all jobs together, 1 job at a time per user and 2 in total, 20 queued, a range of 7 days, 30 minutes, 10,000 results.
- **FR-008**: Deep search jobs MUST be cancellable, MUST be recorded in the access record (FR-030), and their results MUST expire after a configurable time (default 24 hours).
- **FR-022**: Text matching MUST ignore case by default and MAY be limited to a header, a method or a response code. Each match MUST identify the call and the message.
- **FR-023**: Deep search MUST yield to ingest: when the collector is under pressure (write queue above its threshold or drops), jobs MUST pause and say so.
- **FR-024**: A job MUST be visible only to its owner and to those with permission to manage jobs, and its results MUST follow the reader's permissions at the time of reading.

**Saved searches**

- **FR-009**: Users MUST be able to save searches with a name, a query and a relative or fixed range, share them with roles, and run them from the sidebar (005). Until 008 defines users and roles, the owner is the token, and a search is either private or shared with every token that can view calls; saved searches can be used as alert scopes (spec 009). The number per owner MUST be bounded.
- **FR-025**: A saved search that a later version cannot interpret MUST be kept, and shown with the error.

**API**

- **FR-010**: The system MUST expose a versioned REST API (`/api/v1`) covering everything the UI does. This feature provides: search, call detail, live calls, aggregates, traffic outside calls (counts, and transactions when 002 stores them in full), deep searches, saved searches, the field catalog, nodes and enrollment, collector status and events, storage status, and the version with the link to its source code (Principle XII). Each later feature adds its own endpoints under the same rules: quality and findings (006), links between calls (007), users, roles, tokens, settings and audit (008), alerts (009), exports and captures (010).
- **FR-011**: The API MUST be described by an OpenAPI 3 document served by the collector and committed to the repository, kept in sync by a test.
- **FR-012**: The API MUST authenticate with session cookies (UI) or bearer API tokens, enforce permissions and scopes on every endpoint, and rate limit per token and per IP. Requests refused to one token MUST NOT use up what other tokens of the same address have. This feature implements the tokens (FR-034 to FR-036); session cookies arrive with 008. There MUST be no way to use the API without an identity, also from the local host, except for the version with its source link and the API description, which contain no captured data.
- **FR-034**: Until 008 exists, tokens MUST be created, listed and revoked only with a command on the server, by those allowed to administer the collector. A token MUST have a name, one or more permissions, optionally a list of nodes, an expiry (default 90 days, maximum 1 year), and its creation and last-used times. Its secret MUST be shown once and stored only as a hash. Renewing a token is added by 005 (FR-032), and changing its permissions by 006 (FR-043). The number of tokens MUST be bounded.
- **FR-035**: Permissions MUST use the names of 008 FR-007. This feature uses: view calls, view raw SIP, deep search, manage nodes and enrollment, and manage settings (to read the status, events and storage of the collector). A new token has only "view calls" unless others are asked for. "Deep search" needs "view raw SIP" as well, because trying texts reveals what the messages contain. A limit to nodes MUST apply to searches, call detail, live calls, aggregates, traffic outside calls, deep searches and the list of nodes. A call that at least one of the allowed nodes observed is visible whole, with the messages, addresses and measurements of its other nodes; any other call is answered as if it did not exist. Aggregates and traffic outside calls include only the allowed nodes; a call is counted under the node that observed it first (002), and the answer says so. The command that creates a token with a node limit, and the documentation, MUST state this.
- **FR-036**: Revoking a token or its expiry MUST take effect on its next request, and MUST end its live subscriptions and cancel its deep searches within 5 seconds. Creating and revoking MUST leave an audit record; if it cannot be written, the action MUST NOT take place. Restoring a backup over an existing installation MUST keep the revocations that this installation knows. Since 005, a restored token that the server does not know comes back expired until it is renewed (005 FR-032).
- **FR-037**: Tokens created with this feature MUST keep working, with the same permissions and nodes, when 008 is added.
- **FR-013**: API errors MUST use a consistent JSON structure with a stable error code, an English message and a request ID.
- **FR-014**: List endpoints MUST paginate with cursors and enforce maximum page sizes. A cursor MUST be valid only for the query that produced it, and only if the collector issued it, so that no search can start without its record.
- **FR-015**: The live stream MUST be available as Server-Sent Events with the same filters as search, applied server-side. Fields that a call in progress cannot answer are refused.
- **FR-026**: The access decision (who, which permission, which data) MUST be made in one place for every endpoint, live stream and job, and an endpoint without a declared permission MUST fail the build's tests. Data outside the requester's scope MUST be answered as if it did not exist.
- **FR-027**: The API MUST be off the network by default (local host only). Serving it on another address MUST require an encrypted connection, provided by the collector with a certificate that the operator supplies, or by a reverse proxy that the operator declares; otherwise the configuration MUST be refused with an explanation. A renewed certificate MUST be used without a restart, and one close to its expiry (14 days) or expired MUST be reported as a collector event. The address of the requester MUST be taken from a proxy's headers only when the request comes from a declared proxy.
- **FR-028**: Sizes of requests and answers, open connections and their duration MUST be bounded. Answers with captured data MUST NOT be stored by browsers or intermediate caches, and MUST be sent as data that a browser does not interpret as a page.
- **FR-029**: Fields and endpoints of a published version MUST NOT be removed or change meaning; new ones may be added.

**Operation**

- **FR-030**: Searches of stored and live calls (query and range, once per search and not per page), deep searches and readings of their matches, readings of raw SIP, live subscriptions and access failures MUST leave an audit record with who, what, when, from where and the result. These records MUST be kept apart from those of administrative actions (002, 003 and FR-036), so that many searches never prevent an administrative action. They MUST be append-only and kept when a backup replaces the installation, with a configurable retention (default 90 days) and size limit. At the size limit the oldest records are deleted before their retention, which MUST be recorded as a collector event with the period deleted. If a record cannot be written at all, the request MUST be refused with a stable code. Repeated access failures from one source MUST be summarized with their count, so that they cannot displace the other records.
- **FR-031**: The system MUST expose metrics of searches (count, duration, partial, refused), deep search jobs, API requests by endpoint and result, and subscribers. Queries, numbers and tokens MUST NOT appear in metrics or logs.
- **FR-032**: Every setting of this feature MUST follow the collector's configuration rules (002 FR-031): one file, environment overrides, validation before start, and reload without restart for limits.
- **FR-033**: Reading MUST use credentials that cannot change stored calls. Deep search jobs and saved searches are operational data: they MUST be included in backups when they are not temporary.

### Key Entities

- **Query**: parsed filter tree, time range, sort, page.
- **Field**: name, aliases, type, operators, indexed, available live, measured in this installation.
- **Search result page**: rows, cursor, absolute range, partial flag with the range completely searched, timing.
- **Deep search job**: owner, query, text or expression, range, state (queued, running, paused, finished, stopped by a limit, cancelled, interrupted, failed), progress, matches, calls not looked into with the reason, limits, expiry.
- **Saved search**: name, query, range, owner, shared roles.
- **API token**: name, hash of the secret, permissions, nodes, expiry, creation, last use, state (valid, expired, revoked). Spec 008 adds its owner and the other scopes.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With 30 days at 2.4 million calls/day on the reference hardware, indexed searches over a 1-day range return the first page in under 500 ms at p95.
- **SC-002**: Number searches with leading or trailing wildcards (at least 4 digits) return in under 500 ms at p95 for a 1-day range.
- **SC-003**: A deep search over 24 hours never uses more than its configured processor share (half of one core by default, averaged over 10 seconds), never increases indexed-search p95 latency by more than 25% while running, and causes no drop of received messages at the sustained load of 003 SC-007.
- **SC-004**: 100% of API endpoints appear in the OpenAPI document; the sync test fails otherwise.
- **SC-005**: Fuzzing the query parser for the configured duration produces no crash and no unparameterized SQL.
- **SC-006**: 100% of searches end within the configured timeout plus 1 second, whatever the query, and free their resources.
- **SC-007**: For every field and combination of the golden data set, results equal a reference computed directly from the calls, in server and standalone modes.
- **SC-008**: Opening a stored call through the API takes under 200 ms at p95, under the conditions of 003 SC-002.
- **SC-009**: Live events reach an API subscriber within 2 seconds of capture at p95 with 100 subscribers.
- **SC-010**: Every endpoint is tested without identity, without permission and outside its scope, with zero unexpected answers.
- **SC-012**: A revoked token gets no more data: 100% of its requests after the revocation are refused, and its live subscriptions end within 5 seconds.
- **SC-011**: An engineer who has never used Aztarn finds a given call with the documented examples in under 2 minutes.

## Testing Requirements

- Golden data set with expected results for each filter and combinations, run on both storage modes.
- Fuzz target for the query parser; SQL injection test suite.
- Load tests for search under concurrent users and during heavy ingest.
- Authorization matrix tests for every endpoint (allowed and denied per permission and scope).
- Deep search: limits, cancellation, pause under pressure, restart, days dropped while reading.

## Documentation Requirements

- Search language reference with examples (its field table generated from the catalog); deep search guide; API guide with creating and revoking tokens, authentication, pagination, errors and examples in curl; exposing the API on the network safely; OpenAPI reference; in English and Spanish (the OpenAPI document itself in English).

## Assumptions

- Users accept that searches over very long ranges are answered from aggregates or deep search jobs rather than instantly from raw rows.
- Sorting is by start time only; other orders would need more indexes (Principle V).
- Tokens, saved searches and deep search jobs are few and small; following the decision of 003, they are kept in the collector's state directory and not in the call database.
- Creating and revoking tokens uses the audit files that 002 and 003 already write; searches and readings use their own files (FR-030). The audit viewer belongs to 008.
- A single collector serves the API, as in 002 and 003.
- The reference hardware and the 30-day data set are those of 012.

## Out of Scope

- A SQL console for end users beyond an optional read-only, limited console for admins (disabled by default); it is not part of this feature.
- Screens (005); quality metrics, findings, trunks and normalization rules (006); links between calls (007); accounts, roles, sessions, SSO, tenant and trunk scopes, and the audit viewer (008); alerts (009); pcapng and evidence exports, captures and audio (010).
- Changing or deleting stored calls through the API.
