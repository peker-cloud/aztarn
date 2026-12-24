# Feature Specification: Quality Metrics, Call Diagnostics and Analytics

**Feature Branch**: `006-quality-analytics`
**Created**: 2026-12-19
**Status**: Draft
**Input**: Turn RTP counters, RTCP reports and SIP signaling into standard quality and session metrics; compare measurements across observation points per leg (media path analysis); produce configurable, evidence-backed findings per call with optional suggestions; and aggregate metrics per minute by trunk, destination and node for heatmaps, baseline comparisons and alerts.

## Context

Two independent sources of media quality exist: what the network shows at each observation point (agent or rtpengine counters) and what endpoints report (RTCP and RTCP-XR). Comparing them per leg shows where degradation is first observed. Signaling yields session metrics (RFC 6076) and release information (RFC 3326, Q.850).

Diagnostics follow Constitution Principle XIV (Measure, Explain, Never Decide): rules produce findings with evidence, every rule is configurable, the default profile is conservative, interpretation is optional, and nothing acts automatically. Wording follows Principle XV and `docs/speckit/terminology.md`.

This feature delivers its own screens inside the frame of 005 (005 FR-021): trunks, findings, the diagnostics panel, quality views and concurrency history.

Related specifications: 001 (counters, RTCP), 002 (assembly and close), 003 (storage), 005 (views), 007 (legs), 008 (permissions), 009 (alerts may reference metrics and findings).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Media path analysis per leg (Priority: P1)

An engineer investigates a report of poor audio quality. The media path analysis table shows, per leg, stream and direction: packets, loss, burst loss and jitter measured at each observation point, and the loss, jitter, round-trip time and RTCP-XR values reported by the endpoints. Measurements above their thresholds are marked with the threshold value. The table indicates the first segment where degradation is observed (for example, between the SBC and the far endpoint) as an observation, together with the measurements that support it.

**Why this priority**: Comparing observation points is the main diagnostic capability enabled by combining agent measurements with RTCP.

**Independent Test**: Golden captures with loss injected at known segments; verify the measurements per observation point and the first segment with observed degradation.

**Acceptance Scenarios**:

1. **Given** a call with network measurements at two observation points and RTCP from both endpoints, **When** the analysis is shown, **Then** both sources appear side by side per stream and direction, and the first segment with observed degradation is indicated with its supporting values and thresholds.
2. **Given** a stream without RTCP, **When** the analysis is shown, **Then** endpoint fields show "not reported", never zero.
3. **Given** the assistance level "Metrics only", **When** the table is shown, **Then** measurements and thresholds are shown without the segment indication.

---

### User Story 2 - Configurable call diagnostics (Priority: P1)

An administrator reviews the analysis rules. The default profile is Conservative: one-way media after answer and no media after answer are enabled at Warning, ACK timeout pattern at Warning, codec negotiation failure at Notice; loss, jitter and estimated MOS rules are enabled only as Info. For one trunk with known high jitter, the administrator raises the jitter threshold. An engineer sets their own assistance level to "Findings" (no suggestions). Opening a call shows each finding with its rule, measured value, threshold and links to the evidence.

**Why this priority**: Findings must help without generating false alarms; every environment has different norms.

**Independent Test**: For each rule, golden captures that should and should not trigger it under each profile; configuration override tests per scope; UI tests per assistance level.

**Acceptance Scenarios**:

1. **Given** the Conservative profile, **When** a call on hold (SDP `sendonly` or `inactive`) has media in one direction only, **Then** no one-way media finding is produced.
2. **Given** a call where one direction carries zero RTP packets for longer than the rule's minimum duration after answer, outside negotiated hold, **When** the call is analyzed, **Then** a "One-way media" finding is produced with the direction, start time, packet counts per direction, threshold and links to the stream series.
3. **Given** a rule disabled for a trunk, **When** calls on that trunk are analyzed, **Then** that rule produces no findings for them, and the scope override is visible in the rule list.
4. **Given** an engineer with assistance level "Findings with suggestions", **When** a finding is shown, **Then** suggestions (possible causes and next checks) appear in a separate, collapsible section, labeled as suggestions.
5. **Given** a stored call, **When** an engineer re-evaluates it with the Strict profile, **Then** the findings for that profile are shown for comparison without changing the stored findings.

---

### User Story 3 - Quality over time by trunk (Priority: P1)

An operator views the quality heatmap: one row per trunk, one cell per 30 minutes, colored by the chosen metric (ASR, NER, PDD p95, one-way media rate, loss, MOS) relative to the configured thresholds. A cell above threshold at 15:30 for one trunk leads, with one click, to the calls of that window.

**Why this priority**: Patterns across many calls point to trunks, routes and time windows; this is the entry point to diagnosis.

**Independent Test**: Synthetic traffic with a known window of injected loss and jitter; verify aggregates and heatmap values against raw calls.

**Acceptance Scenarios**:

1. **Given** aggregates for the last 12 hours, **When** the heatmap renders, **Then** each cell's value equals the aggregate computed from the underlying calls and its color reflects the configured thresholds.
2. **Given** the baseline comparison option, **When** selected, **Then** each cell shows its difference against the same weekday and time in previous weeks.

---

### User Story 4 - Consistent numbers and trunks (Priority: P2)

An administrator defines trunks (by IP and port ranges, node and optional header matches) and number normalization rules per trunk. Searches, aggregates and correlation then treat equivalent number formats as the same number.

**Why this priority**: Without normalization, search and correlation miss matches.

**Independent Test**: Apply rule sets to raw numbers and compare with expected normalized forms; verify search hits.

**Acceptance Scenarios**:

1. **Given** normalization rules for a trunk, **When** a call on that trunk is stored, **Then** both raw and normalized numbers are stored and searchable.
2. **Given** a change in rules, **When** saved, **Then** it applies to new calls; existing calls keep their stored forms (documented).

### Edge Cases

- Transcoding between legs (different codecs and packetization): expected packet rates adapt per leg.
- Comfort noise and silence suppression: silence periods are reported separately and never counted as loss; one-way media rules consider negotiated VAD/CN.
- RTCP with missing or inconsistent SSRC mapping; RTCP-XR present only on some endpoints.
- Very short calls (under the configured minimum duration): metrics shown, rules requiring duration not evaluated, marked "insufficient data".
- Early media before answer measured separately from post-answer media.
- Rule or threshold changes: stored findings keep the rule version and thresholds used; re-evaluation uses current settings.

## Requirements *(mandatory)*

### Functional Requirements

**Media metrics**

- **FR-001**: For each stream and direction, the system MUST compute from network measurements: packets, bytes, packet loss (count and percent), maximum burst loss, interarrival jitter per RFC 3550 (mean and maximum), out-of-order and duplicate packets, silence periods, and media start and stop times, separated into early media and post-answer media.
- **FR-002**: The system MUST compute from RTCP: fraction lost, cumulative lost, interarrival jitter, round-trip time from LSR and DLSR, and RTCP-XR VoIP metrics (RFC 3611: loss and discard rates, burst and gap metrics, R-factor, MOS-LQ, MOS-CQ) when present.
- **FR-003**: The system MUST estimate R-factor and MOS with the ITU-T G.107 E-model from network measurements when RTCP-XR is absent, and label them as estimated.
- **FR-004**: The system MUST store a per-stream time series (configurable resolution, default 5 seconds) in the call detail block.

**Session metrics**

- **FR-005**: The system MUST compute per call: Session Request Delay / post-dial delay (to first 18x and to 2xx), answer time, session duration, Session Disconnect Delay (RFC 6076), release initiator, and release cause (SIP status, Reason header per RFC 3326, Q.850 cause).
- **FR-006**: The system MUST compute per aggregate: attempts, ASR and NER (ITU-T E.411/E.425 definitions, documented), SER and SEER (RFC 6076), ACD, SRD distribution, failure response distribution by code and class, ineffective session attempts.

**Media path analysis**

- **FR-007**: For each leg, the system MUST present measurements from every observation point and endpoint reports side by side, mark values above their thresholds with the threshold, and indicate the first segment where degradation is observed, with the supporting values. This indication MUST be worded as an observation and MUST be hidden at assistance level "Metrics only" or "Off".

**Analysis rules and findings**

- **FR-008**: The system MUST provide a catalog of versioned analysis rules, each with a stable ID, name, description, parameters (thresholds, minimum duration, minimum samples), default severity per profile, and evidence it attaches. The initial catalog MUST include at least:
  - `media.one-way`: media in only one direction after answer, excluding negotiated hold or inactive, for longer than a minimum duration;
  - `media.none`: no media in either direction after answer for longer than a minimum duration;
  - `media.loss`: packet loss above threshold (network or endpoint report, selectable);
  - `media.jitter`: jitter above threshold;
  - `media.mos`: estimated or reported MOS below threshold;
  - `media.early-missing`: early media expected by configuration but absent;
  - `sdp.address-mismatch`: address in SDP or Contact differs from the observed source (possible NAT traversal issue);
  - `sdp.negotiation-failure`: 488 or 606 after an offer, or no common payload type;
  - `sip.ack-timeout`: 2xx retransmissions without ACK followed by session termination;
  - `sip.retransmissions`: request or response retransmissions above threshold;
  - `sip.auth-loop`: repeated authentication challenges above threshold;
  - `session.srd`: Session Request Delay above threshold;
  - `clock.offset-applied`: clock offset correction above threshold applied to a message of the call (Info).
- **FR-009**: Every rule MUST be enabled or disabled individually and have configurable parameters and severity (Info, Notice, Warning, Critical), globally and with overrides per tenant, trunk or node. The effective configuration and the origin of each override MUST be visible.
- **FR-010**: The system MUST provide analysis profiles: Conservative (default; only rules backed by strong evidence enabled above Info, with conservative thresholds), Standard, Strict, and Custom. Profile contents and default thresholds MUST be documented, and administrators MUST be able to clone and edit profiles.
- **FR-011**: Each finding MUST include: rule ID and version, severity, measured value, threshold and parameters used, evidence references (messages, streams, reports, time ranges), confidence where applicable, and the profile that produced it. Findings MUST NOT be presented as root causes.
- **FR-012**: Users MUST be able to choose an assistance level (Off, Metrics only, Findings, Findings with suggestions); administrators MUST be able to set the default and the maximum allowed level.
- **FR-013**: Suggestions MUST come from a curated, versioned catalog linked to rules (possible causes and next checks), be localized, be shown separately from measurements and findings, and be disableable globally.
- **FR-014**: Findings MUST be computed at call close and stored with the call. Users MUST be able to re-evaluate a stored call with another profile on demand without modifying stored findings.
- **FR-015**: Users with permission MUST be able to acknowledge findings and suppress a rule for a scope and time window; suppressions MUST be visible, expire as configured, and be audited.
- **FR-016**: Rule, profile, threshold and suppression changes MUST be audited and MUST NOT alter findings already stored.
- **FR-017**: Findings MUST NOT trigger any action by themselves. Alerts (spec 009), captures (spec 010) and any external feed act only when an authorized user explicitly configures them to.
- **FR-018**: Rules MUST be implemented as independent units with their own tests, so rules can be added or changed without affecting others.

**Aggregates**

- **FR-019**: The collector MUST maintain per-minute aggregates by trunk, destination prefix group, node and tenant: session metrics (FR-006), counts of findings per rule and severity, loss and jitter distributions, MOS distribution, concurrent calls (maximum and mean), and non-INVITE counters (OPTIONS, REGISTER success and failure, requests from scanning sources).
- **FR-020**: Aggregates MUST be computed in memory at call close and flushed once per minute; recomputation from raw rows only through an explicit admin command.
- **FR-021**: The system MUST provide baseline comparison (current window versus the same weekday and time in previous weeks) from aggregates.

**Trunks and normalization**

- **FR-022**: Administrators MUST be able to define trunks by IP and port ranges, nodes and optional header matches, with priorities for overlapping definitions.
- **FR-023**: Administrators MUST be able to define number normalization rules per trunk (E.164 conversion, prefixes added or removed), applied at ingest; raw numbers MUST always be kept.

### Key Entities

- **Stream metrics** (per direction and observation point), **Endpoint report**, **Session metrics**, **Analysis rule** (ID, version, parameters), **Analysis profile**, **Scope override**, **Finding**, **Suggestion**, **Acknowledgement**, **Suppression**, **Minute aggregate**, **Trunk definition**, **Normalization rule**.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: On the golden corpus with the Conservative profile, findings at Warning or above have zero false positives, and every golden case labeled with a Warning-level condition produces the expected finding.
- **SC-002**: Loss and jitter calculations match a reference implementation within 0.1 percentage points and 1 ms; E-model estimates match the reference within 0.1 MOS.
- **SC-003**: Heatmap and baseline values equal aggregates recomputed from raw calls in a verification test (exact match for counts).
- **SC-004**: Computing metrics and findings at close adds under 1 ms per call on average on the reference hardware.
- **SC-005**: For every rule, enabling, disabling, changing thresholds and scope overrides take effect for new calls within one evaluation cycle, verified by tests.

## Testing Requirements

- Golden captures per rule with positive and negative cases (including hold, transcoding, comfort noise, short calls) under each profile.
- Reference implementation tests for RFC 3550 jitter and loss, RFC 3611 fields and the G.107 E-model.
- Configuration tests for scope overrides, profiles, assistance levels and suppressions.
- Aggregate verification test comparing flushed aggregates against raw rows.

## Documentation Requirements

- Metrics glossary with standard references; media path analysis guide; analysis rule catalog with parameters, default thresholds per profile and examples; how to tune profiles and overrides; assistance levels; suggestion catalog; trunk and normalization configuration; all in English and Spanish following `docs/speckit/terminology.md`.

## Assumptions

- RTCP is present on many but not all endpoints; network measurements are the primary source when RTCP is missing.

## Out of Scope

- Speech analytics or audio content analysis.
- Automatic remediation of any kind.
