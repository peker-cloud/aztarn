# Feature Specification: Leg Correlation

**Feature Branch**: `007-leg-correlation`
**Created**: 2026-12-19
**Status**: Draft (revised 2026-12-27)
**Input**: Join the legs of the same end-to-end call across proxies, B2BUAs and media servers, using deterministic methods when available and a configurable, clearly labeled similarity method when intermediate systems drop correlation headers.

## Context

A call that crosses an SBC, a PBX and a contact-center media server produces several SIP dialogs with different Call-IDs. Today Aztarn shows each one as a call of its own (001 to 006), and a person has to find the others by number and time. This feature finds them, says how it knows, and shows the whole route in one place, also while the call is in progress.

Two kinds of links exist, and are never mixed up (Principle I):

- **Deterministic**: an identifier observed in both legs, or given by the platform that joined them, says that they belong together.
- **Probable**: the legs resemble each other, in their media or in their signaling. A probable link always shows its method, its confidence and its evidence.

Dialogs that keep the same Call-ID through proxies are already one call since 002, observed at several points. They need no link.

Aztarn informs: a link is an observation with its evidence. Nothing is blocked, changed or triggered because of it, and the stored calls stay as they were captured.

This feature delivers its own screens inside the frame of 005 (005 FR-021): the legs and their links in the call detail, their mark in the lists, and the correlation settings.

Related specifications: 001 (payload fingerprints), 002 (published call summaries, live events), 003 (storage; this feature adds its own table of links), 004 (field `group`, API, permissions), 005 (frame, call detail), 006 (normalized numbers, trunks, media path analysis), 008 (permission to manage correlation and review links), 010 (export of a group), 012 (golden cases), 013 (cases).

## Clarifications

### Session 2026-12-27

- Q: The media fingerprint covers only the first packets of a stream. Should calls that waited in a menu or a queue also be linked by it? → A: Yes. When a new stream starts, the agent also fingerprints for a moment the streams in progress through the same host, within a fixed limit and with its cost measured (FR-011, decision D22, constitution 1.0.6).
- Q: How does Aztarn get the pairs that another platform knows? → A: The platform sends them to the API. Aztarn does not query databases of others (FR-017, decision D23).
- Q: Where are the correlation settings changed? → A: In the UI and the API, like the rules of 006. Addresses and credentials stay in the configuration file (FR-023, decision D23, constitution 1.0.6).

### Session 2026-12-28

- Q: When one call has three linked legs, should the live panel and the search show three rows or one? → A: One row per leg, as today, each with a mark that says how many legs there are and opens the whole call (FR-025).
- Q: When another platform sends a pair of Call-IDs, how long after the calls ended should Aztarn still accept it? → A: Up to 24 hours by default, configurable. Recent calls are linked at once; older ones are searched in the storage at a limited rate (FR-017).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - See the whole call in one place (Priority: P1)

An engineer opens the call that a customer reported. Above its flow they see that it is one of three legs: carrier to SBC and PBX, PBX to media server, and media server to agent. They open the view of the whole call, see the messages of the three legs in one flow and the media of each leg next to the others, and find in which stretch the loss appears.

**Why this priority**: This is the result people need. The methods of the other stories only feed it.

**Independent Test**: With calls whose links are given, open each leg and the whole call in both languages; compare the order, the labels and the measurements with those of each leg on its own.

**Acceptance Scenarios**:

1. **Given** a call with linked legs, **When** any of them is opened, **Then** the others are listed in the order in which they started, with their numbers, addresses, duration, final status, and the method, kind and confidence of the link, and each opens with one action.
2. **Given** the view of the whole call, **When** it is shown, **Then** the messages of every leg appear in one flow, each marked with its leg; inside a leg the causal order is kept, and between legs the order comes from corrected time, which the screen says.
3. **Given** a group with a probable link, **When** it is shown in a list, a flow or the API, **Then** it is labeled as probable with its confidence, never as certain.
4. **Given** two legs that are in progress, **When** they are linked, **Then** the live panel and an open call show it without reloading.
5. **Given** a person limited to some nodes, **When** a group has a leg that they cannot see, **Then** the screen says that there are legs outside their access, without any data of those legs.

---

### User Story 2 - Join legs that carry an identifier (Priority: P1)

A call passes through an Asterisk server that adds `X-CID` to the outgoing leg, or through equipment that keeps `Session-ID`. The legs appear linked from the first call, without configuring anything in Aztarn.

**Why this priority**: Many environments carry an identifier. It covers them without ambiguity and at almost no cost.

**Independent Test**: Golden captures with each identifier; verify groups, methods and evidence.

**Acceptance Scenarios**:

1. **Given** two dialogs with the same value in `X-CID` or another configured header, **When** the second one starts, **Then** they are linked with the method "header", as deterministic, and the evidence names the header, its value and both messages. It is the same when only the outgoing leg has the header and its value is the Call-ID of the incoming one, in progress or closed within the window.
2. **Given** a new INVITE that replaces another dialog (attended transfer), **When** it is observed, **Then** its leg is linked to the replaced dialog and marked as a transfer.
3. **Given** a header that carries the same constant value in every call, **When** it returns in later calls or too many share it, **Then** its links are withdrawn, it links nothing more, and the administrator can see which header and why.
4. **Given** a PBX that tries a second carrier after the first one answers 503, **When** the three legs carry the identifier, **Then** the group has the three, the failed attempt included.

---

### User Story 3 - Join legs through a B2BUA that drops headers (Priority: P1)

A contact-center media server receives a call and places a second leg. It drops every custom header and anchors the media. Aztarn observes both legs from Linux nodes next to it. Without any header, it links them because the audio that enters the media server on one leg leaves it on the other with identical payloads.

**Why this priority**: This is the scenario that existing tools do not solve.

**Independent Test**: Golden captures of an anchoring B2BUA: without transcoding, with it, with SRTP, with silence at the start, with the same recording in simultaneous calls, and with a wait in a queue before the second leg.

**Acceptance Scenarios**:

1. **Given** two legs through the same host, **When** payloads that enter it on one leg leave it on the other within the time window, **Then** they are linked with the method "media fingerprint", as probable, with the confidence and the number of payloads compared and equal.
2. **Given** payloads that say nothing about the call (digital silence, comfort noise, one payload repeated), **When** they are equal in two legs, **Then** they do not count as evidence.
3. **Given** simultaneous calls that play the same recording, **When** several pairs match equally well, **Then** none is linked by fingerprint alone.
4. **Given** transcoding, or encrypted media with different keys in each leg, **When** fingerprints cannot be compared, **Then** the leg says that this method could not be applied and why, and the other methods go on.
5. **Given** a caller who waited two minutes in a queue before the second leg started, **When** the second leg has media, **Then** both legs are linked by the audio of that moment, as if they had started together.

---

### User Story 4 - Use what the platform already knows (Priority: P2)

The PBX, or another platform, knows which legs belong together. An administrator connects the PBX, or lets the platform send the pairs it knows, and the legs are linked as deterministic.

**Why this priority**: Using the answer is better than estimating it, but it needs access to another system.

**Independent Test**: A test PBX and a test client that sends known pairs; verify links, limits, and what happens when they stop.

**Acceptance Scenarios**:

1. **Given** a connection to an Asterisk with a read-only account, **When** it joins two channels, **Then** their legs are linked with the method "platform", as deterministic.
2. **Given** a platform that sends a pair of Call-IDs, **When** both legs are known, **Then** they are linked with the method "external"; when one is not known yet, the pair waits for it, and after the window is counted as unmatched and creates nothing.
3. **Given** the PBX stops answering or the platform stops sending, **When** calls go on, **Then** the other methods continue, reception and storage are not affected, and the state of the source is visible with the time of its last data.

---

### User Story 5 - Estimate by similarity and review the links (Priority: P3)

An environment without identifiers and with transcoding enables the similarity method. An engineer sees a probable link at 82 % and confirms it; another one at 71 % joins two different calls and they reject it.

**Why this priority**: It is the last resort, it is off by default, and it depends on people reviewing it.

**Independent Test**: A labeled data set; apply confirmations and rejections, and verify the links, the record of each action and the effect of a recalibration.

**Acceptance Scenarios**:

1. **Given** a new installation, **When** calls arrive, **Then** the similarity method creates no link until an administrator enables it.
2. **Given** two candidates with nearly the same score, **When** the margin between them is below the configured one, **Then** none is linked.
3. **Given** a link, **When** a person with permission rejects it, **Then** the group no longer includes that leg through it, the action is recorded, and no probable method links that pair again.
4. **Given** a probable link, **When** a person confirms it, **Then** it shows who confirmed it and when, and keeps its method and its confidence.
5. **Given** enough reviewed links, **When** an administrator asks for a recalibration, **Then** they see the proposed values and their precision before and after over the reviewed links, and nothing changes until they apply it.

### Edge Cases

- A leg is linked to two groups that were separate: they become one group. A rejection can divide a group again. Links to a group from before keep working.
- Conferences and queues that ring many phones: a group has a maximum number of legs; what exceeds it is counted and said on screen.
- One leg closes hours before the other: legs are compared while they are in progress or closed within the window (FR-030). A leg outside it is only linked by a pair that another platform sends (FR-017).
- Transfers during the call (REFER, INVITE with Replaces, re-INVITE to another party): new legs join the group, marked as a transfer when the signaling says so.
- An identifier chosen by whoever sends the call: a caller from outside can copy a header value. The evidence shows where each value was observed, and an administrator can ignore a header when it comes from given trunks.
- Clock offsets between nodes: windows take the measured or estimated offset into account. A node without a usable offset widens nothing: its legs are linked only by identifiers.
- The collector restarts: calls in progress are lost as 002 says; the links of stored calls remain.
- The day of one leg was removed by retention: the group shows the remaining legs and says that others have expired.
- A call that enters and leaves the same host with the same Call-ID (hairpin) is still one call.
- Signaling only, without media observed: fingerprints are reported as not applicable, not as without match.

## Requirements *(mandatory)*

### Functional Requirements

Numbers FR-001 to FR-010 are stable; later requirements continue the sequence inside their group.

**Methods**

- **FR-001**: Correlation MUST run as a separate step over summaries of active and recently closed calls, independent of which collector owns each call. It MUST try to link a leg when it starts, when its media or identifiers change and when it closes, not only at close.
- **FR-002**: The system MUST support these methods, each enabled or disabled independently, applied in order of certainty: (1) headers with the same value, from a configurable list, or whose value is the Call-ID of the other leg; (2) references that SIP itself makes to another dialog (`Replaces`); (3) what an Asterisk platform publishes about the channels it joins (linkedid and bridges); (4) pairs of Call-IDs sent by another platform; (5) media fingerprints; (6) similarity. Methods 1 to 4 are deterministic, and 5 and 6 are probable. The same Call-ID across proxies is not a method: it is one call (002).
- **FR-012**: A new installation MUST link legs without configuring anything: methods 1, 2 and 5 are enabled, and the list of headers contains `X-CID` and `Session-ID` (RFC 7989, compared by its two identifiers in any order, an empty one never matching). Method 3 needs a connection, method 4 needs a platform that sends its pairs, and method 6 needs an administrator to enable it.
- **FR-013**: Headers MUST be read from the messages that the collector already receives, from agents and from HEP sources alike, without configuring the agents.
- **FR-014**: A value shared by more legs than a group can have, or that returns after every leg that had it ended, MUST stop linking and its links MUST be withdrawn. It MUST be counted and shown to the administrator with the name of its header. A header MUST be ignorable per trunk of origin.
- **FR-015**: A media fingerprint match MUST need payloads that enter a host on one leg and leave it on the other within a time window, and a minimum number of different payloads. Silence, comfort noise and repeated payloads MUST NOT count. A host with several addresses MUST be recognized when an agent runs on it, and an administrator MUST be able to define the others. Its confidence MUST be derived from the payloads compared and equal, by a documented formula.
- **FR-011**: When a new stream starts through a host, the agent MUST also fingerprint, for a short time, streams already in progress through that host, so that a caller who listened to a menu or waited in a queue is linked with the second leg. The number of streams, packets and time MUST have fixed limits with safe defaults, on-demand capture and live listening MUST have priority over it, what exceeds the limits MUST be counted and reported under FR-016, and payloads MUST NOT be kept. It MUST be possible to turn it off on each agent. A collector MUST accept agents that do not do it yet. It needs one node that sees the media of both legs; otherwise the leg says so (FR-016).
- **FR-030**: Except for the pairs of FR-017, legs MUST be compared while they are in progress and for a window after they close, 5 minutes by default and configurable.
- **FR-003**: Similarity MUST only compare legs with address continuity (the destination of one is the source of the other), a limited number for each leg. Its score MUST combine, with configurable weights: time between the INVITE that enters a host and the one that leaves it, normalized numbers with the rules of 006, mirrored events (provisional responses, answer and BYE), relation of media ports at the anchoring host, and alignment of media and silence. A value that was not observed MUST NOT count for or against. It MUST be disabled by default.
- **FR-005**: A probable link, of either method, MUST only be created when it exceeds its threshold and exceeds the next-best candidate by a configured margin.
- **FR-016**: When a method that is enabled could not be applied to a leg (encrypted or transcoded media, no media observed, no usable clock, limit reached), the leg MUST say so with the reason. "Not linked" and "could not be evaluated" MUST be distinguishable, on screen and in the API. A link that is withdrawn MUST say why.

**External sources**

- **FR-008**: The connection to an Asterisk platform MUST use a read-only account, be opened by the collector and never by an agent (Principle IV: an agent connects only to its collector), support encryption, ask only for the events it needs, and degrade gracefully when unavailable. More than one platform MUST be supported.
- **FR-017**: Other platforms MUST be able to send pairs of Call-IDs, one or many in a request, through the API, with a permission that allows nothing else. Pairs MUST be accepted within limits of rate and size, validated as untrusted input, and accepted again without effect when repeated. Pairs MUST be accepted for calls that ended up to 24 hours before (configurable): recent calls are linked at once, and older ones are searched in the storage by exact Call-ID, at a limited rate and without delaying the searches of people. A pair MUST wait for a leg that is not known yet, within the window of FR-030. The answer MUST say what was accepted and what was refused, and why. Aztarn does not query databases of others.
- **FR-018**: Credentials of a source MUST be read from the environment or a file, never shown, logged or included in a diagnostic bundle. The state of each source (connected, last data, unmatched pairs, last error) MUST be visible to those who manage correlation.

**Links and groups**

- **FR-004**: Every link MUST store both legs, method, kind (deterministic or probable), confidence (only for probable links), evidence and time. When several methods find the same pair, the most certain one is shown and the others are kept as further evidence. Groups may contain more than two legs.
- **FR-019**: Every group MUST have an identifier that keeps working in links and searches after the group grows or joins another one.
- **FR-009**: Correlation MUST never block reception or storage; links may be added after a call is stored. A stored call MUST NOT be rewritten: links are stored on their own, are kept as long as one of their calls, and are included in backups.
- **FR-020**: Links MUST NOT change the statistics of 006: each leg still counts in its trunks. The measurements and findings of a leg stay its own.
- **FR-021**: What correlation keeps in memory (legs, identifiers, fingerprints, candidates) and the number of legs per group MUST be bounded, with counters. Under pressure it gives way to receiving and storing calls, and the affected legs are reported as not evaluated (FR-016).

**Review**

- **FR-006**: Users with the corresponding permission MUST be able to confirm or reject the links of stored calls, and to undo both. A rejection MUST prevent future probable links for that pair. It MUST NOT delete the link: it stays visible on request as rejected, with who and when. All feedback MUST be audited; if the record cannot be written, the action MUST NOT take place.
- **FR-022**: A list of the probable links pending review MUST be available, by time, method and confidence, leading to both legs side by side.
- **FR-007**: The system MUST offer recalibration of similarity weights from feedback, only when an administrator asks for it. It MUST show precision before and after on reviewed links that were not used to calculate the proposal, MUST require a documented minimum of them, MUST apply only when confirmed, and MUST allow returning to the previous values and to the initial ones.

**Settings**

- **FR-023**: Methods, headers, limits, thresholds, margins and weights MUST each have one home, be validated, apply to new calls without a restart and leave a record of who changed them, with the values before and after. Addresses and credentials of sources stay in the configuration file. Everything else is changed in the UI and the API, by those with the permission, under the rules of 006 FR-027, and is part of the backups.

**Screens, search and API**

- **FR-024**: The call detail MUST list the legs of the group and offer the view of the whole call: one flow with every leg marked, and the media path analysis of each leg side by side, in the order of the route when it is known. The order between messages of different legs comes from corrected time and MUST be stated as such. The raw SIP of each leg follows the same permission and record as when it is opened on its own. A large group MUST load in parts.
- **FR-025**: The live panel and the search results MUST keep one row per leg, so that every row matches the filter and the totals agree with the statistics. A row with linked legs MUST show their number in a mark that opens the whole call. The field `group` of the search language (004) MUST become measured, also for calls in progress and for calls linked after they were stored. A call without links has no value; searching for those (`group:none`) is refused with an explanation, because it would compare every call of the range.
- **FR-026**: The kind of link MUST be told by text and not only by color, and its confidence MUST NOT be colored as if it were an error (005 FR-006).
- **FR-027**: Everything the screens show or change MUST be available in the API under the rules of 004, with the permission "manage correlation and review links" of 008 FR-007 for reviews and settings. Whoever can view a leg can view its links. A limit to nodes applies to each leg: of the others it is only said that they exist.

**Operation**

- **FR-010**: Correlation metrics MUST be exposed: links per method, probable links pending review, rejections, legs not evaluated by reason, values over the limit, memory in use, and errors and time since the last event of each source. Numbers, identities and header values MUST NOT appear in metrics or logs.
- **FR-028**: Correlation MUST be available in server and standalone modes with the same results.
- **FR-029**: The agent MUST stay within its budgets of the constitution, with its cost before and after this feature measured and published.

### Key Entities

- **Leg**: one call of 002, by its internal identifier.
- **Correlation group**: the legs that links join, calculated from them. The identifier of any of its legs leads to it.
- **Link**: leg A, leg B, method, kind, confidence, evidence, further evidence, transfer mark, state (automatic, confirmed, rejected, withdrawn), who and when.
- **Evidence**: header and value with both messages; reference to a dialog; channels or bridge; external pair; payloads compared and equal; or the partial scores of similarity.
- **Source**: name, kind (PBX that Aztarn connects to, or platform that sends pairs), connection settings (secret by reference), limits, state.
- **Similarity model**: weights, threshold, margin, version, history of recalibrations.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Deterministic methods link 100 % of golden multi-leg calls that carry identifiers, with zero false links.
- **SC-002**: Media fingerprints link at least 98 % of golden calls through an anchoring B2BUA without transcoding or encryption, with zero false links, including the cases of a wait in a queue, of silence and of the same recording in simultaneous calls.
- **SC-003**: With similarity enabled at default settings, the false link rate on the labeled set is under 1 %. The share of real pairs it finds is measured and published.
- **SC-004**: At the sustained load, correlation adds at most 10 ms to the time that a batch of calls takes to be written, of the second that a batch can wait. A link is visible at most 5 seconds after its evidence was received, with both legs in progress or closed within the window. Pairs for older calls are linked within 1 minute when no others are waiting.
- **SC-005**: At the sustained load of 003 SC-007, with the methods that are on by default, no received message is dropped and the collector stays within its budgets, idle ones included.
- **SC-006**: On a new installation, two legs with the same `X-CID` or `Session-ID` appear linked without a single configuration step.
- **SC-007**: From any leg, a person reaches the whole call with one action. For a group of 4 legs and 200 messages it opens in under 500 ms at p95.
- **SC-008**: In golden legs whose media cannot be compared, 100 % say so with the right reason, and none is linked by fingerprint.
- **SC-009**: An engineer who has never used Aztarn says, in under 2 minutes and without reading documentation, which legs a call has and which of them was linked as probable.

## Testing Requirements

- Golden multi-leg captures: proxy, PBX with `X-CID`, `Session-ID`, constant header value, B2BUA dropping headers with and without transcoding, SRTP, silence at the start, same recording in simultaneous calls, wait in a queue, second carrier after a failure, blind and attended transfers, conference, simultaneous calls to the same number. The expected links are reviewed by a person, as 012 requires.
- Labeled data set for similarity precision and recall; regression test on weight changes.
- Integration tests with a simulated platform and a simulated external source, including slow, malformed and hostile input. Fuzz targets for every new parser of external input.
- Same results in both storages and both modes, groups that join and divide, legs on different days, expired legs, backup and restore.
- Access tests for every new screen, endpoint and action, including groups with legs outside the access of the person; browser, accessibility and script injection tests of 005.
- Benchmarks for SC-004, SC-005, SC-007 and FR-029, with streams that start all the time on a busy node.

## Documentation Requirements

- Correlation methods explained with diagrams, what each one needs to have observed and what it cannot join; how to make a PBX carry an identifier, as the first recommendation; configuration of each method; read-only account of the Asterisk platform; sending pairs from another platform, with examples; how to read confidence and review links; recalibration; in English and Spanish.

## Assumptions

- In the reference design there is no direct media, so the RTP of both legs passes through observable hosts.
- The agents already compute payload hashes for the first packets of each stream (001 FR-012) and forward messages unchanged, which is enough for methods 1 and 2, and for method 5 when both legs start together. FR-011 needs a change of the agent.
- An Asterisk platform can publish the Call-ID of each channel with its events, with one setting on its side. The plan verifies it for the supported versions; without it, method 3 cannot match channels with legs.
- HEP does not carry the linkedid of Asterisk. It is only available through method 3.
- The confidence of similarity is a score, not a measured probability. The documentation says so.
- Until 008, the permission belongs to API tokens, as in 004 to 006.

## Out of Scope

- Correlation across different organizations' systems without any shared observation point.
- Linking calls that were stored before this feature.
- Queries to databases of other platforms.
- Linking two calls by hand, and automatic changes of the similarity weights.
- Joining the statistics of the legs into one attempt per end-to-end call.
- Exporting a group (010) and pinning it to a case (013).
- Audio comparison beyond hashes of payloads.
