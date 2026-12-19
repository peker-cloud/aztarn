# Feature Specification: Web UI

**Feature Branch**: `005-web-ui`
**Created**: 2026-12-19
**Status**: Draft
**Input**: A professional, modern web interface embedded in the binary: live panel, call detail with an exact call flow, search, nodes and alerts, administration, and an About screen, in English with a full Spanish translation, updated live without heavy frontend tooling.

## Context

The UI is server-rendered HTML with minimal JavaScript and no build step (Principle VII), live data over Server-Sent Events, WebSocket only for audio. All captured content is rendered as escaped text (Principle IV). Every string comes from message catalogs (Principle VIII). The visual language is defined in `docs/design/ui-reference.md`: a current take on the classic Aqua desktop look (translucent sidebar, soft shadows, subtle depth on controls, alternating rows, system font, a single blue accent), professional and dense, not a generic template.

Related specifications: 002 (live events), 004 (search and API), 006 (quality views), 007 (legs), 008 (login, permissions), 009 (alerts screens), 010 (export and audio actions).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Live panel shows what is happening now (Priority: P1)

An operator opens the live panel and sees: counters (calls in progress, calls today, ASR, NER, one-way media rate), a concurrency chart for the last hour with active calls, calls with active findings and the same hour last week, the list of calls in progress with two thin bars per call for RTP packets in each direction (a near-empty bar in the alert color makes one-way media evident), and a quality strip per trunk in 30-minute cells. The sidebar lists trunks and nodes with status and clock offset.

**Why this priority**: The live view is the first screen and the main reason to replace existing tools.

**Independent Test**: Drive the collector with a synthetic live scenario including one-way media and packet loss; verify each widget shows the expected values and updates within 2 seconds.

**Acceptance Scenarios**:

1. **Given** calls in progress, **When** counters change, **Then** the list and bars update at most once per second per call without reloading the page.
2. **Given** thousands of active calls, **When** the panel is open, **Then** the server sends only the filtered, paginated subset and deltas; the browser never receives the full set.
3. **Given** a red cell in the quality strip, **When** the operator clicks it, **Then** the search screen opens with that trunk and time window pre-filled.

---

### User Story 2 - Call detail tells the story of one call (Priority: P1)

An engineer opens a call and sees its ladder diagram with one lane per node, each message in causal order, duplicates merged, time corrections marked (for example "+4 ms, clock offset of node ast03"), legs distinguished (a probable leg drawn dashed with its confidence). Clicking a message shows its raw SIP. Beside it: the diagnostics panel (findings with rule, measured value, threshold and evidence links; suggestions only if the user's assistance level includes them), the media path analysis table comparing network measurements at each observation point with RTCP per stream, and packets per second for each direction. Actions: live audio monitoring, on-demand RTP capture, share link, export pcapng or evidence package.

**Why this priority**: This is the core diagnostic tool.

**Independent Test**: Open golden calls (normal, one-way media, forked, multi-leg with probable link, long call with 5,000 messages) and verify rendering, ordering, markers and responsiveness.

**Acceptance Scenarios**:

1. **Given** a call with 5,000 messages, **When** it is opened, **Then** the ladder renders progressively with virtualized rows and stays responsive (scrolling at display refresh rate on the reference laptop).
2. **Given** a SIP message whose display name contains HTML or script, **When** it is shown, **Then** it appears as literal text and nothing executes.
3. **Given** a call in progress, **When** its detail is open, **Then** new messages and counters appear live.

---

### User Story 3 - Search screen (Priority: P1)

The search screen has a single search field where filters become tokens (`to: *8888`, `trunk: carrier-a`, `finding: media.one-way`), a mandatory time range, saved searches in the sidebar, a separate deep search panel, paginated results with alternating rows, selection for bulk export and a "compare two calls" action.

**Why this priority**: Finding calls is the second most frequent task.

**Independent Test**: Run the documented search examples through the UI and compare with API results.

**Acceptance Scenarios**:

1. **Given** a typed query, **When** the user presses Enter, **Then** the query is parsed into tokens, errors are highlighted at the exact position, and results load.
2. **Given** two selected calls, **When** "compare" is used, **Then** a side-by-side view highlights differences in headers, SDP, codecs and timing.

---

### User Story 4 - Nodes, alerts and administration (Priority: P2)

An admin manages nodes (enroll agent, add HEP or heplify source with a ready-to-copy command, revoke), alert rules with on/off switches and firing state, destinations, retention and archive settings, correlation settings, users, roles, tokens, SSO and the audit log.

**Why this priority**: Required to operate the system without editing files.

**Independent Test**: Perform each admin action through the UI and verify the effect through the API and audit log.

**Acceptance Scenarios**:

1. **Given** an admin adds a heplify node, **When** they save, **Then** the UI shows the exact heplify command with collector address, transport, node ID, name and key.
2. **Given** a user without admin permissions, **When** they open an admin URL directly, **Then** the server returns a forbidden page and logs the attempt.

---

### User Story 5 - English or Spanish, by user (Priority: P2)

A user switches their language to Spanish in their profile; every screen, number and date format follows. Another user keeps English.

**Why this priority**: Constitution Principle VIII.

**Independent Test**: Render every screen in both languages with a test that fails on missing keys or hard-coded strings.

**Acceptance Scenarios**:

1. **Given** a user preference of Spanish, **When** any screen renders, **Then** all UI text is Spanish and numbers use Spanish formatting, while SIP methods, codes and headers stay untranslated.
2. **Given** no user preference, **When** a user logs in, **Then** the browser language is used if supported, otherwise English.

---

### User Story 6 - About screen (Priority: P3)

Any user opens "About" from the sidebar and sees the Aztarn icon, name, version (with commit and build date), a quotation, the license, a link to the source code and the author: Benjamín Peker, https://peker.cloud.

**Why this priority**: Attribution and transparency; minimal effort.

**Independent Test**: Open About and verify each field, including the version embedded at build time.

**Acceptance Scenarios**:

1. **Given** any authenticated user, **When** they open About, **Then** the dialog shows name, version, license, source link and authorship exactly as specified.

### Edge Cases

- Network interruption: the live stream reconnects automatically and shows a discreet "reconnecting" state; no data is shown as current while stale.
- Very long header values and huge SDP bodies: wrapped and truncated with "show more", without breaking layout.
- Calls whose detail expired: summary shown with a notice.
- Small screens: usable down to 1024 px wide; on phones, lists and call summaries remain readable (the ladder scrolls horizontally).
- Users with reduced-motion preference: no animations.
- Browser without JavaScript: login and static pages work; live features show a message.

## Requirements *(mandatory)*

### Functional Requirements

**General**

- **FR-001**: The UI MUST be served by the collector from assets embedded in the binary, with compression, cache headers and fingerprinted asset names.
- **FR-002**: The UI MUST use server-rendered HTML with progressive enhancement and plain JavaScript modules, with no build step and no third-party CDN.
- **FR-003**: Live updates MUST use Server-Sent Events with server-side filtering and at most one update per call per second; WebSocket MUST be used only for audio (spec 010).
- **FR-004**: All captured content (SIP, SDP, headers, numbers, user agents) MUST be rendered as escaped text. The UI MUST work under a strict Content Security Policy without inline scripts or styles.
- **FR-005**: Every visible string MUST come from the message catalogs (`en`, `es`); dates, times and numbers MUST be formatted by user locale and time zone.
- **FR-006**: The UI MUST follow `docs/design/ui-reference.md` (layout, tokens, components, states) and the terminology in `docs/speckit/terminology.md`, meet WCAG 2.1 AA contrast, be fully keyboard operable, and provide ARIA labels for icon-only controls.
- **FR-007**: The UI MUST offer optional keyboard shortcuts inspired by sngrep (navigate calls, open call, toggle raw view, search) documented in a help overlay.
- **FR-008**: The UI MUST provide light and dark themes, defaulting to the operating system preference.

**Screens**

- **FR-009**: Login: local credentials, second factor when required, SSO buttons when configured, generic error messages that do not reveal whether a user exists.
- **FR-010**: Live panel: counters, last-hour concurrency chart (active, with active findings, same hour last week), active calls list with per-direction RTP bars and highest finding severity, per-trunk quality strip with clickable cells, sidebar with trunks and nodes (status, counts, clock offset).
- **FR-011**: Call detail: ladder diagram with lanes per node, causal order, merged duplicates, correction markers, leg styles with confidence, virtualized rendering, raw SIP pane, diagnostics panel (findings with evidence, profile in use, re-evaluate with another profile, acknowledge, suppress), media path analysis table, per-direction packets-per-second chart, actions (live audio monitoring, on-demand RTP capture, share link with expiry, export pcapng and evidence package), notes and pin (for incident and root-cause work).
- **FR-012**: Search: token-based query field with inline errors, time range, saved searches, deep search panel with progress and cancel, paginated results, selection, bulk export, compare two calls.
- **FR-013**: Quality and analytics: heatmap by trunk and time window for a chosen metric (ASR, NER, SRD p95, one-way media rate, loss, MOS) colored against configured thresholds, baseline comparison (versus same weekday and time in previous weeks), drill-down to calls.
- **FR-014**: Nodes: list with input type, mode, message rate, clock offset, correlation method, destinations, status; enroll agent (token generation), add HEP or heplify source (generated command), revoke.
- **FR-015**: Alerts: rules with switch and state, destinations, silences, history.
- **FR-016**: Administration: retention and archive, analysis rules, profiles, scope overrides, suppressions and default assistance level, correlation, number normalization and trunk definitions, users, roles, tokens, SSO, settings, audit log viewer with filters.
- **FR-017**: About dialog: icon, name "Aztarn", version, commit and build date embedded at build time, the quotation "All the business of war, and indeed all the business of life, is to endeavour to find out what you don't know by what you do." attributed to the Duke of Wellington (Spanish catalog: "Todo el oficio de la guerra, y en verdad todo el oficio de la vida, consiste en tratar de descubrir lo que no se sabe a partir de lo que se sabe." — Duque de Wellington), the license ("GNU AGPL-3.0-or-later" linking to the license text), a source code link, and "Benjamín Peker · https://peker.cloud". The dialog does not explain the product name or the icon.
- **FR-017a**: The interface MUST show a "Source code" link in the About dialog and in the sidebar footer, pointing to the Corresponding Source of the running version. The URL MUST be configurable (`server.source_url`; default: the official repository at the tag or commit of the running version) so that modified versions point to their own source, as required by Section 13 of the AGPL. The same URL MUST be returned by the API version endpoint and printed by `aztarn version`.
- **FR-018**: Each screen MUST be reachable by URL with its filters encoded, so links can be shared (subject to permissions).

**Performance**

- **FR-019**: Initial page weight (HTML, CSS, JS, excluding data) MUST stay under 300 KB compressed.
- **FR-020**: The ladder diagram MUST virtualize rows and render incrementally for calls with thousands of messages.

### Key Entities

- **View state** (filters, range, selection) encoded in URLs; **User preferences** (language, time zone, theme, page size, shortcuts on/off, assistance level); **Share link** (call reference, expiry, creator).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: First meaningful paint of the live panel under 1 second on the reference laptop over a LAN.
- **SC-002**: Live updates appear within 2 seconds of capture at p95.
- **SC-003**: A call with 5,000 messages opens in under 1 second and scrolls smoothly.
- **SC-004**: Zero missing translation keys and zero hard-coded UI strings (enforced by test).
- **SC-005**: Automated accessibility checks report zero WCAG 2.1 AA violations on every screen.
- **SC-006**: XSS test corpus injected through SIP fields produces zero script execution.

## Testing Requirements

- Browser end-to-end tests (headless) for every user story in both languages and both themes.
- XSS corpus through SIP fields; CSP violation reporting enabled in tests.
- Accessibility automated checks per screen.
- Visual regression snapshots for key screens.

## Documentation Requirements

- User guide per screen with screenshots in English and Spanish; keyboard shortcuts; how to read the ladder diagram, the diagnostics panel and the media path analysis table.

## Assumptions

- Users access the UI through a VPN or management network (spec 012 security guidance).

## Out of Scope

- Native mobile apps. Custom dashboards beyond the built-in screens (delegated to Grafana via spec 009).
