# Feature Specification: Search and API

**Feature Branch**: `004-search-api`
**Created**: 2026-12-19
**Status**: Draft
**Input**: Fast, bounded search over calls by any meaningful field, a background deep search inside raw SIP, saved searches, and a complete, documented REST API that exposes everything the web UI can do.

## Context

Search is where existing tools fail: unbounded queries over raw messages exhaust CPU and memory and time out. Aztarn searches call summary rows only, always within a time range, with pagination and timeouts (Principles III and V). Free text inside raw SIP is an explicit background job.

Related specifications: 003 (storage), 005 (web UI), 008 (authorization and scopes), 010 (exports from search results).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Find a call in seconds (Priority: P1)

A support engineer receives a complaint about a call to a number ending in 8888 around 15:40 yesterday. They type `to:*8888` with a 30-minute range and get the matching calls in well under a second, then open the one with a one-way media finding.

**Why this priority**: Finding a specific call is the most frequent task.

**Independent Test**: Load 30 days at 2.4 million calls/day; run a battery of typical queries; verify correctness and p95 latency.

**Acceptance Scenarios**:

1. **Given** a time range and a number with a leading or trailing wildcard, **When** the search runs, **Then** matching calls are returned sorted by start time (newest first) with cursor pagination.
2. **Given** a search without a time range, **When** it is submitted, **Then** the default range (configurable, for example last hour) is applied and shown.
3. **Given** a query that would exceed the server timeout, **When** it runs, **Then** it stops at the timeout and returns partial results flagged as partial, with a suggestion to narrow the range.

---

### User Story 2 - Filter by findings, outcome and route (Priority: P1)

An engineer searches `trunk:carrier-a finding:media.one-way code:200 srd>3s` for today and gets only answered calls on that trunk with a one-way media finding and a session request delay above 3 seconds.

**Why this priority**: Diagnosis starts from patterns, not single calls.

**Independent Test**: For each filter field, verify results against a reference computed directly from the golden data set.

**Acceptance Scenarios**:

1. **Given** combined filters, **When** the search runs, **Then** results satisfy all filters (AND), and `OR` groups and negation (`-field:value`) are supported.
2. **Given** a filter on a field the user's scope does not allow (another tenant's trunk), **When** the search runs, **Then** those calls are excluded server-side.

---

### User Story 3 - Search inside raw SIP when needed (Priority: P2)

An engineer needs every call yesterday whose INVITE carried a custom header `X-Campaign: 7731`. They start a deep search for that text over a 24-hour range; it runs in the background with a progress bar, can be cancelled, and lists matches as they are found.

**Why this priority**: Rare but essential; must not harm the system.

**Independent Test**: Run deep searches over large ranges while measuring system load; verify limits, progress, cancellation and correctness.

**Acceptance Scenarios**:

1. **Given** a deep search request, **When** it starts, **Then** it runs as a background job with limited parallelism and low I/O priority, reports progress and partial results, and stops at its configured time or result limit.
2. **Given** a running deep search, **When** the user cancels it, **Then** it stops within one second.
3. **Given** several users start deep searches, **When** the concurrent limit is reached, **Then** new jobs are queued with their position shown.

---

### User Story 4 - Automate with the API (Priority: P2)

An engineer writes a script that uses an API token to search calls, fetch a call's detail and download its pcapng, using the published OpenAPI document.

**Why this priority**: Integrations and automation are first-class (Principle IX, X).

**Independent Test**: Generate a client from the OpenAPI document and run the documented examples against a test instance.

**Acceptance Scenarios**:

1. **Given** a token with read and export permissions, **When** the script calls the search and export endpoints, **Then** it receives the same results the UI would show for that scope.
2. **Given** an expired or revoked token, **When** it is used, **Then** the API returns 401 with a stable error code.

### Edge Cases

- Ambiguous or malformed queries: a clear parse error pointing at the position, never a server error.
- Numbers in different formats (with or without country code or trunk prefix): normalized per trunk rules (spec 006) so `to:1144448888` matches `+541144448888` if the rules say so; raw forms remain searchable with `to.raw:`.
- Very broad queries over long ranges: guided to aggregates instead of raw rows.
- Results spanning retention boundaries: calls whose detail expired are listed with a flag.
- Time zones: ranges are interpreted in the user's time zone and stored in UTC.

## Requirements *(mandatory)*

### Functional Requirements

**Search language**

- **FR-001**: The system MUST provide a search language with field filters (`from`, `to`, `number` (either side), `callid`, `ip`, `src`, `dst`, `port`, `trunk`, `node`, `code`, `method`, `ua`, `codec`, `duration`, `srd` (alias `pdd`), `finding` (rule ID), `severity`, `mos`, `loss`, `jitter`, `release` (initiator or cause), `tenant`, `group`, `header`), comparisons for numeric fields (`>`, `<`, `>=`, `<=`, ranges), prefix and suffix wildcards on numbers and text fields, quoted phrases, `OR` groups with parentheses and negation.
- **FR-002**: The language MUST compile to parameterized queries; user input MUST NEVER be concatenated into SQL.
- **FR-003**: Every search MUST include a time range (explicit or default), a page size with a maximum, cursor pagination and a server-side timeout; queries exceeding the timeout return partial results flagged as partial.
- **FR-004**: Search MUST read only call summary rows (and their indexes); detail blocks are read only when a call is opened or exported.
- **FR-005**: Long-range analytic questions (counts, rates, trends over more than the configured raw-search maximum range) MUST be served from per-minute aggregates.
- **FR-006**: The `header:` filter on non-indexed headers MUST be executed as a deep search.

**Deep search**

- **FR-007**: Deep search MUST run as a background job that decompresses detail blocks within the requested range, matches text or regular expressions with linear-time matching, reports progress and partial results, and respects configurable limits on parallelism, I/O priority, duration, results and concurrent jobs per user and globally.
- **FR-008**: Deep search jobs MUST be cancellable, MUST be recorded in the audit log, and their results MUST expire after a configurable time.

**Saved searches**

- **FR-009**: Users MUST be able to save searches with a name, share them with roles, and run them from the sidebar; saved searches can be used as alert scopes (spec 009).

**API**

- **FR-010**: The system MUST expose a versioned REST API (`/api/v1`) covering everything the UI does: live calls, search, call detail, call comparison, quality and aggregates, nodes and enrollment, alerts, users and roles, tokens, settings, exports, captures and audit.
- **FR-011**: The API MUST be described by an OpenAPI 3 document served by the collector and committed to the repository, kept in sync by a test.
- **FR-012**: The API MUST authenticate with session cookies (UI) or bearer API tokens, enforce permissions and scopes on every endpoint, and rate limit per token and per IP.
- **FR-013**: API errors MUST use a consistent JSON structure with a stable error code, an English message and a request ID.
- **FR-014**: List endpoints MUST paginate with cursors and enforce maximum page sizes.
- **FR-015**: The live stream MUST be available as Server-Sent Events with the same filters as search, applied server-side.

### Key Entities

- **Query**: parsed filter tree, time range, sort, page.
- **Search result page**: rows, cursor, partial flag, timing.
- **Deep search job**: owner, query, range, state, progress, partial results, limits, expiry.
- **Saved search**: name, query, owner, shared roles.
- **API token**: see spec 008.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With 30 days at 2.4 million calls/day on the reference hardware, indexed searches over a 1-day range return the first page in under 500 ms at p95.
- **SC-002**: Number searches with leading or trailing wildcards return in under 500 ms at p95 for a 1-day range.
- **SC-003**: A deep search over 24 hours never raises collector CPU above its configured share and never increases indexed-search p95 latency by more than 25% while running.
- **SC-004**: 100% of API endpoints appear in the OpenAPI document; the sync test fails otherwise.
- **SC-005**: Fuzzing the query parser for the configured duration produces no crash and no unparameterized SQL.

## Testing Requirements

- Golden data set with expected results for each filter and combinations.
- Fuzz target for the query parser; SQL injection test suite.
- Load tests for search under concurrent users and during heavy ingest.
- Authorization matrix tests for every endpoint (allowed and denied per permission and scope).

## Documentation Requirements

- Search language reference with examples; deep search guide; API guide with authentication, pagination, errors and examples in curl; OpenAPI reference; in English and Spanish (the OpenAPI document itself in English).

## Assumptions

- Users accept that searches over very long ranges are answered from aggregates or deep search jobs rather than instantly from raw rows.

## Out of Scope

- A SQL console for end users beyond an optional read-only, limited console for admins (disabled by default).
