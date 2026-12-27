# Feature Specification: Leg Correlation

**Feature Branch**: `007-leg-correlation`
**Created**: 2026-12-19
**Status**: Draft
**Input**: Join the legs of the same end-to-end call across proxies, B2BUAs and media servers, using deterministic methods when available and a configurable, clearly labeled similarity method when intermediate systems drop correlation headers.

## Context

A call crossing an SBC, a PBX and a contact-center media server produces several SIP dialogs with different Call-IDs. Some B2BUAs strip custom correlation headers (such as `X-CID`) and anchor media, so the trace is lost. Aztarn correlates legs with a ladder of methods from certain to probable (Principle I: probable results are always labeled).

This feature delivers its own screens inside the frame of 005 (005 FR-021): legs and their links in the call detail, and the correlation settings.

Related specifications: 001 (payload fingerprints), 002 (published call summaries), 003 (storage; this feature adds its own `leg_links` table there), 005 (display), 006 (normalized numbers).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Deterministic joins when identifiers exist (Priority: P1)

A call passes through the SBC (same Call-ID on both sides) and an Asterisk server that sets `X-CID` on the outgoing leg. The call detail shows all legs as one end-to-end call, linked as "certain".

**Why this priority**: Most environments carry at least one deterministic identifier; this covers them with zero ambiguity.

**Independent Test**: Golden captures with each deterministic identifier; verify groups and link methods.

**Acceptance Scenarios**:

1. **Given** two dialogs sharing an `X-CID` value (or a configured header), **When** correlation runs, **Then** they are linked with method "header" and confidence 100%.
2. **Given** Asterisk linkedid information available (through HEP extensions or AMI), **When** correlation runs, **Then** channels with the same linkedid are linked as certain.

---

### User Story 2 - Join legs through a B2BUA that drops headers (Priority: P1)

A contact-center media server receives a call and places a second leg, dropping all custom headers and anchoring media. Aztarn observes both legs from neighboring Linux nodes. Without any header, it links them because the first RTP packets entering the media server on one leg and leaving it on the other carry identical payloads; the link is shown as "very likely" with its confidence.

**Why this priority**: This is the scenario that existing tools cannot solve.

**Independent Test**: Golden captures of an anchoring B2BUA without transcoding and with transcoding; verify fingerprint links and similarity scores.

**Acceptance Scenarios**:

1. **Given** two legs whose first RTP payload fingerprints match in opposite directions through the same host, **When** correlation runs, **Then** they are linked with method "media fingerprint" and confidence above the configured threshold.
2. **Given** transcoding between legs, **When** fingerprints cannot match, **Then** the similarity method (if enabled) scores the pair and links it as "probable" only above its threshold.

---

### User Story 3 - Use the platform's own records (Priority: P2)

A platform records each call's path in its own database. An admin configures a read-only SQL query against that database returning pairs of identifiers (or numbers and times). Aztarn uses it to link legs with certainty.

**Why this priority**: Some platforms already know the answer; using it beats guessing.

**Independent Test**: Configure the external source against a test database with known pairs; verify links, rate limits and failure behavior.

**Acceptance Scenarios**:

1. **Given** an external source configured with a parameterized read-only query, **When** calls close, **Then** the query is executed in batches within its rate limit and returned pairs are linked with method "external".
2. **Given** the external database is unreachable, **When** correlation runs, **Then** other methods continue and the failure is reported, without blocking ingest.

---

### User Story 4 - Users confirm or reject probable links (Priority: P2)

An engineer sees a probable link at 82% and confirms it; another link at 71% is wrong and they reject it. The system records the feedback and adjusts the similarity weights for that environment.

**Why this priority**: Keeps probable links honest and improves them over time.

**Independent Test**: Apply confirmations and rejections to a labeled data set and verify precision improves without affecting deterministic links.

**Acceptance Scenarios**:

1. **Given** a probable link, **When** a user with permission rejects it, **Then** it is removed from the group, the rejection is audited, and the pair is never re-linked by the similarity method.
2. **Given** accumulated feedback, **When** the weights are recalibrated (manually triggered or scheduled), **Then** the change and its effect on a validation set are recorded.

### Edge Cases

- Several candidate pairs with similar scores (simultaneous calls to the same number): no link if the best candidate does not exceed the second by a configured margin.
- Calls transferred mid-call (REFER, re-INVITE to a new party): new legs join the group with the transfer marked.
- Conferences: groups can have more than two legs.
- Legs handled by different collectors: not applicable while one collector receives all sources (002 defers scale-out); correlation reads the summaries published through the 002 interface, so a later multi-collector deployment can extend it.
- Clock offsets between observation points: time windows account for measured or estimated offsets.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Correlation MUST run as a separate step over summaries of active and recently closed calls, independent of which collector owns each call.
- **FR-002**: The system MUST support these methods, each enabled or disabled independently, applied in order of certainty: (1) same Call-ID across proxies; (2) configured correlation headers (default `X-CID`, list configurable); (3) Asterisk linkedid or uniqueid relationships; (4) AMI bridge events from an Asterisk read-only manager connection with event filters; (5) external SQL source (read-only, parameterized, rate limited, batched); (6) RTP payload fingerprints of the first packets in opposite directions through the same host; (7) similarity scoring.
- **FR-003**: Similarity scoring MUST combine, with configurable weights: time between the incoming INVITE at a host and the outgoing INVITE from it, address continuity (destination of one leg equals source of the other), normalized number match with prefix rules, mirrored events (provisional, answer and BYE timing), SDP port relationships at the anchoring host, and media cadence or silence alignment when transcoding prevents fingerprint matching. It MUST be disabled by default.
- **FR-004**: Every link MUST store method, confidence (100% for deterministic methods), evidence summary and time; groups may contain more than two legs.
- **FR-005**: A probable link MUST only be created when its score exceeds the threshold and exceeds the next-best candidate by a configured margin.
- **FR-006**: Users with the corresponding permission MUST be able to confirm or reject links; rejections MUST prevent future similarity links for that pair; all feedback MUST be audited.
- **FR-007**: The system MUST offer recalibration of similarity weights from feedback, recording before and after precision on a validation set.
- **FR-008**: The AMI integration MUST use a read-only manager account, connect outbound from the agent or collector as configured, filter events at the source, and degrade gracefully when unavailable.
- **FR-009**: Correlation MUST never block ingest or call persistence; links may be added after a call is stored.
- **FR-010**: Correlation metrics MUST be exposed: links per method, probable links pending review, rejections, external source latency and errors.

### Key Entities

- **Correlation group**: ID, legs, creation time.
- **Link**: leg A, leg B, method, confidence, evidence, state (automatic, confirmed, rejected), actor.
- **External source**: connection settings (secret reference), query template, rate limit, mapping of returned columns.
- **Similarity model**: weights, threshold, margin, calibration history.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Deterministic methods link 100% of golden multi-leg calls that carry identifiers, with zero false links.
- **SC-002**: Media fingerprints link at least 98% of golden anchoring-B2BUA calls without transcoding, with zero false links.
- **SC-003**: With similarity enabled at default settings, false link rate on the labeled set is under 1%.
- **SC-004**: Correlation adds no measurable latency to call persistence (links appear within 10 seconds of the second leg closing).

## Testing Requirements

- Golden multi-leg captures: proxy, PBX with X-CID, B2BUA dropping headers with and without transcoding, transfers, conferences, simultaneous calls to the same number.
- Labeled data set for similarity precision and recall; regression test on weight changes.
- Integration tests with a test Asterisk AMI and a test external SQL source.

## Documentation Requirements

- Correlation methods explained with diagrams, configuration of each method, AMI read-only account setup, external SQL source examples, how to review probable links, in English and Spanish.

## Assumptions

- In the reference design there is no direct media, so RTP of both legs passes through observable hosts.

## Out of Scope

- Correlation across different organizations' systems without any shared observation point.
