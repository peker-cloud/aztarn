# Feature Specification: Collector Ingest and Call Assembly

**Feature Branch**: `002-collector-ingest`
**Created**: 2026-12-19
**Status**: Draft
**Input**: The collector receives data from agents and from HEP sources, assembles calls in memory while they are in progress, orders messages causally with clock correction, deduplicates messages seen on several nodes, publishes live events, and writes each call once when it ends.

## Context

The collector is the `collector` mode of the `aztarn` binary. It is the central point that turns streams of messages and counters into calls. It must keep memory proportional to calls in progress, never to history (Principle V), keep the trace truthful (Principle I) and stay bounded under any load (Principle III).

The agent side of the agent ↔ collector protocol is fixed by spec 001 ([contracts/agent-protocol.md](../001-capture-agent/contracts/agent-protocol.md)); this feature implements the collector side of that contract exactly, including enrollment and certificate renewal.

Related specifications: 001 (agent and its protocol), 003 (storage), 005 (live UI and enrollment token screen), 006 (metrics and findings computed at close), 007 (correlation runs on call summaries), 008 (permissions and data scopes), 009 (alert rules evaluate the collector's events and aggregates), 010 (on-demand capture and live audio instructions), 011 (installation), 012 (testing, reference hardware).

## Clarifications

### Session 2026-12-22

- Q: Is running several collectors that share calls in scope for this feature, or does it deliver a single collector and defer scale-out? → A: A single collector; scale-out is deferred (Principle XI). Call ownership sits behind an interface so it can be added later without changing call assembly.
- Q: Must every HEP source send the HEP authentication key, or can an operator allow a source without one? → A: The key is required by default; an operator may mark an individual source as "no key" (needed for HEP v2), and node status shows it as unauthenticated. The source IP allowlist always applies.
- Q: Which clock should the collector align all node timestamps to? → A: The collector's own clock. Agent offsets are measured against it; a HEP source's offset is estimated from messages it shares with an agent node that is already corrected.
- Q: When the active-call cap evicts a dialog that never got past its first INVITE, is it stored as a call or only counted? → A: Only counted, in the per-minute aggregates by source, node and outcome "evicted"; a dialog that progressed further is stored with close reason "evicted".

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Calls in progress appear live, complete and in order (Priority: P1)

An operator opens the live panel while calls are happening across an SBC, a PBX and a media server, each with its own agent or HEP source. Each call appears as soon as its INVITE arrives, its messages are shown in the order they really happened even though the three hosts' clocks differ by a few milliseconds, and messages seen on two hosts are shown once.

**Why this priority**: Correct live assembly and ordering is the main difference from existing tools.

**Independent Test**: Feed the collector a golden multi-node capture where node clocks are skewed by known offsets; verify the assembled call's message order equals the reference order, duplicates are merged, and corrected offsets are reported.

**Acceptance Scenarios**:

1. **Given** messages from three nodes with clocks skewed by up to 50 ms, **When** a call is assembled, **Then** no response appears before its request, no ACK before its 2xx, no BYE before establishment, and each corrected message carries the applied offset and its source.
2. **Given** the same INVITE captured on two nodes, **When** the call is assembled, **Then** it is shown as one hop between the two nodes with both observations attached.
3. **Given** an INVITE arrives at the collector, **When** one second has passed, **Then** the call is visible in the live stream.
4. **Given** a node whose offset is neither measured nor estimable, **When** its messages are ordered, **Then** causal rules still apply, its timestamps are used as captured, and its messages are marked as not corrected.

---

### User Story 2 - Ingest from heplify, PBXs and SIP proxies without an agent (Priority: P1)

An operator points existing heplify instances, a PBX's HEP module and a SIP proxy's trace module at the collector. Their SIP and RTCP appear in the same calls as agent data.

**Why this priority**: Compatibility with existing HEP sources is required for migration and for nodes where the agent cannot run.

**Independent Test**: Send HEP v2 and v3 captures over UDP, TCP and TLS with and without the HEP auth key; verify accepted and rejected sources, and that calls merge with agent data by Call-ID.

**Acceptance Scenarios**:

1. **Given** a HEP source in the allowlist with the correct auth key, **When** it sends SIP and RTCP, **Then** messages join the matching calls.
2. **Given** a HEP packet from a source not in the allowlist, or with a wrong key, **When** it arrives, **Then** it is discarded and counted by reason, and nothing is logged per packet.
3. **Given** HEP sources without agent-measured clock offsets, **When** the same message is seen on a HEP source and on an agent, **Then** the HEP source's offset is estimated passively and shown as "estimated" with its confidence.
4. **Given** a fresh installation, **When** no HEP source is configured, **Then** no HEP listener is open.
5. **Given** a HEP v2 source marked "no key" by the operator, **When** it sends SIP from its allowed address, **Then** its messages join calls and node status shows the source as unauthenticated; the same source without that mark is refused.

---

### User Story 3 - Calls are written once when they end and memory is released (Priority: P1)

When a call ends, the collector computes its summary, quality and session metrics and findings (spec 006), writes one searchable row and one compressed detail block in a batch, updates per-minute aggregates and releases the call from memory.

**Why this priority**: This is what keeps memory proportional to active calls and makes history searchable.

**Independent Test**: Run 10,000 synthetic calls through the collector; verify that after they end, memory returns to baseline, each call is persisted exactly once, and aggregates match the calls.

**Acceptance Scenarios**:

1. **Given** a call receives BYE and its final responses, **When** the close grace period passes, **Then** it is persisted once and removed from memory.
2. **Given** a call never receives BYE, **When** its no-media timeout, session-timer expiry or absolute maximum duration passes, **Then** it is closed with the reason recorded.
3. **Given** the database is temporarily unavailable, **When** calls close, **Then** they wait in a bounded write queue; if the queue fills, the oldest closed calls are dropped and counted, a collector event is recorded, and live operation continues.
4. **Given** the collector is stopped by the operator, **When** it shuts down, **Then** active calls are closed with the reason "collector shutdown" and the write queue is drained within the shutdown time limit.

---

### User Story 4 - Stay stable under floods (Priority: P2)

A SIP scanner sends thousands of INVITEs per second through the SBC. The collector keeps serving the live panel and searches; excess dialogs are refused at the configured cap and counted.

**Why this priority**: The tool must remain useful exactly when the network is under attack.

**Independent Test**: Inject a flood above the active-call cap; verify memory stays under its limit, legitimate calls already in progress are kept, and drop counters and a collector event are produced.

**Acceptance Scenarios**:

1. **Given** the active-call cap is reached, **When** new INVITEs arrive, **Then** dialogs that never progressed past the initial transaction are evicted first and counted in the per-minute aggregates by source, node and outcome "evicted" without being stored as calls; a dialog that progressed further is stored with close reason "evicted"; new ones beyond the cap are counted as dropped.
2. **Given** a flood, **When** it lasts, **Then** the live stream and the search API keep meeting their latency targets (SC-006).

---

### User Story 5 - Agents enroll, connect and stay trusted (Priority: P1)

An administrator creates an enrollment token for a new node. The agent on that node enrolls with the token, receives its certificate, connects and starts sending data. Later the administrator revokes a decommissioned node; its agent can no longer connect.

**Why this priority**: Without the collector side of enrollment and the agent protocol, no agent data reaches the collector.

**Independent Test**: Enroll a test agent with a token, verify it connects and its batches are acknowledged; reuse the token and verify refusal; revoke the agent and verify its connection is refused; reconnect an agent with unacknowledged batches and verify none is duplicated.

**Acceptance Scenarios**:

1. **Given** a valid, unused token, **When** an agent enrolls, **Then** it receives a certificate naming its node ID, and the token can no longer be used (AZ-1011 on reuse).
2. **Given** an enrolled agent, **When** it connects with a supported protocol version, **Then** the collector selects a version, acknowledges each batch, and answers its clock probes.
3. **Given** an agent that reconnects and resends batches already received, **When** they arrive, **Then** each is applied once.
4. **Given** a revoked agent, **When** it connects, **Then** the connection is refused with the revocation code and counted, and an open connection of that agent is closed within one minute of the revocation.
5. **Given** an agent whose certificate approaches expiry, **When** it asks for renewal over its connection, **Then** the collector issues a new certificate for the same node.

### Edge Cases

- Forked INVITEs (several early dialogs with different To tags), CANCEL races, 3xx redirects, 401/407 challenges followed by a new INVITE with the same Call-ID and higher CSeq.
- Re-INVITEs, UPDATE, PRACK, session timers, in-dialog OPTIONS; a re-INVITE that changes the SDP updates the call's expected flows.
- Retransmissions seen on one node are separate hops marked as retransmissions; they are not merged by deduplication (FR-007 only merges observations of one message on different nodes).
- Messages arriving after the call was closed (late retransmissions, late BYE): stored with the call if within the late window (FR-012), otherwise counted.
- In-dialog messages for an unknown call (the collector or the agent started mid-call): a call is created and marked as partially observed, never presented as complete.
- Agents reconnecting and resending batches already received: deduplicated by agent sequence numbers.
- The same node ID connecting twice (for example a cloned host): the newer connection replaces the older one, which is closed; both events are counted and shown in node status.
- Clock offsets that change over time (drift) or jump (NTP step); a node whose clock is not synchronized according to its agent is shown as such.
- Very long calls (hours) and calls with thousands of messages: memory per call is bounded; beyond the per-call message cap, messages are counted and summarized.
- Fields that the agent truncated: re-extracted from the complete raw message before joining (001 agent protocol contract).
- HEP packets without a capture timestamp, or HEP node IDs that collide between sources: discarded and counted by reason, never assigned an arrival time.
- Data for one call arriving at two collectors: not handled by this feature; one collector receives all sources (scale-out is deferred, see Out of Scope).

## Requirements *(mandatory)*

### Functional Requirements

**Inputs**

- **FR-001**: The collector MUST accept agent connections only over mutual TLS, verify the agent certificate against its internal certification authority and revocation list, and reject unknown or revoked agents with a stable error code and a counter by reason.
- **FR-002**: The collector MUST accept HEP v2 and v3 over UDP, TCP and TLS, on configurable addresses (internal by default), with a source IP allowlist and HEP v3 auth key validation per source. The key is required by default; an operator may mark an individual source as "no key" (needed for HEP v2), and node status shows such a source as unauthenticated. The allowlist applies to every source. No HEP listener is open until a source is configured, and an empty allowlist accepts nothing.
- **FR-003**: The collector MUST map each HEP source to a configured node (by source address and HEP node ID) so that its messages carry a node identity.
- **FR-004**: The collector MUST deduplicate agent batches using agent sequence numbers after reconnections, so that each batch is applied exactly once per agent boot.
- **FR-024**: The collector MUST implement the collector side of the agent protocol of spec 001: select a protocol version that both sides support (the current and the previous version are supported), refuse others with AZ-1021, acknowledge each batch once all its items are queued for assembly in memory, tell a reconnecting agent the sequence to resume from, and answer clock probes with its own receive and send times.
- **FR-025**: The collector MUST enroll agents: it exchanges a one-time enrollment token (valid for a configurable time, default 24 hours, stored only as a hash) for a certificate issued by its internal certification authority naming the agent's node ID, refuses reused or expired tokens, renews certificates over the agent's connection before they expire, and applies a revocation to new connections at once and to open connections within one minute. Creating tokens and revoking agents require a permission defined in spec 008.
- **FR-026**: The collector MUST keep a status per node: connection state, protocol version, last data received, clock synchronization state and offset with its source, capabilities announced by the agent, and drop counts by reason reported by the agent, and expose it to the web layer and the self metrics.
- **FR-027**: Every message MUST carry the capture timestamp from its source (the agent's kernel capture time, or the HEP timestamp). Messages without a capture timestamp are discarded and counted; the collector never substitutes its own arrival time.

**Call assembly**

- **FR-005**: The collector MUST create a call when an INVITE dialog is seen, group messages by Call-ID, and track dialog state, forks, CANCEL, redirects, authentication challenges, re-INVITEs, UPDATE, PRACK and BYE. In-dialog messages for an unknown call create a call marked as partially observed.
- **FR-006**: The collector MUST attach RTP counters and RTCP reports to calls by matching flows announced in SDP, including flows reported by different nodes for the same call.
- **FR-007**: The collector MUST deduplicate the same SIP message observed on several nodes (same Call-ID, CSeq, method or status, Via branch and body hash within a configurable window, default 2 seconds) into one hop with multiple observations. Observations of the same message on the same node are retransmissions and stay separate hops.
- **FR-008**: The collector MUST order messages causally (response after request matched by Via branch and CSeq, ACK after 2xx, in-dialog requests after establishment) and use corrected timestamps only to order causally unrelated messages.
- **FR-009**: The collector MUST correct timestamps per node to the collector's own clock (the reference for every corrected time) using, in order of preference: offsets measured by the agent, offsets estimated passively from messages a node shares with an already corrected node (taking the minimum transit over a sliding window with a confidence value), and none. Every corrected message MUST record the offset and its source; uncorrected messages are marked as such.
- **FR-010**: The collector MUST record a collector event and update a self metric when a node's offset exceeds a configurable threshold (default 50 ms) or changes by more than a configurable step (default 50 ms) between consecutive values. Alert rules (spec 009) may use these events; the collector notifies no one by itself.
- **FR-011**: The collector MUST close calls on BYE plus a grace period (default 32 seconds), on final failure responses plus the same grace period, and on configurable timeouts with the same defaults as spec 001: no RTP or RTCP in either direction for 5 minutes after answer, Session-Expires plus 32 seconds without a refresh when a session timer was negotiated, an absolute maximum of 24 hours, and unanswered INVITE dialogs 3 minutes after their last message. The close reason is recorded.
- **FR-012**: The collector MUST accept late messages for closed calls within a configurable late window (default 5 minutes) and store them with the call as an addition that does not rewrite the stored call (Principle V); later messages are counted.
- **FR-013**: Non-INVITE summaries from agents and non-INVITE HEP messages (requests outside an INVITE dialog, such as OPTIONS, REGISTER, SUBSCRIBE, NOTIFY and MESSAGE, and their responses; in-dialog requests such as BYE, ACK or UPDATE belong to their call) MUST be aggregated per minute, source, node and method; storing full non-INVITE messages is optional per configuration.
- **FR-028**: Fields that an agent marked as truncated MUST be re-extracted from the complete raw message before the message is joined to a call.

**Limits**

- **FR-014**: The collector MUST enforce caps on active calls, messages per call, flows per call, HEP queue length, live subscribers and write queue length, with eviction policies and counters per cap. When the active-call cap is reached, dialogs that never progressed past the initial transaction are evicted first and only counted in the per-minute aggregates (outcome "evicted"); an evicted dialog that progressed further is stored with close reason "evicted". Defaults are documented and sized so the load of SC-001 uses at most a quarter of each cap.
- **FR-015**: Under database unavailability, the collector MUST buffer closed calls in a bounded queue, drop the oldest when full, count them, record a collector event, report not ready (FR-023), and keep the live view working.

**Persistence (interface to spec 003)**

- **FR-016**: At close, the collector MUST produce one call summary row and one compressed detail block (all SIP observations exactly as captured, RTCP reports, RTP series, corrections, correlation hints) and hand them to the storage layer in batches. Values that were not observed are stored as unknown, never as zero.
- **FR-017**: At close, the collector MUST update per-minute aggregates in memory and flush them once per minute.

**Live events**

- **FR-018**: The collector MUST publish live events (call started, message added, counters updated, call closed, call linked) to an internal stream consumed by the web layer, coalesced to at most one update per call per second. Events carry the node and trunk identities the web layer needs to enforce data scopes (spec 008).
- **FR-019**: The collector MUST maintain a live index of active calls with the same filter fields used by search, so the live panel can be filtered server-side.

**Correlation interface**

- **FR-020**: Call ownership MUST be decided in one place behind an interface; in this feature a single collector owns every call. Adding several collectors later MUST not change call assembly (scale-out is deferred, see Out of Scope).
- **FR-021**: The collector MUST publish summaries of active and recently closed calls for the correlation step (spec 007) through an interface that a later multi-collector deployment can extend.

**Operation and self observability**

- **FR-022**: The collector MUST expose its own metrics: ingest rates per source type, drops by reason, active calls, queue lengths, write latency, batch sizes, clock offsets per node, memory and CPU. Logs are structured and rate limited, and never written per packet or per SIP message.
- **FR-023**: The collector MUST expose `/healthz` (process alive) and `/readyz` (database reachable, write queue below a configurable threshold).
- **FR-029**: The collector MUST produce a diagnostic bundle (configuration with secrets removed, node status, counters, recent collector events) on request by an authorized user, without tokens, keys or passwords.
- **FR-030**: On a stop request the collector MUST stop accepting new data, close active calls with the reason "collector shutdown", and drain the write queue within a configurable time (default 30 seconds); calls still queued after that are counted as dropped.
- **FR-031**: Configuration MUST live in one file with environment overrides, be validated by `--check-config` with every error listed by key path, and reload safe keys (caps, timeouts, windows, thresholds, HEP sources) on `SIGHUP` without dropping active calls; keys that need a restart keep their running value and are reported.

### Key Entities

- **Node**: identity (agent certificate or HEP source mapping), type (agent, HEP, heplify, PBX, SIP proxy, media server), clock offset and its source, connection state, capabilities, drop counts, authentication (certificate, HEP key, or none by operator choice), status.
- **Enrollment token**: hash, expiry, creating user, use time and resulting node.
- **Agent certificate**: serial, node ID, validity, revocation state.
- **Active call**: Call-ID, dialogs and forks, ordered hops with observations, flows with counters, RTCP reports, state, timers, partial-observation mark.
- **Hop**: one SIP message, its observations per node, corrected time, causal position, retransmission mark.
- **Clock offset record**: node, offset to the collector's clock, the node it was estimated against (when estimated), confidence, source, time.
- **Closed call**: summary row, detail block, close reason, late additions.
- **Per-minute aggregate**: minute, source, node, method or call outcome (including "evicted"), counts.
- **Live event**: type, call reference, node and trunk identities, payload delta.
- **Collector event**: type (clock offset, queue overflow, cap reached), subject, measured value, threshold, time.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: On the reference hardware (2 vCPU, 4 GB, database on the same host; spec 012), the collector sustains 5,000 concurrent calls and 50 new calls per second for one hour with zero drops.
- **SC-002**: For golden multi-node captures with known clock skews up to 50 ms, drift and steps, 100% of assembled calls match the reference causal order.
- **SC-003**: After a burst of 10,000 calls ends, collector memory returns to within 10% of its pre-burst level within one minute of the last call closing. What leg correlation keeps of closed calls does not count here: it has its own bound and is freed after its window (007 FR-021).
- **SC-004**: Live events reach subscribers within 2 seconds of capture at p95.
- **SC-005**: Every closed call is persisted exactly once across agent reconnections, retries and graceful restarts (verified by test).
- **SC-006**: Under a flood exceeding the active-call cap by 10x, memory stays below its limit, live events still arrive within 2 seconds at p95, and a one-day indexed search still answers within 500 ms at p95.
- **SC-007**: An idle collector with no connected sources uses less than 100 MB of resident memory.
- **SC-008**: In the HEP compatibility test, 100% of messages from allowed sources with valid keys join their calls, and 0 messages from other sources or with wrong keys are accepted.

## Testing Requirements

- Golden multi-node captures with injected clock skew, drift and steps; forks; CANCEL races; authentication challenges; late messages; partially observed calls.
- Property-based tests for causal ordering (random arrival orders must produce the same order).
- Fuzz targets for HEP v2/v3 decoding and the collector side of the agent protocol decoder.
- Contract tests of the collector against the 001 agent: enrollment, version selection, acknowledgment and resume, clock probes, revocation.
- Load test generating synthetic calls at configurable rates with the real database.
- Failure tests: database down, agent reconnect storms, collector restart with queued data.

## Documentation Requirements

- How call assembly, ordering, deduplication and clock correction work, with examples, in English and Spanish.
- HEP source configuration for heplify, PBX HEP modules and SIP proxy trace modules; enrollment and revocation of agents; caps, timeouts and windows reference; troubleshooting of misordered or missing messages.

## Assumptions

- A single collector is enough for the expected scale (SC-001); every agent and HEP source of a deployment sends to it.
- The collector acknowledges an agent batch once its items are queued for assembly in memory. Calls in progress live only in memory (Principle V), so a crash loses them; their later messages form partially observed calls. A graceful stop persists them (FR-030).
- HEP sources provide reasonable timestamps; passive estimation corrects small skews but cannot recover sources with wildly wrong clocks, which are shown with their offset.
- HEP sources send SIP and RTCP; RTP counters come only from agents.
- The standalone mode runs the same ingest and assembly with the storage backend of spec 003.
- The enrollment token screen belongs to spec 005, its permissions to spec 008, and the installer flow to spec 011. Until 008 exists, only root on the collector host can create tokens and revoke agents, and those actions are recorded in an append-only audit file that 008 later imports.

## Out of Scope

- Leg correlation logic (spec 007), metric calculations and analysis rules (spec 006), storage layout (spec 003).
- Several collectors sharing calls (ownership by Call-ID hash, forwarding between collectors, shared correlation summaries): deferred until a measured deployment exceeds one collector (Principle XI).
- Evaluating and delivering alerts (spec 009); the collector only records events and metrics.
- Sending on-demand capture and live audio instructions to agents (spec 010).
- User interface, authentication and data scopes (specs 005 and 008).
