# Feature Specification: Export, On-Demand Capture and Audio

**Feature Branch**: `010-export-capture-audio`
**Created**: 2026-12-19
**Status**: Draft
**Input**: Export any call as pcapng readable by Wireshark, tcpdump and sngrep, produce an evidence package for carriers and providers, capture full RTP on demand with bounded quotas, and listen to calls recorded on demand or live, all under permissions and audit.

## Context

Carriers and providers often refuse unfamiliar tools and ask for "a pcap". Aztarn stores raw SIP with addresses and timestamps, so it can regenerate captures. RTP payload is not stored by default (Principle II), so audio requires explicit, bounded on-demand capture.

This feature delivers its own screens inside the frame of 005 (005 FR-021): export, capture and audio actions.

Related specifications: 001 (agent capture and live forward commands), 003 (storage and retention of captures), 005 (actions), 008 (permissions and audit).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Give a carrier a pcap they trust (Priority: P1)

An engineer exports a call under investigation. They download a zip with a pcapng that opens in Wireshark showing the full SIP exchange per capture point, an ASCII call flow in sngrep style, and a plain-text report with response codes, session request delay, RTP packets per direction, loss, jitter, RTCP values and the findings with their thresholds.

**Why this priority**: Evidence for third parties is a daily need.

**Independent Test**: Export golden calls; open the pcapng with Wireshark command-line tools, tcpdump and sngrep in tests; compare decoded SIP with the stored messages.

**Acceptance Scenarios**:

1. **Given** a stored call, **When** exported as pcapng, **Then** each capture node appears as a separate interface, packets carry original addresses, ports and corrected timestamps, and per-packet comments note corrections and decrypted-TLS origin.
2. **Given** SIP that was captured as clear-text duplicates of TLS, **When** exported, **Then** it is written as UDP to port 5060 so any tool decodes it, with a comment stating its origin.
3. **Given** the classic pcap option, **When** selected, **Then** a pcap readable by older tools is produced.

---

### User Story 2 - Capture full audio for a while when needed (Priority: P1)

A carrier asks for RTP. An engineer creates a capture rule: calls to trunk X for the next hour, or calls involving number Y, or a specific live call. Agents on the media path store those calls' RTP in their own quota-limited folder. Those calls then export with audio, and Wireshark's RTP tools work on them.

**Why this priority**: Required for audio disputes; must be safe for hosts.

**Independent Test**: Create rules with each target type; verify only matching calls are captured, quotas and durations are enforced by the agent, and exports include RTP.

**Acceptance Scenarios**:

1. **Given** a capture rule with a one-hour limit, **When** it expires, **Then** agents stop capturing even if the collector is unreachable.
2. **Given** an agent reaching its capture disk quota, **When** more RTP arrives, **Then** it stops capturing for that rule, reports it, and telephony is unaffected.
3. **Given** an agent configured to refuse remote capture, **When** a rule targets it, **Then** the rule shows that node as refused.

---

### User Story 3 - Listen to a call (Priority: P2)

A user with the listen permission plays a captured call in the browser, each direction separately or mixed. For a call in progress, they start live listening: the agent forwards that call's RTP to the collector for a bounded time and the browser plays it over WebSocket.

**Why this priority**: Fast confirmation of media impairments; sensitive, so permission-gated and audited.

**Independent Test**: Play golden captured calls with G.711 A-law and µ-law, and other supported codecs; test live listening with a synthetic call; verify audit records.

**Acceptance Scenarios**:

1. **Given** a captured G.711 call, **When** played, **Then** audio decodes in the browser with per-direction controls.
2. **Given** SRTP with SDES keys present in the stored SDP, **When** played by a user with the listen permission, **Then** it is decrypted for playback; keys are never shown to users without that permission.
3. **Given** live listening, **When** its maximum duration is reached or the user stops, **Then** the agent stops forwarding immediately.

### Edge Cases

- Calls whose detail expired: export unavailable with a notice (or from archive if configured).
- Multi-leg groups: export one leg or the whole group in one file with interfaces per node.
- DTLS-SRTP (WebRTC): not decryptable; stated in the export summary.
- Codecs without an available decoder: export still works; playback reports unsupported codec.
- Very large exports (bulk selection): background job with progress, size limit and expiry.

## Requirements *(mandatory)*

### Functional Requirements

**Export**

- **FR-001**: The system MUST export one call, one correlation group or a selection of calls as pcapng (default) or classic pcap, regenerating Ethernet, IP, UDP or TCP framing from stored addresses, ports and timestamps.
- **FR-002**: pcapng exports MUST use one interface per capture node and per-packet comments for time corrections, deduplication and decrypted-TLS origin.
- **FR-003**: SIP originally carried over TLS (captured as clear-text duplicates) MUST be written as UDP to port 5060 with a comment.
- **FR-004**: The evidence package MUST be a zip with the capture file, an ASCII call flow in sngrep style, and a text report (call identifiers, timeline, response codes, SRD, release initiator and cause, RTP per direction, loss, jitter, RTCP values, findings with rule, measured value, threshold and profile, clock offset corrections), with its language selectable (English or Spanish). Suggestions are excluded unless explicitly selected.
- **FR-005**: Bulk exports MUST run as background jobs with size and count limits, progress, cancellation and expiring download links.

**On-demand RTP capture**

- **FR-006**: Users with permission MUST be able to create capture rules targeting a trunk, a number (normalized), a node, or a specific live call, with a maximum duration and maximum size.
- **FR-007**: The collector MUST send capture instructions to agents on the media path through their existing connections; agents MUST enforce duration, size and their local disk quota independently.
- **FR-008**: Agents MUST write captured RTP sequentially with large buffers to a dedicated directory with quota and file rotation, and report capture status.
- **FR-009**: Captured RTP MUST be retrievable by the collector for export and playback over the agent's connection, and MUST be deleted by the agent according to capture retention.

**Playback and live listening**

- **FR-010**: G.711 A-law and µ-law MUST be decoded in the browser. Other codecs MUST be decoded on the collector when a license-compatible pure-Go decoder is available; otherwise playback reports the codec as unsupported.
- **FR-011**: Live listening MUST request the owning agent to forward the call's RTP for a bounded duration, relay it over WebSocket to the authorized browser session only, and stop on user action, timeout, call end or permission revocation.
- **FR-012**: SRTP with SDES keys MUST be decryptable for playback and export when keys exist in stored SDP; keys MUST be stored separately from user-visible SIP and visible only with the listen permission.
- **FR-013**: Every export, capture rule, playback and live listening session MUST be audited (spec 008).

### Key Entities

- **Export job**, **Evidence package**, **Capture rule** (target, limits, state per node), **Capture file** (node, call, size, retention), **Listening session** (user, call, start, end, reason).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 100% of golden exports decode in Wireshark command-line tools, tcpdump and sngrep without errors, and decoded SIP matches stored messages byte for byte (excluding framing).
- **SC-002**: Agents never exceed their capture quota or rule limits in tests, including with the collector unreachable.
- **SC-003**: Live listening audio starts within 2 seconds and stops within 1 second of the stop action.
- **SC-004**: Every listening session and export produces an audit record (100% in tests).

## Testing Requirements

- Export golden tests verified with external decoders in a test container; SRTP decryption tests with known keys; capture rule limit tests on agents; live listening end-to-end test; permission and audit tests.

## Documentation Requirements

- Export guide for engineers and for sending evidence packages to carriers and providers, capture rules guide with safety limits, listening guide with legal and privacy notes, supported codecs, in English and Spanish.

## Assumptions

- Media passes through hosts with agents (no direct media) when on-demand capture is required.

## Out of Scope

- Continuous recording of all calls (Aztarn is not a call recorder).
