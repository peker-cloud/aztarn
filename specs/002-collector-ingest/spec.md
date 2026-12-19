# Feature Specification: Collector Ingest and Call Assembly

**Feature Branch**: `002-collector-ingest`
**Created**: 2026-12-19
**Status**: Draft
**Input**: The collector receives data from agents and from HEP sources, assembles calls in memory while they are in progress, orders messages causally with clock correction, deduplicates messages seen on several nodes, publishes live events, and writes each call once when it ends.

## Context

The collector is the `collector` mode of the `aztarn` binary. It is the central point that turns streams of messages and counters into calls. It must keep memory proportional to calls in progress, never to history (Principle V), keep the trace truthful (Principle I) and stay bounded under any load (Principle III).

Related specifications: 001 (agent protocol), 003 (storage), 005 (live UI), 006 (metrics and findings computed at close), 007 (correlation runs on call summaries), 009 (alerts evaluate aggregates).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Calls in progress appear live, complete and in order (Priority: P1)

An operator opens the live panel while calls are happening across an SBC, an Asterisk server and a media server, each with its own agent or HEP source. Each call appears as soon as its INVITE arrives, its messages are shown in the order they really happened even though the three hosts' clocks differ by a few milliseconds, and messages seen on two hosts are shown once.

**Why this priority**: Correct live assembly and ordering is the main difference from existing tools.

**Independent Test**: Feed the collector a golden multi-node capture where node clocks are skewed by known offsets; verify the assembled call's message order equals the reference order, duplicates are merged, and corrected offsets are reported.

**Acceptance Scenarios**:

1. **Given** messages from three nodes with clocks skewed by up to 20 ms, **When** a call is assembled, **Then** no response appears before its request, no ACK before its 2xx, no BYE before establishment, and each corrected message carries the applied offset and its source.
2. **Given** the same INVITE captured on two nodes, **When** the call is assembled, **Then** it is shown as one hop between the two nodes with both observations attached.
3. **Given** an INVITE arrives, **When** less than one second has passed, **Then** the call is visible in the live stream.

---

### User Story 2 - Ingest from heplify, Asterisk and Kamailio without an agent (Priority: P1)

An operator points existing heplify instances, Asterisk `res_hep` and Kamailio `siptrace` at the collector. Their SIP and RTCP appear in the same calls as agent data.

**Why this priority**: Compatibility with existing HEP sources is required for migration and for nodes where the agent cannot run.

**Independent Test**: Send HEP v2 and v3 captures over UDP, TCP and TLS with and without the HEP auth key; verify accepted and rejected sources, and that calls merge with agent data by Call-ID.

**Acceptance Scenarios**:

1. **Given** a HEP source in the allowlist with the correct auth key, **When** it sends SIP and RTCP, **Then** messages join the matching calls.
2. **Given** a HEP packet from a source not in the allowlist, or with a wrong key, **When** it arrives, **Then** it is discarded and counted by reason, and nothing is logged per packet.
3. **Given** HEP sources without agent-measured clock offsets, **When** the same message is seen on a HEP source and on an agent, **Then** the HEP source's offset is estimated passively and shown as "estimated".

---

### User Story 3 - Calls are written once when they end and memory is released (Priority: P1)

When a call ends, the collector computes its summary, quality and session metrics and findings (spec 006), writes one searchable row and one compressed detail block in a batch, updates per-minute aggregates and releases the call from memory.

**Why this priority**: This is what keeps memory proportional to active calls and makes history searchable.

**Independent Test**: Run 10,000 synthetic calls through the collector; verify that after they end, memory returns to baseline, each call is persisted exactly once, and aggregates match the calls.

**Acceptance Scenarios**:

1. **Given** a call receives BYE and its final responses, **When** the close grace period passes, **Then** it is persisted once and removed from memory.
2. **Given** a call never receives BYE, **When** its no-media timeout, session-timer expiry or absolute maximum duration passes, **Then** it is closed with the reason recorded.
3. **Given** the database is temporarily unavailable, **When** calls close, **Then** they wait in a bounded write queue; if the queue fills, the oldest closed calls are dropped with a counter and an alert, and live operation continues.

---

### User Story 4 - Stay stable under floods (Priority: P2)

A SIP scanner sends thousands of INVITEs per second through the SBC. The collector keeps serving the live panel and searches; excess dialogs are refused at the configured cap and counted.

**Why this priority**: The tool must remain useful exactly when the network is under attack.

**Independent Test**: Inject a flood above the active-call cap; verify memory stays under its limit, legitimate calls already in progress are kept, and drop counters and an alert are produced.

**Acceptance Scenarios**:

1. **Given** the active-call cap is reached, **When** new INVITEs arrive, **Then** dialogs that never progressed past the initial transaction are evicted first, and new ones beyond the cap are counted as dropped.
2. **Given** a flood, **When** it lasts, **Then** the live stream and the search API keep responding within their latency targets.

### Edge Cases

- Forked INVITEs (several early dialogs with different To tags), CANCEL races, 3xx redirects, 401/407 challenges followed by a new INVITE with the same Call-ID and higher CSeq.
- Re-INVITEs, UPDATE, PRACK, session timers, in-dialog OPTIONS.
- Messages arriving after the call was closed (late retransmissions, late BYE): attached to the stored call if within a configurable late window, otherwise counted.
- Agents reconnecting and resending batches already received: deduplicated by agent sequence numbers.
- Clock offsets that change over time (drift) or jump (NTP step).
- Very long calls (hours) and calls with thousands of messages: memory per call is bounded; beyond the per-call message cap, messages are counted and summarized.
- Two collectors receiving parts of the same call: each call is owned by one collector by Call-ID hash; misrouted data is forwarded to the owner or counted.

## Requirements *(mandatory)*

### Functional Requirements

**Inputs**

- **FR-001**: The collector MUST accept agent connections over mutual TLS, verify the agent certificate against its internal CA and revocation list, and reject unknown or revoked agents.
- **FR-002**: The collector MUST accept HEP v2 and v3 over UDP, TCP and TLS, on configurable addresses (internal by default), with a source IP allowlist and HEP v3 auth key validation per source.
- **FR-003**: The collector MUST map each HEP source to a configured node (by source address and HEP node ID) so that its messages carry a node identity.
- **FR-004**: The collector MUST deduplicate agent batches using agent sequence numbers after reconnections.

**Call assembly**

- **FR-005**: The collector MUST create a call when an INVITE dialog is seen, group messages by Call-ID, and track dialog state, forks, CANCEL, redirects, authentication challenges, re-INVITEs, UPDATE, PRACK and BYE.
- **FR-006**: The collector MUST attach RTP counters and RTCP reports to calls by matching flows announced in SDP, including flows reported by different nodes for the same call.
- **FR-007**: The collector MUST deduplicate the same SIP message observed on several nodes (same Call-ID, CSeq, method or status, Via branch and body hash within a time window) into one hop with multiple observations.
- **FR-008**: The collector MUST order messages causally (response after request matched by Via branch and CSeq, ACK after 2xx, in-dialog requests after establishment) and use corrected timestamps only to order causally unrelated messages.
- **FR-009**: The collector MUST correct timestamps per node using, in order of preference: offsets measured by the agent, offsets estimated passively from messages observed on two nodes (taking the minimum transit over a sliding window with a confidence value), and none. Every corrected message MUST record the offset and its source.
- **FR-010**: The collector MUST alert when a node's offset exceeds a configurable threshold or changes abruptly.
- **FR-011**: The collector MUST close calls on BYE plus a grace period, on final failure responses, and on configurable timeouts (no media, session timer, absolute maximum), recording the close reason.
- **FR-012**: The collector MUST accept late messages for closed calls within a configurable late window and append them to the stored call.
- **FR-013**: Non-INVITE summaries from agents and non-INVITE HEP messages MUST be aggregated per minute, source, node and method; storing full non-INVITE messages is optional per configuration.

**Limits**

- **FR-014**: The collector MUST enforce caps on active calls, messages per call, flows per call, HEP queue length and write queue length, with eviction policies and counters per cap.
- **FR-015**: Under database unavailability, the collector MUST buffer closed calls in a bounded queue, drop the oldest when full, alert, and keep the live view working.

**Persistence (interface to spec 003)**

- **FR-016**: At close, the collector MUST produce one call summary row and one compressed detail block (all SIP observations, RTCP reports, RTP series, corrections, correlation hints) and hand them to the storage layer in batches.
- **FR-017**: At close, the collector MUST update per-minute aggregates in memory and flush them once per minute.

**Live events**

- **FR-018**: The collector MUST publish live events (call started, message added, counters updated, call closed, call linked) to an internal stream consumed by the web layer, coalesced to at most one update per call per second.
- **FR-019**: The collector MUST maintain a live index of active calls with the same filter fields used by search, so the live panel can be filtered server-side.

**Scale-out**

- **FR-020**: When several collectors are configured, each call MUST be owned by exactly one collector chosen by a stable hash of Call-ID; data for a call that arrives at another collector MUST be forwarded to the owner or counted as misrouted.
- **FR-021**: Each collector MUST publish summaries of active and recently closed calls for the correlation step (spec 007), so correlation works across collectors.

**Self observability**

- **FR-022**: The collector MUST expose its own metrics: ingest rates per source type, drops by reason, active calls, queue lengths, write latency, batch sizes, clock offsets per node, memory and CPU.
- **FR-023**: The collector MUST expose `/healthz` (process alive) and `/readyz` (database reachable, write queue below threshold).

### Key Entities

- **Node**: identity (agent certificate or HEP source mapping), type (agent, HEP, heplify, Asterisk, Kamailio, rtpengine), clock offset and its source, status.
- **Active call**: Call-ID, dialogs and forks, ordered hops with observations, flows with counters, RTCP reports, state, timers.
- **Hop**: one SIP message, its observations per node, corrected time, causal position.
- **Clock offset record**: node pair, offset, confidence, source, time.
- **Live event**: type, call reference, payload delta.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: On 2 vCPU and 4 GB with PostgreSQL on the same host, the collector sustains 5,000 concurrent calls and 50 new calls per second for one hour with zero drops.
- **SC-002**: For golden multi-node captures with known clock skews up to 50 ms, 100% of assembled calls match the reference causal order.
- **SC-003**: After a burst of 10,000 calls ends, collector memory returns to within 10% of its pre-burst level within one minute.
- **SC-004**: Live events reach subscribers within 2 seconds of capture at p95.
- **SC-005**: Every closed call is persisted exactly once across reconnections, retries and restarts (verified by test).
- **SC-006**: Under a flood exceeding the active-call cap by 10x, memory stays below its limit and search p95 latency stays within its target.

## Testing Requirements

- Golden multi-node captures with injected clock skew, drift and steps; forks; CANCEL races; authentication challenges; late messages.
- Property-based tests for causal ordering (random arrival orders must produce the same order).
- Fuzz targets for HEP v2/v3 decoding and the agent protocol decoder.
- Load test generating synthetic calls at configurable rates with real PostgreSQL.
- Failure tests: database down, agent reconnect storms, collector restart with queued data.

## Documentation Requirements

- How call assembly, ordering, deduplication and clock correction work, with examples, in English and Spanish.
- HEP source configuration for heplify, Asterisk and Kamailio; caps and timeouts reference; troubleshooting of misordered or missing messages.

## Assumptions

- A single collector is enough for the expected scale; scale-out exists for larger deployments.
- HEP sources provide reasonable timestamps; passive estimation corrects small skews but cannot recover sources with wildly wrong clocks, which are flagged.

## Out of Scope

- Leg correlation logic (spec 007), metric calculations and analysis rules (spec 006), storage layout (spec 003).
