# Feature Specification: Quality Metrics, Call Diagnostics and Analytics

**Feature Branch**: `006-quality-analytics`
**Created**: 2026-12-19
**Status**: Draft (revised 2026-12-26)
**Input**: Turn RTP counters, RTCP reports and SIP signaling into standard quality and session metrics; compare measurements across observation points per leg (media path analysis); produce configurable, evidence-backed findings per call with optional suggestions; and aggregate metrics per minute by trunk, destination and node for heatmaps, baseline comparisons and alerts.

## Context

Calls are captured, stored, found and shown (001 to 005). What is missing is what they add up to: how the media of a call was at each point of its path, which observations deserve a look, and how a trunk behaves over hours and weeks.

Two independent sources of media quality exist: what the network shows at each observation point (the counters of the agents) and what endpoints report (RTCP and RTCP-XR, seen by an agent or received over HEP). Comparing them shows where degradation is first observed. Signaling yields session metrics (RFC 6076) and release information (RFC 3326, Q.850).

Diagnostics follow Constitution Principle XIV (Measure, Explain, Never Decide): rules produce findings with evidence, every rule is configurable, the default profile is conservative, interpretation is optional, and nothing acts automatically. Wording follows Principle XV and `docs/speckit/terminology.md`. Aztarn informs: it shows complete information and leaves the conclusion to the person.

A capture is often incomplete: a node sees one direction only, media goes directly between endpoints, an agent dropped data, a source sends only signaling. A rule that takes "not observed" for "did not happen" produces false findings. Because of that, every rule states what it needs to have observed, and says "not evaluated" with the reason when it did not.

All of this runs in the collector. The agent does no new work on the telephony host.

This feature delivers its own screens inside the frame of 005 (005 FR-021): trunks, findings, the diagnostics panel, quality views and concurrency history. It also delivers 005 FR-013 and the parts of 005 FR-010 and FR-011 that were left to it.

Related specifications: 001 (counters, RTCP), 002 (assembly and close), 003 (storage), 004 (search fields, API, tokens and permissions), 005 (frame and views), 007 (legs), 008 (users, tenants and scopes), 009 (alerts may reference metrics and findings), 012 (golden cases), 014 (rules over traffic outside calls).

## Clarifications

### Session 2026-12-27

- Q: Where are rules, profiles, overrides, trunks and normalization changed? → A: From the UI and the API, with permission, validation and a record of each change (FR-027; decision D20, constitution 1.0.4). They are not in the configuration file.
- Q: Are findings produced only when a call ends? → A: One-way media and no media are also evaluated while the call is in progress, marked as provisional and evaluated again at close (FR-026).
- Q: Do the default thresholds color values and findings? → A: Every threshold has a default and works from the first call. Color appears for those that an administrator set or confirmed, which takes one action (FR-034, FR-042).
- Q: Does a call that crosses two carriers with the same Call-ID belong to one trunk or to both? → A: To both: an incoming and an outgoing trunk at most. It counts once in each and once in the totals (FR-022).
- Q: Does ASR have a default threshold? → A: No: it shows its value and its difference from previous weeks, and an administrator can set a threshold for all or per trunk. NER keeps a default. Thresholds only mark values and produce findings; they send nothing (FR-042).
- Q: When somebody acknowledges a finding, for whom does it leave the pending list? → A: For the whole team. The list opens with the pending ones, the acknowledged ones are one action away, and it can be undone (FR-015).
- Q: How does an existing token get the new permissions? → A: With a command on the server that changes the permissions of a token and keeps its identity. The upgrade gives no permission by itself (FR-043).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Media path analysis (Priority: P1)

An engineer investigates a report of poor audio quality. The media path analysis table shows, per stream and direction: packets, loss, burst loss and jitter measured at each observation point, and the loss, jitter, round-trip time and RTCP-XR values reported by the endpoints. Measurements above their thresholds are marked with the threshold value. The table indicates the first segment where degradation is observed (for example, between the SBC and the far endpoint) as an observation, together with the measurements that support it. A chart shows packets, loss and jitter over the duration of the call.

**Why this priority**: Comparing observation points is the main diagnostic capability enabled by combining agent measurements with RTCP.

**Independent Test**: Golden captures with loss injected at known segments; verify the measurements per observation point and the first segment with observed degradation.

**Acceptance Scenarios**:

1. **Given** a call with network measurements at two observation points and RTCP from both endpoints, **When** the analysis is shown, **Then** both sources appear side by side per stream and direction, and the first segment with observed degradation is indicated with its supporting values and thresholds.
2. **Given** a stream without RTCP, **When** the analysis is shown, **Then** endpoint fields show "not reported", never zero.
3. **Given** the assistance level "Metrics only", **When** the table is shown, **Then** measurements and thresholds are shown without the segment indication.
4. **Given** observation points whose order along the path cannot be established, **When** the analysis is shown, **Then** the measurements are shown and no segment is indicated, with the reason.
5. **Given** a codec for which no reference parameters exist, **When** the analysis is shown, **Then** the estimated MOS reads "not estimated" with the reason.
6. **Given** a call with loss only between minutes 3 and 4, **When** its chart is shown, **Then** the loss appears in that interval, and selecting it shows the messages of the same moment.

---

### User Story 2 - Configurable call diagnostics (Priority: P1)

An administrator reviews the analysis rules. The default profile is Conservative: one-way media after answer and no media after answer are enabled at Warning, ACK timeout pattern at Warning, codec negotiation failure at Notice; loss, jitter and estimated MOS rules are enabled only as Info. For one trunk with known high jitter, the administrator raises the jitter threshold. An engineer sets their own assistance level to "Findings" (no suggestions). Opening a call shows each finding with its rule, measured value, threshold and links to the evidence.

**Why this priority**: Findings must help without generating false alarms; every environment has different norms.

**Independent Test**: For each rule, golden captures that should and should not trigger it under each profile; configuration override tests per scope; UI tests per assistance level.

**Acceptance Scenarios**:

1. **Given** the Conservative profile, **When** a call on hold (SDP `sendonly` or `inactive`) has media in one direction only, **Then** no one-way media finding is produced.
2. **Given** a call where one direction carries zero RTP packets for longer than the rule's minimum duration after answer, outside negotiated hold, and that direction passes through a point that counts RTP, **When** the call is analyzed, **Then** a "One-way media" finding is produced with the direction, start time, packet counts per direction, threshold and links to the stream series.
3. **Given** a rule disabled for a trunk, **When** calls on that trunk are analyzed, **Then** that rule produces no findings for them, and the scope override is visible in the rule list.
4. **Given** an engineer with assistance level "Findings with suggestions", **When** a finding is shown, **Then** suggestions (possible causes and next checks) appear in a separate, collapsible section, labeled as suggestions.
5. **Given** a stored call, **When** an engineer re-evaluates it with the Strict profile, **Then** the findings for that profile are shown for comparison without changing the stored findings.
6. **Given** a call whose media went directly between the endpoints, or whose nodes send only signaling, **When** it is analyzed, **Then** no media finding is produced, and the panel says that those rules were not evaluated and why.
7. **Given** a call without findings, **When** the panel is shown, **Then** it lists what was evaluated and what was not; it does not say that the call was good.
8. **Given** a new installation where nothing was configured, **When** a call with one-way media ends, **Then** its finding appears at Warning with the default threshold, in neutral colors; **When** an administrator confirms the thresholds, **Then** findings and values above them get the color of their severity.
9. **Given** a call in progress whose media stops in one direction, **When** the minimum duration of the rule passes, **Then** the live panel and the open call show the finding as provisional; **When** the call ends, **Then** the finding evaluated at close takes its place.
10. **Given** two administrators who edit the same rule, **When** the second one saves, **Then** the change is refused, with what the first one changed in view.

---

### User Story 3 - Quality over time by trunk (Priority: P1)

An operator views the quality heatmap: one row per trunk, one cell per 30 minutes, for the chosen metric (ASR, NER, PDD p95, one-way media rate, loss, MOS), relative to the configured thresholds. A cell above threshold at 15:30 for one trunk leads, with one click, to the calls of that window.

**Why this priority**: Patterns across many calls point to trunks, routes and time windows; this is the entry point to diagnosis.

**Independent Test**: Synthetic traffic with a known window of injected loss and jitter; verify aggregates and heatmap values against raw calls.

**Acceptance Scenarios**:

1. **Given** aggregates for the last 12 hours, **When** the heatmap renders, **Then** each cell's value equals the aggregate computed from the underlying calls, is readable as a number, and its mark reflects the configured thresholds.
2. **Given** the baseline comparison option, **When** selected, **Then** each cell shows its difference against the same weekday and time in previous weeks, and says how many weeks had data.
3. **Given** a cell with fewer calls than the minimum sample, **When** it is shown, **Then** it shows its value and number of calls, marked as few calls, and is not compared with a threshold.
4. **Given** a window without data because the collector was not running, **When** the heatmap renders, **Then** the cell reads "no data", different from a window without calls.
5. **Given** a new installation, **When** ASR is chosen, **Then** each cell shows its value without a threshold mark, and with the baseline option its difference once a previous week has data.

---

### User Story 4 - Consistent numbers and trunks (Priority: P1)

An administrator defines trunks (by IP and port ranges, node and optional header matches) and number normalization rules per trunk. Before saving, they see which recent calls each definition would match and how their numbers would be written. Searches, aggregates and correlation then treat equivalent number formats as the same number.

**Why this priority**: Without normalization, search and correlation miss matches. Everything shown by trunk needs the definitions, so this story comes before Story 3.

**Independent Test**: Apply rule sets to raw numbers and compare with expected normalized forms; verify search hits.

**Acceptance Scenarios**:

1. **Given** normalization rules for a trunk, **When** a call on that trunk is stored, **Then** both raw and normalized numbers are stored and searchable.
2. **Given** a change in rules, **When** saved, **Then** it applies to new calls; existing calls keep their stored forms (documented).
3. **Given** two definitions that match the same call, **When** it is assigned, **Then** the one with the highest priority wins on each side of the call, and the preview shows the overlap before saving.
4. **Given** no trunk is defined, **When** the quality views are opened, **Then** they work by node, and addresses that carry many calls are offered as candidates for a trunk.
5. **Given** a proxy between two carriers that keeps the Call-ID, **When** a call comes in from one and goes out through the other, **Then** it counts in both trunks, once in the totals, and a search by either trunk finds it.

---

### User Story 5 - Work through the findings (Priority: P2)

An engineer opens the list of findings of the last hours, filters by rule, severity and trunk, opens the calls, and acknowledges what was reviewed. A trunk under maintenance produces one known finding; they suppress that rule for the trunk until tomorrow.

**Why this priority**: Reviewing calls one by one does not scale. The calls can also be found with the search (`finding:`, `severity:`), so it is not needed for the first version.

**Independent Test**: Load calls with known findings; verify list, filters, acknowledgement, suppression, expiry and records through the UI and the API.

**Acceptance Scenarios**:

1. **Given** findings of several rules, **When** the list is filtered, **Then** it shows the same calls as the equivalent search.
2. **Given** a finding, **When** a person with permission acknowledges it, **Then** it leaves the pending list of everybody, the call shows who did it, when and their note, and the finding itself does not change; **When** it is undone, **Then** it is pending again.
3. **Given** a suppression for a rule, a trunk and a period, **When** new calls match it, **Then** the finding is stored and marked as suppressed, does not count as active, and the suppression is visible in the list and in the rule until it expires by itself.

---

### User Story 6 - Concurrency history (Priority: P2)

An operator who plans capacity sees how many calls were in progress at each moment of the last weeks, in total and by trunk and node, with the same period of the previous week behind.

**Why this priority**: Sizing trunks and explaining a saturation needs the past; until now only the present number is shown.

**Independent Test**: Synthetic traffic with a known profile of simultaneous calls; compare the maximum and mean per minute with the expected ones.

**Acceptance Scenarios**:

1. **Given** traffic with a known peak, **When** the chart is shown at any resolution, **Then** the peak is visible with its value and time, also when many minutes are joined in one point.
2. **Given** a restart of the collector, **When** the chart is shown, **Then** the interval reads as without data, not as zero calls.

### Edge Cases

- Transcoding between legs (different codecs and packetization): expected packet rates adapt per leg.
- Comfort noise and silence suppression: silence periods are reported separately and never counted as loss; one-way media rules consider negotiated VAD/CN.
- RTCP with missing or inconsistent SSRC mapping; RTCP-XR present only on some endpoints. Reported values outside what the standard allows are shown as reported and not used by rules.
- Very short calls (under the configured minimum duration): metrics shown, rules requiring duration not evaluated, marked "insufficient data".
- Early media before answer measured separately from post-answer media.
- Rule or threshold changes: stored findings keep the rule version and thresholds used; re-evaluation uses current settings.
- Incomplete captures: calls seen from the middle on, evicted, closed by a shutdown of the collector, with messages over the limit, or whose node dropped data while they lasted: rules that need the missing part are not evaluated.
- Fax (T.38), video and other media that is not voice: measured where they are RTP; MOS and the rules about voice do not apply to them.
- Several SSRCs, a change of codec or a change of address in the middle of a call: the measurements keep one total per direction and each part can be told apart.
- Encrypted media: the counters work; what needs the payload is not available.
- Late messages that arrive after a call was stored: shown with the call; stored findings do not change and the panel says so.
- A call that is put on hold while a provisional finding is open: the finding ends at that moment, with its times.
- A call whose detail expired: its stored findings are shown; evidence links and re-evaluation say that the detail is no longer there.
- A proxy that retries a failed call through another carrier with the same Call-ID: the attempts are visible in the diagram, and the call counts only in the trunk that answered or was tried last (documented).
- A trunk that is renamed, redefined or deleted: past calls keep the trunk they were stored with.
- A call that passes through an SBC as two dialogs: until 007 links them, each one is a call with its own trunk, and counts as one attempt in each trunk.
- A person limited to some nodes: values by trunk count only the calls of those nodes, and the screen says so.

## Requirements *(mandatory)*

### Functional Requirements

Numbers FR-001 to FR-023 are stable; later requirements continue the sequence inside their group. Until 007 joins dialogs, a leg is one call as 002 defines it.

**Media metrics**

- **FR-001**: For each stream and direction, the system MUST compute from network measurements: packets, bytes, packet loss (count and percent), maximum burst loss, interarrival jitter per RFC 3550 (mean and maximum), out-of-order and duplicate packets, silence periods, and media start and stop times, separated into early media and post-answer media. When the separation has less precision than a packet, its precision MUST be documented.
- **FR-002**: The system MUST compute from RTCP: fraction lost, cumulative lost, interarrival jitter, round-trip time from LSR and DLSR, and RTCP-XR VoIP metrics (RFC 3611: loss and discard rates, burst and gap metrics, R-factor, MOS-LQ, MOS-CQ) when present.
- **FR-003**: The system MUST estimate R-factor and MOS with the ITU-T G.107 E-model from network measurements when RTCP-XR is absent, and label them as estimated. The estimate MUST state the delay it assumed when none was measured, and MUST NOT be made for a codec without published reference parameters.
- **FR-004**: The system MUST store a per-stream time series (configurable resolution, default 5 seconds) in the call detail block. Its number of points per call MUST be bounded; a longer call MUST get a coarser resolution, not a truncated series.

**Session metrics**

- **FR-005**: The system MUST compute per call: Session Request Delay / post-dial delay (to first 18x and to 2xx), answer time, session duration, Session Disconnect Delay (RFC 6076), release initiator, and release cause (SIP status, Reason header per RFC 3326, Q.850 cause). Those that 002 already computes keep their meaning.
- **FR-006**: The system MUST compute per aggregate: attempts, ASR and NER (ITU-T E.411/E.425 definitions, documented), SER and SEER (RFC 6076), ACD, SRD distribution, failure response distribution by code and class, ineffective session attempts. Which SIP responses count as answered, rejected by the user or ineffective MUST be documented in one table. An attempt that repeats its INVITE after an authentication challenge, or that was observed by several nodes, MUST count once.

**Media path analysis**

- **FR-007**: For each leg, the system MUST present measurements from every observation point and endpoint reports side by side, mark values above their thresholds with the threshold, and indicate the first segment where degradation is observed, with the supporting values. This indication MUST be worded as an observation, MUST be hidden at assistance level "Metrics only" or "Off", and MUST NOT be made when the order of the observation points is not known.
- **FR-024**: The call detail MUST show the time series of each stream (packets per second, loss and jitter) aligned with the messages of the call, also as a table. It MUST reuse the media path analysis table of 005 and not add a second one.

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
- **FR-025**: Each rule MUST declare what it needs to have observed. When a call does not have it, the rule MUST produce no finding and MUST be reported as not evaluated, with its reason. In particular, a rule about absent media MUST only be evaluated when a point that counts RTP is on the path of that media, and did not drop data during the interval. "Finding", "evaluated, condition not met" and "not evaluated" MUST be distinguishable for each rule of a call, in the panel and in the API.
- **FR-009**: Every rule MUST be enabled or disabled individually and have configurable parameters and severity (Info, Notice, Warning, Critical), globally and with overrides per trunk (either side of the call) or node. Overrides per tenant arrive with 008. When several overrides apply to a call, the order in which they win MUST be fixed and documented. The effective configuration and the origin of each override MUST be visible.
- **FR-010**: The system MUST provide analysis profiles: Conservative (default; only rules backed by strong evidence enabled above Info, with conservative thresholds), Standard, Strict, and Custom. Profile contents and default thresholds MUST be documented, and administrators MUST be able to clone and edit profiles. The profiles that come with the product MUST NOT be editable, so that a later version can improve them.
- **FR-042**: A new installation MUST work without configuring anything of this feature: the Conservative profile is active, every rule and metric has a documented default threshold, except ASR, ACD and the number of calls, whose usual values depend on the business and which have one only when an administrator sets it, findings are produced and shown with the first calls, and the quality views work by node until there are trunks.
- **FR-011**: Each finding MUST include: rule ID and version, severity, measured value, threshold and parameters used, evidence references (messages, streams, reports, time ranges), confidence where applicable, and the profile that produced it. Findings MUST NOT be presented as root causes.
- **FR-012**: Users MUST be able to choose an assistance level (Off, Metrics only, Findings, Findings with suggestions); administrators MUST be able to set the default and the maximum allowed level. "Off" shows the measurements without thresholds or findings; "Metrics only" adds the thresholds. The level is one of the preferences of 005 and changes what the screens show, not what is computed or what the API answers. The initial default is "Findings".
- **FR-013**: Suggestions MUST come from a curated, versioned catalog linked to rules (possible causes and next checks), be localized, be shown separately from measurements and findings, and be disableable globally.
- **FR-014**: Findings MUST be computed at call close and stored with the call. Users MUST be able to re-evaluate a stored call with another profile on demand without modifying stored findings. The result of a re-evaluation is shown and not stored.
- **FR-026**: While a call is in progress, `media.one-way` and `media.none` MUST also be evaluated, under the same conditions as at close (FR-025). Their findings MUST be marked as provisional ("so far"), MUST appear on screen at most 5 seconds after the minimum duration of the rule has passed, and MUST stay visible with their end time when the media returns. They are not stored, acknowledged or counted in aggregates: the evaluation at close replaces them. The live panel MUST be able to filter by them. No other rule is evaluated before the close. Under pressure this evaluation MUST be the first to give way.
- **FR-015**: Users with permission MUST be able to acknowledge findings, with an optional note, and suppress a rule for a scope and time window; suppressions MUST be visible, expire as configured, and be audited. A suppressed finding MUST still be stored, marked as suppressed. An acknowledgement applies to everybody: the list of findings opens with those that are pending, and shows the acknowledged ones on request. Those with the permission MUST be able to undo it, and both actions MUST be recorded. It MUST NOT change the finding, the search results or the aggregates. An acknowledgement MUST last as long as its call. The number of suppressions MUST be bounded, and each MUST have an end.
- **FR-016**: Rule, profile, threshold and suppression changes MUST be audited and MUST NOT alter findings already stored. If the record cannot be written, the change MUST NOT take place.
- **FR-027**: Rules, profiles, overrides, trunks, destination groups, normalization and the limits of the assistance level MUST be changed from the UI and the API, by those with the permission, and MUST NOT also exist in the configuration file, so that each has one home. Every change MUST be validated as a whole before it applies, MUST apply to new calls without a restart, and MUST record who made it, when, and the values before and after. A change based on a version that somebody else has replaced meanwhile MUST be refused with that explanation. All of them MUST be readable and writable through the API as one document, to review them, keep them under version control or copy them to another installation. Each value MUST be returnable to its default with one action. If the saved definitions cannot be read, the collector MUST keep receiving and storing calls, use the defaults and record an event.
- **FR-017**: Findings MUST NOT trigger any action by themselves. Alerts (spec 009), captures (spec 010) and any external feed act only when an authorized user explicitly configures them to.
- **FR-018**: Rules MUST be implemented as independent units with their own tests, so rules can be added or changed without affecting others. A rule that fails on a call MUST NOT prevent the call from being stored or the other rules from running; it is reported as not evaluated and counted. 014 adds its rules to this catalog.

**Aggregates**

- **FR-019**: The collector MUST maintain per-minute aggregates by trunk, destination prefix group and node: session metrics (FR-006), counts of findings per rule and severity, loss and jitter distributions, MOS distribution, and concurrent calls (maximum and mean). The tenant is added by 008. The number of combinations per minute MUST be bounded, and what exceeds it MUST be joined under "other" and counted, never lost. The counts of traffic outside calls stay as 002 defines them. These aggregates MUST exist in total and for each node, trunk, destination group, trunk within a node and group within a node; a trunk crossed with a destination group is not aggregated. They MUST be kept per minute for 30 days and per quarter of an hour for 13 months.
- **FR-028**: Values that are shares of calls (one-way media, no media) MUST state what they are a share of, MUST count only calls where they could be observed, and MUST NOT depend on whether a rule is enabled or suppressed.
- **FR-020**: Aggregates MUST be computed in memory at call close and flushed once per minute, and once per quarter for that resolution. What a call adds to a minute that was already written MUST be written at the latest with the next quarter, and MUST be part of every value on screen before that. After a stop without warning, quarters MUST be completed from the stored minutes; any other recomputation from raw rows only through an explicit admin command. Concurrent calls are counted while calls are in progress. The command MUST NOT count a call twice, MUST say which days it cannot recompute because their calls have expired, and MUST give way to receiving and storing calls.
- **FR-029**: Percentiles over many minutes MUST be computed from the stored distributions, never by averaging percentiles, and their maximum error MUST be documented.
- **FR-021**: The system MUST provide baseline comparison (current window versus the same weekday and time in previous weeks; 4 by default) from aggregates. The comparison MUST follow the local time of the person across clock changes, and MUST say how many of the weeks had data.

**Trunks and normalization**

- **FR-022**: Administrators MUST be able to define trunks by IP and port ranges, nodes and optional header matches, with priorities for overlapping definitions. Each trunk has a stable name, with which calls are stored. A call has at most one incoming trunk (where it comes from) and one outgoing trunk (where it goes); either can be absent. On each side, the matching definition with the highest priority wins. The call counts once in each of its trunks and once in the totals, so the sum of the trunks can be higher than the total, and the screens MUST say so. When a call tries several destinations, its outgoing trunk is that of the one that answered, or of the last one tried. Searching by trunk MUST find the call by either side, and MUST allow asking for one side only. Calls without a trunk MUST be visible as such and not hidden.
- **FR-030**: Administrators MUST be able to group destinations by number prefix, for the aggregates; the longest prefix wins. Without groups, nothing is aggregated by destination.
- **FR-023**: Administrators MUST be able to define number normalization rules per trunk (E.164 conversion, prefixes added or removed), applied at ingest; raw numbers MUST always be kept. A number that no rule matches keeps the form that 003 gives it today.
- **FR-031**: Before saving trunks or normalization, administrators MUST be able to see their effect on recent calls, without changing them.
- **FR-032**: Aggregates and definitions of trunks MUST NOT be created automatically from traffic. Addresses with many calls and no trunk MAY be offered as candidates.

**Screens, search and API**

- **FR-033**: Inside the frame of 005 and under its rules, this feature MUST add: the quality view (heatmap, baseline comparison, trend of one trunk; 005 FR-013), the concurrency history, the list of findings, the diagnostics panel and time series in the call detail, the trunks with their present calls, and the rules with their effective configuration. To the live panel it adds, by trunk: calls in progress, ASR, NER, share of calls with one-way media and the quality strip of the last hours (005 FR-010). The panel MUST keep being useful without trunks.
- **FR-034**: The severity of a finding MUST always be written with its name. Colors MUST follow 005 FR-006: a value, cell or finding has the color of its severity only when the threshold behind it was set or confirmed by an administrator; with a default threshold it has the same text and mark in neutral colors. An administrator MUST be able to confirm all the thresholds in use, or those of one rule, with one action, which is recorded as a change. SIP error codes stay red in every case. The line of calls with findings in the concurrency chart follows this rule.
- **FR-035**: Every value in the quality views MUST lead to the calls behind it with one action, as a search that any person can edit. When the calls have expired and the aggregates remain, the screen MUST say so.
- **FR-036**: The fields `trunk`, `mos`, `finding` and `severity` of the search language (004) MUST become measured, also for calls in progress where they can be known. A call stored before this feature, or before its trunk was defined, has no value; it MUST NOT be shown as without findings.
- **FR-037**: Everything the screens show or change MUST be available in the API under the rules of 004. New permissions use the names of 008 FR-007: acknowledging findings, managing rules, profiles and suppressions, and managing settings for trunks and normalization. Metrics and findings are visible to those who can view the call. A limit to nodes MUST apply to aggregates, findings and concurrency.
- **FR-043**: Those allowed to administer the collector MUST be able to change the permissions of an existing token with a command on the server, to add or to remove them. The token keeps its secret, expiry, nodes, saved searches and preferences. The rules of 004 FR-035 on which permissions need others apply. The change MUST take effect on the next request, and what a removed permission allowed (live streams, deep searches) MUST end within 5 seconds. It MUST leave an audit record with the permissions before and after; without the record, the change MUST NOT take place. A revoked token cannot be changed. Upgrading MUST NOT give a permission to any token.

**Operation**

- **FR-038**: Analysis MUST give way to receiving and storing calls: under pressure, a call is stored with its metrics and its rules are reported as not evaluated, with a counter. What this feature keeps in memory MUST be bounded.
- **FR-039**: The agent MUST NOT use more processor or memory because of this feature.
- **FR-040**: The system MUST expose metrics of the analysis: time per call, rules evaluated, not evaluated by reason, and failed; findings by rule and severity; aggregate combinations in use. Numbers and identities MUST NOT appear in metrics or logs.
- **FR-041**: Definitions of trunks, normalization, profiles and overrides, acknowledgements and suppressions MUST be included in backups, and MUST be available in server and standalone modes with the same results.

### Key Entities

- **Stream metrics** (per direction and observation point; early and post-answer), **Stream time series**, **Endpoint report**, **Session metrics**.
- **Analysis rule** (ID, version, parameters, what it needs to have observed), **Analysis profile**, **Scope override** (trunk or node), **Finding** (stored, or provisional while the call is in progress), **Rule outcome** (finding, condition not met, not evaluated with its reason), **Suggestion**.
- **Acknowledgement** (who, when, note; one finding), **Suppression** (rule, scope, period, who).
- **Minute aggregate** (minute, trunk, destination group, node), **Concurrency** (maximum and mean per minute).
- **Trunk definition** (stable name, matches, priority; a call refers to one incoming and one outgoing at most), **Destination group**, **Normalization rule**.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: On the golden corpus with the Conservative profile, findings at Warning or above have zero false positives, and every golden case labeled with a Warning-level condition produces the expected finding.
- **SC-002**: Loss and jitter calculations match a reference implementation within 0.1 percentage points and 1 ms; E-model estimates match the reference within 0.1 MOS.
- **SC-003**: Heatmap and baseline values equal aggregates recomputed from raw calls in a verification test (exact match for counts; percentiles within the documented error, at most 10 %).
- **SC-004**: Computing metrics and findings at close adds under 1 ms per call on average on the reference hardware.
- **SC-005**: For every rule, enabling, disabling, changing thresholds and scope overrides take effect for new calls within one evaluation cycle (at most 5 seconds after saving), verified by tests.
- **SC-006**: In golden calls with an incomplete capture (one direction observed, media outside the observation points, signaling only, data dropped by a node), rules about absent media produce zero findings and 100 % are reported as not evaluated with the right reason.
- **SC-007**: The quality view for 12 hours and 50 trunks, and for 30 days of one trunk, shows its values in under 1 second at p95.
- **SC-008**: At the sustained load of 003 SC-007, this feature causes no drop of received messages, and the collector stays within its budgets, idle ones included.
- **SC-009**: The aggregates of one day with 50 trunks, 10 nodes and 20 destination groups take less than 5 % of the space of the calls of that day at the sustained load.
- **SC-010**: From a cell above its threshold, a person reaches the list of its calls with one action and the evidence of a finding with two more.
- **SC-011**: The agent stays within the variation between runs, in processor and memory, before and after this feature.
- **SC-013**: With 5,000 simultaneous calls, evaluating calls in progress adds at most 3 % of one processor core.
- **SC-014**: On a new installation, a call with one-way media produces its finding without a single configuration step.
- **SC-012**: An engineer who has never used Aztarn finds, in under 3 minutes and without reading documentation, on which trunk and in which period one-way media increased.

## Testing Requirements

- Golden captures per rule with positive and negative cases (including hold, transcoding, comfort noise, short calls, fax, direct media, one direction observed, signaling only) under each profile. The expected findings are reviewed by a person, as 012 requires.
- Reference implementation tests for RFC 3550 jitter and loss, RFC 3611 fields and the G.107 E-model.
- Configuration tests for scope overrides, profiles, assistance levels and suppressions.
- Aggregate verification test comparing flushed aggregates against raw rows, in server and standalone modes, with restarts, corrections and clock changes.
- Access tests for every new screen, endpoint and action, permissions added to and removed from a token in use, and browser, accessibility and script injection tests of 005 for the new screens.
- Benchmarks for SC-004, SC-007, SC-008, SC-009, SC-011 and SC-013.

## Documentation Requirements

- What to do after upgrading: giving the new permissions to existing tokens. Metrics glossary with standard references; media path analysis guide; analysis rule catalog with parameters, default thresholds per profile, what each rule needs to have observed and examples; how to tune profiles and overrides; assistance levels; suggestion catalog; trunk, destination and normalization configuration; reading the quality views and the concurrency history; all in English and Spanish following `docs/speckit/terminology.md`.

## Assumptions

- RTCP is present on many but not all endpoints; network measurements are the primary source when RTCP is missing.
- The agents of 001 already send cumulative counters about once per second and every RTCP report, which is enough for the time series and for telling early media apart with that precision. No change of the agent is expected.
- HEP sources give signaling and, some of them, RTCP; they have no network counters. Their calls have session metrics and endpoint reports only.
- Color for default thresholds waits for a confirmation because a limit that nobody chose is not yet a statement about that network; the numbers and names are there from the start.
- One configuration of rules, trunks and normalization serves the whole installation until 008 adds tenants.
- Calls, stored findings and aggregates keep the retention of 003 (30 days, with the call, and 13 months; per minute only the last 30 days of the aggregates of this feature).
- The stored call (003) already has fields for one trunk, MOS, findings and severity; the second trunk is a new field that past days do not have, and they are not rewritten.
- Rule IDs are those of FR-008; the examples of the golden case format (012) that write them differently are aligned when this feature is built.

## Out of Scope

- Speech analytics or audio content analysis.
- Automatic remediation of any kind.
- Joining the dialogs of one call through an SBC (007), tenants and scopes by trunk (008), alerts (009).
- Registration success and failure, OPTIONS reachability and scanning sources, which belong to 014.
- Applying new trunks, normalization or rules to calls already stored, except the re-evaluation of one call on demand.
- Custom dashboards (delegated to Grafana through 009).
