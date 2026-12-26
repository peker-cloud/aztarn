# Feature Specification: Web UI

**Feature Branch**: `005-web-ui`
**Created**: 2026-12-19
**Status**: Planned (2026-12-24)
**Input**: A professional, modern web interface embedded in the binary: live panel, call detail with an exact call flow, search, nodes and alerts, administration, and an About screen, in English with a full Spanish translation, updated live without heavy frontend tooling.

## Context

Until now a call is found with the API (004) or a command. This feature adds the screens that most people will use: find a call, understand what happened in it, and see what is happening now.

The UI is server-rendered HTML with minimal JavaScript and no build step (Principle VII), live data over Server-Sent Events, WebSocket only for audio. All captured content is rendered as escaped text (Principle IV). Every string comes from message catalogs (Principle VIII). The visual language is defined in `docs/design/ui-reference.md`: a current take on the classic Aqua desktop look (translucent sidebar, soft shadows, subtle depth on controls, alternating rows, system font, a single blue accent), professional and dense, not a generic template.

The UI has no privileges of its own. It shows what the API of 004 gives to the same person, under the same access decision, limits and access record.

Some screens and values need features that are not built yet. This feature delivers the frame (navigation, look, sessions, languages, live updates) and the screens whose data exists today. The later features deliver theirs inside that frame, as 004 decided for the endpoints. What each one adds is in FR-021. Nothing is shown empty or announced in advance: a screen appears when its feature does.

Related specifications: 002 (live events), 003 (storage), 004 (search, API, tokens and access record), 006 (metrics, findings, trunks, quality views), 007 (legs), 008 (users, roles, permissions, audit), 009 (alerts screens), 010 (export and audio actions), 012 (browser and security tests), 013 (notes, pinned calls, expiring share links).

## Clarifications

### Session 2026-12-24

- Q: Users and passwords belong to spec 008, which is not built. How do people sign in to the web interface until then? → A: With an API token of 004, exchanged for a browser session. The token is the identity and its permissions take the place of a role until 008 adds users. The order becomes 005, 006, 007, 008 (decision D19).
- Q: Is renewing a token needed now or later? → A: Now, in this feature. No specification had it, and a token that expires takes its private saved searches with it; from this feature on it would also take the preferences of a person (FR-032).
- Q: When someone opens a call, does the raw SIP load right away or when a message is selected? → A: When the first message is selected. The raw SIP of the call then loads and is recorded once for that visit; opening a call to see its diagram and measurements is not a reading of raw SIP.
- Q: How long does a browser stay signed in? → A: Until 12 hours without use, and 7 days at most; an open live panel alone is not use. A person can choose "monitoring screen" when signing in: that session shows only the live panel and lasts until its token expires.
- Q: Do the screens use the whole width of a large monitor? → A: Live panel, search, call detail and call comparison do. The other screens stay as a centered window of at most about 1384 px.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Sign in and stay in control of access (Priority: P1)

A person opens the address of the collector, identifies themselves, and gets the screens that their permissions allow. They can sign out, and an administrator can end their access at any time.

**Why this priority**: The screens show calls of real people. Nothing else can be used without this.

**Independent Test**: Request every screen and live stream without identity, with an expired or revoked one, without each permission, and limited to one node; compare with what the API answers to the same identity.

**Acceptance Scenarios**:

1. **Given** nobody is signed in, **When** any screen is opened by its URL, **Then** the sign-in screen appears, and after signing in the person arrives at the screen they asked for.
2. **Given** an identity that is wrong, expired or revoked, **When** it is used to sign in, **Then** the same message is shown for the three, and the attempt is recorded without the secret.
3. **Given** a live panel is open, **When** the identity behind it is revoked, **Then** no more data arrives after 5 seconds and the sign-in screen appears.
4. **Given** a person without the permission to view raw SIP, **When** they open a call, **Then** they see its flow and measurements, and a notice where the raw messages would be.
5. **Given** a token that expires in 10 days, **When** its owner signs in, **Then** a notice says the date and what to ask the administrator for; after the renewal they sign in with the new secret and find their saved searches and preferences.
6. **Given** a normal session with the live panel open and nobody using it, **When** 12 hours pass, **Then** the updates end and the sign-in screen appears; **Given** a monitoring screen, **Then** the panel stays, and opening a call or another screen from it asks to sign in.
7. **Given** another website open in the same browser, **When** it tries to make the browser act on Aztarn, **Then** the action is refused.

---

### User Story 2 - Find a call (Priority: P1)

A support engineer receives a complaint with a number and an approximate time. They type the number, choose the time range, and get the calls. The search field turns filters into tokens (`to:*8888`, `node:edge01`, `code:503`), helps with field names and values, and marks mistakes where they are.

**Why this priority**: It is what Aztarn is used for most, and where existing tools stop answering.

**Independent Test**: Run every documented search example through the UI and compare with the API results.

**Acceptance Scenarios**:

1. **Given** a typed query, **When** the user presses Enter, **Then** it becomes tokens and the results load; a mistake is marked at its exact position with its explanation, and what was typed is kept.
2. **Given** a person who does not know the search language, **When** they type only a number or a Call-ID, or use the assisted filters, **Then** they get the calls without learning any syntax.
3. **Given** a search that reaches its time limit, **When** the results appear, **Then** the screen says which part of the range was completely searched and offers to continue.
4. **Given** a range over the maximum, **When** the user searches, **Then** the screen states the maximum and offers the counts per minute for the whole range.
5. **Given** a field that this installation does not measure yet, **When** it is typed, **Then** the screen says so instead of showing an empty list.
6. **Given** a result list, **When** a call is opened and the user goes back, **Then** the list, its position and its filters are as they were.

---

### User Story 3 - Call detail tells the story of one call (Priority: P1)

An engineer opens a call and sees its ladder diagram with one lane per node, each message in causal order, duplicates merged, and time corrections marked (for example "+4 ms, clock offset of node ast03"). Selecting a message shows its raw SIP, which is loaded at that moment. Beside it: a summary (parties, times, setup delay, final status, release initiator and cause), and the media path analysis table, which puts the network measurements of each observation point next to the RTCP reports of each stream.

**Why this priority**: This is the core diagnostic tool.

**Independent Test**: Open golden calls (answered, rejected, forked, one-way media, observed from the middle on, without detail, with 5,000 messages) and verify order, markers, values and responsiveness against the golden results.

**Acceptance Scenarios**:

1. **Given** a call with 5,000 messages, **When** it is opened, **Then** the first messages are readable in under 1 second, and scrolling and keyboard navigation stay fluid.
2. **Given** a SIP message whose display name contains HTML or script, **When** it is shown anywhere, **Then** it appears as literal text and nothing executes.
3. **Given** a call in progress, **When** its detail is open, **Then** new messages and media counters appear live, the selected message stays selected, and the screen says when the call ends.
4. **Given** a call whose detail expired, is only in the archive or was never stored, **When** it is opened, **Then** the summary is shown with the reason, not an error.
5. **Given** a stream without RTCP reports, **When** the media table is shown, **Then** the missing values read as not observed, never as zero.
6. **Given** a call that was opened, **When** no message is selected, **Then** the access record has no reading of raw SIP; **When** several messages are selected during the same visit, **Then** it has exactly one.
7. **Given** a correction that was estimated and not measured, **When** it is marked, **Then** the mark says so, with its confidence.

---

### User Story 4 - Live panel shows what is happening now (Priority: P1)

An operator opens the live panel and sees the calls in progress, the calls of today, how the calls of the last hour ended compared with the same hour last week, and the list of calls in progress with two thin bars per call for the RTP packets of each direction: an almost empty bar beside a full one makes media in a single direction evident. The sidebar lists the nodes with their status and clock offset.

**Why this priority**: The live view is the first screen and the main reason to replace existing tools.

**Independent Test**: Drive the collector with a synthetic live scenario that includes media in one direction and packet loss; verify that each element shows the expected values and updates within 2 seconds.

**Acceptance Scenarios**:

1. **Given** calls in progress, **When** counters change, **Then** the list and bars update at most once per second per call without reloading the page.
2. **Given** thousands of active calls, **When** the panel is open, **Then** the browser receives only the calls it shows and the counters, never the full set.
3. **Given** a list that is updating, **When** the user points at, selects or moves to a row, **Then** rows do not move under the pointer or the focus; new calls are announced and shown on request.
4. **Given** a time step of the chart, **When** the user selects it, **Then** the search opens with that time window and outcome filled in.
5. **Given** the connection is lost, **When** it is not back within 5 seconds, **Then** the values are marked as not current, with the time of the last one, until it reconnects.
6. **Given** a filter typed in the panel, **When** it is applied, **Then** only matching calls appear, with the same language as the search.

---

### User Story 5 - Saved and deep searches (Priority: P2)

An engineer saves a search that they repeat every day, finds it in the sidebar and shares it with their colleagues. When they need a text inside the SIP messages, they start a deep search, see its progress and first matches, and keep working while it runs.

**Why this priority**: It makes daily work faster, but calls can be found without it.

**Independent Test**: Save, share, rename, run and delete a search; start, watch, leave, return to and cancel a deep search; verify the effects through the API.

**Acceptance Scenarios**:

1. **Given** a search on screen, **When** it is saved, **Then** it appears in the sidebar and running it gives the same query and a relative or fixed range.
2. **Given** a query with `header:`, **When** it is typed in the normal search, **Then** the screen offers to start a deep search and does not start it by itself.
3. **Given** a deep search that is running, **When** the user goes to another screen and comes back, **Then** its state, progress and matches are there; when it is paused or stopped by a limit, the screen says why.
4. **Given** a match, **When** it is opened, **Then** the call opens at the message that matched.

---

### User Story 6 - Nodes and state of the system (Priority: P2)

An administrator sees which nodes send data and how the collector is doing, connects a new agent, prepares the command for a HEP source, and revokes a node, without opening a terminal on the server.

**Why this priority**: Required to operate the system day to day; until this exists it is done with commands.

**Independent Test**: Perform each action through the UI and verify the effect through the API and the audit of administrative actions.

**Acceptance Scenarios**:

1. **Given** an administrator who adds an agent, **When** they confirm, **Then** the UI shows the exact enrollment command with its token, once, and its expiry.
2. **Given** an administrator who adds a heplify source, **When** they fill in its data, **Then** the UI shows the exact heplify command and, when it needs a key, the lines to add to the configuration; it does not claim that the source was created.
3. **Given** a node that is revoked, **When** the administrator confirms with the node's name in front of them, **Then** it is disconnected and the action is recorded.
4. **Given** a user without the permission, **When** they open an administration URL directly, **Then** the server refuses it and records the attempt, and the navigation does not offer it.
5. **Given** storage that is paused, a certificate close to its expiry or dropped data, **When** any screen is open for a person who can see the state of the system, **Then** a notice says it with a link to the detail.

---

### User Story 7 - English or Spanish, light or dark, by person (Priority: P2)

A person switches their language to Spanish; every screen, number and date format follows. Another person keeps English. Each one chooses theme, time zone and page size.

**Why this priority**: Constitution Principle VIII.

**Independent Test**: Render every screen in both languages and themes with a test that fails on missing keys or hard-coded strings.

**Acceptance Scenarios**:

1. **Given** a preference for Spanish, **When** any screen is shown, **Then** all UI text is Spanish and numbers use Spanish formatting, while SIP methods, codes and headers stay untranslated.
2. **Given** no preference, **When** a person signs in, **Then** the browser language is used if supported, otherwise English.
3. **Given** two people in different time zones, **When** they look at the same call, **Then** each sees times in their own zone, the zone is visible, and a link between them opens the same period.

---

### User Story 8 - Compare two calls (Priority: P3)

An engineer has a call that was answered and another that was rejected between the same parties. They select both and see them side by side, with the differences in headers, SDP, codecs and timing highlighted.

**Why this priority**: Saves time in difficult cases; the two calls can also be opened in two windows.

**Independent Test**: Compare golden pairs with known differences and verify that exactly those are highlighted.

**Acceptance Scenarios**:

1. **Given** two selected calls, **When** "compare" is used, **Then** equivalent messages are aligned, and differences are marked with a sign and not only with color.
2. **Given** values that always differ (tags, branches, Call-ID, sequence numbers), **When** two calls are compared, **Then** they are not marked unless the user asks for them.

---

### User Story 9 - About screen (Priority: P3)

Any user opens "About" from the sidebar and sees the Aztarn icon, name, version (with commit and its date), a quotation, the license, a link to the source code and the author: Benjamín Peker, https://peker.cloud.

**Why this priority**: Attribution and transparency; minimal effort. The source code link is required by the license.

**Independent Test**: Open About and verify each field, including the version embedded at build time.

**Acceptance Scenarios**:

1. **Given** any signed-in user, **When** they open About, **Then** the dialog shows name, version, license, source link and authorship exactly as specified.
2. **Given** a person who is not signed in, **When** they see the sign-in screen, **Then** the source code link is there too.

### Edge Cases

- Network interruption: the live stream reconnects by itself and shows a discreet "reconnecting" state; no data is shown as current while stale. After reconnecting, the screen shows the present state and does not add up events that it missed.
- The session ends while a screen is open: the filters are kept, and after signing in the person continues where they were.
- The collector is updated while a screen is open: the screen asks to be reloaded and never mixes two versions.
- Several tabs of the same person, and tabs in the background: all of them work; a tab that is not visible stops its live updates and catches up when it returns.
- Too many searches, streams or requests at the same time: the screen says which limit was reached and when to try again, and keeps what was typed.
- Very long header values, huge SDP bodies and messages with bytes that are not text: wrapped and truncated with "show more", without breaking the layout, and with a way to see the exact bytes.
- A call with more nodes than fit on the screen: the lanes scroll horizontally and the time column stays.
- A call that ends while it is being opened, or a link to a call that no longer exists or is outside the person's nodes: a page that says it is not available, equal in both cases.
- Day of a clock change in the person's time zone: repeated hours are told apart by their offset.
- Storage is not available: the live panel keeps working, and search says why it cannot answer.
- Small screens: usable down to 1024 px wide; on phones, lists and call summaries remain readable (the ladder scrolls horizontally).
- Users with reduced-motion preference: no animations.
- Browser without JavaScript: sign-in, search results, call summary and the list of messages work; live features show a message.

## Requirements *(mandatory)*

### Functional Requirements

Numbers FR-001 to FR-020 are stable; later requirements continue the sequence inside their group.

**General**

- **FR-001**: The UI MUST be served by the collector, in server and standalone modes, from assets embedded in the binary, with compression, cache headers and fingerprinted asset names. It MUST be possible to turn it off and keep the API.
- **FR-002**: The UI MUST use server-rendered HTML with progressive enhancement and plain JavaScript modules, with no build step. It MUST NOT request anything from other servers, so that it works in networks without Internet access.
- **FR-003**: Live updates MUST use Server-Sent Events with server-side filtering and at most one update per call per second; WebSocket MUST be used only for audio (spec 010). A page that is not visible MUST stop receiving them.
- **FR-004**: All captured content (SIP, SDP, headers, numbers, user agents, node names) MUST be rendered as escaped text. The UI MUST work under a strict Content Security Policy without inline scripts or styles, MUST NOT be embeddable in other sites, and MUST NOT send captured data in addresses to other sites.
- **FR-005**: Every visible string MUST come from the message catalogs (`en`, `es`); dates, times and numbers MUST be formatted by user locale and time zone. Errors MUST show their stable code with the translated text.
- **FR-006**: The UI MUST follow `docs/design/ui-reference.md` (layout, tokens, components, states) and the terminology in `docs/speckit/terminology.md`, meet WCAG 2.1 AA contrast, be fully keyboard operable, and provide accessible names for icon-only controls. State MUST never be told by color alone. SIP error codes (400 to 699) MUST be red wherever they are shown, without exceptions; no other observed value has a color without a threshold that an operator configured. The live panel, search, call detail and call comparison MUST use the full width of the browser; the other screens keep the maximum width of the reference.
- **FR-007**: The UI MUST offer optional keyboard shortcuts inspired by sngrep (navigate calls, open call, toggle raw view, search) documented in a help overlay.
- **FR-008**: The UI MUST provide light and dark themes, defaulting to the operating system preference.
- **FR-018**: Each screen MUST be reachable by URL with its filters encoded, so links can be shared (subject to permissions). A shared link MUST open the same period for everybody, also when it was written as a relative range, unless the person chooses to share the relative one.
- **FR-021**: Screens, columns, filters and actions whose feature is not built MUST NOT be shown. Each feature MUST add its own inside this frame and under these rules: trunks, findings, quality views and concurrency history (006), legs and their links (007), users, roles, tokens, SSO, settings and the audit viewer (008), alerts (009), exports, captures and audio (010), notes, pinned calls and expiring links (013).

**Access**

- **FR-009**: Sign-in MUST use generic error messages that do not reveal whether an identity exists. Until 008 exists, a person signs in with an API token of 004, typed once: the browser receives a session, and the token MUST NOT be kept in the browser or appear in an address. The session has the permissions, node limits and expiry of the token. 008 adds users who sign in to the same kind of session, and decides whether signing in with a token remains possible. Local credentials, second factor and SSO buttons are defined by 008.
- **FR-022**: Every screen, live stream and action MUST go through the access decision of 004 (FR-026) with the permissions and data scope of the signed-in person, and MUST leave the same records as the API (004 FR-030). A screen without a declared permission MUST fail the build's tests.
- **FR-023**: A session MUST end on sign-out, when idle for longer than a configurable time (default 12 hours), at an absolute limit (default 7 days), and when the identity behind it expires or is revoked, which MUST also end its live streams within 5 seconds. Only what the person does counts as use; live updates, and what a screen asks for by itself, do not. When signing in, a person MAY choose a monitoring screen: that session gives access only to the live panel, its display preferences and the About screen, whatever the permissions of the identity, has neither of the two limits, and ends when the identity expires or is revoked, or on sign-out. The server MUST refuse it anything else. The number of sessions MUST be bounded, and session secrets MUST NOT be readable by scripts, stored in clear text or written to logs.
- **FR-024**: Actions that change something MUST be refused when they come from another site. The rules of 004 FR-027 for opening the API to the network apply to the UI, without exceptions.
- **FR-032**: Those allowed to administer the collector MUST be able to renew a token with a command on the server, also when it has expired and is still listed. Renewing gives a new secret, shown once, and a new expiry within the limits of 004 FR-034, and keeps the identity: name, permissions, nodes, saved searches, deep searches and preferences. The previous secret MUST stop working at once, and its sessions and live streams MUST end within 5 seconds. A revoked token MUST NOT be renewable. Renewing MUST leave an audit record like creating (004 FR-036), and restoring a backup MUST NOT make a previous secret valid again: a token that the server does not know when a backup is restored comes back expired, and works after it is renewed. What belongs only to a token MUST be deleted when the token is revoked or is no longer listed, and not on the day it expires, which changes the behavior of 004.
- **FR-033**: The UI MUST tell a signed-in person when their token expires in 14 days or less.
- **FR-025**: Failed sign-ins MUST be limited per source address, without blocking other people behind the same address who are already signed in.

**Screens**

- **FR-010**: Live panel: calls in progress, calls today, calls per minute of the last hour by outcome with the same hour last week, list of active calls with state, parties, nodes, duration and per-direction RTP bars, a filter in the search language, and a sidebar with nodes (status, active calls, clock offset). What is counted, and in which time zone "today" begins, MUST be stated on the screen. Trunks, ASR, NER, rate of calls with one-way media, highest finding severity and the per-trunk quality strip are added by 006.
- **FR-011**: Call detail: summary with release initiator and cause, ladder diagram with lanes per node, causal order, merged duplicates that can be unfolded, retransmissions and late messages marked, correction markers with source and size, raw SIP pane with copy (the raw SIP of the call loads when the first message is selected, and is recorded as one reading for each visit), media path analysis table with addresses announced and observed, and a copyable link. The diagnostics panel, the packets-per-second chart and re-evaluation are added by 006, leg styles with confidence by 007, audio, capture and exports by 010, notes, pins and expiring links by 013.
- **FR-012**: Search: query field with tokens, assisted filters built from the field catalog of 004, inline errors, time range with common choices, saved searches, deep search panel with progress and cancel, results with cursor pagination, notice of partial results with "continue", counts per minute for long ranges, selection, and compare two calls. Bulk export is added by 010.
- **FR-026**: The search MUST show the total only when it is known without additional work; otherwise it says that there are more. It MUST NOT start searches while the user is typing.
- **FR-027**: Comparing two calls MUST align their messages and mark the differences in headers, SDP, codecs and timing, leaving out by default the values that are unique to each call.
- **FR-013**: Quality and analytics (delivered by 006): heatmap by trunk and time window for a chosen metric (ASR, NER, SRD p95, one-way media rate, loss, MOS) colored against configured thresholds, baseline comparison (versus same weekday and time in previous weeks), drill-down to calls.
- **FR-014**: Nodes: list with input type, status, last data, clock offset with its source, dropped data and certificate expiry; enroll agent (command with a token that is shown once), prepare a HEP or heplify source (generated command and configuration lines), revoke. Correlation method and destinations are added by 007 and 009.
- **FR-015**: Alerts (delivered by 009): rules with switch and state, destinations, silences, history.
- **FR-016**: Administration: state of the collector, storage (space, limits, days stored, last maintenance) and events. Settings are read and changed in the configuration file; the screens that change retention and archive, analysis rules, profiles, scope overrides, suppressions and default assistance level, correlation, number normalization and trunk definitions, users, roles, tokens and SSO, and the audit log viewer, are delivered by the features that own them (006 to 010).
- **FR-017**: About dialog: icon, name "Aztarn", version, commit and date of the commit embedded at build time (not the date of the build, so that builds stay reproducible), the quotation "All the business of war, and indeed all the business of life, is to endeavour to find out what you don't know by what you do." attributed to the Duke of Wellington (Spanish catalog: "Todo el oficio de la guerra, y en verdad todo el oficio de la vida, consiste en tratar de descubrir lo que no se sabe a partir de lo que se sabe." — Duque de Wellington), the license ("GNU AGPL-3.0-or-later" linking to the license text), a source code link, and "Benjamín Peker · https://peker.cloud". The dialog does not explain the product name or the icon.
- **FR-017a**: The interface MUST show a "Source code" link in the About dialog, in the sidebar footer and on the sign-in screen, pointing to the Corresponding Source of the running version. The URL MUST be configurable (`server.source_url`; default: the official repository at the tag or commit of the running version) so that modified versions point to their own source, as required by Section 13 of the AGPL. The same URL MUST be returned by the API version endpoint and printed by `aztarn version`.
- **FR-028**: Each person MUST be able to choose language, time zone, theme, page size and shortcuts on or off. The choice MUST be kept with their identity, or in the browser before signing in.

**Truthfulness**

- **FR-029**: What was not observed or not measured MUST be shown as such and never as zero or as within a threshold. Partial results, estimated values, truncated content and values that are not current MUST be marked where they are shown.

**Performance and operation**

- **FR-019**: Initial page weight (HTML, CSS, JS, excluding data) MUST stay under 300 KB compressed.
- **FR-020**: The ladder diagram MUST virtualize rows and render incrementally for calls with thousands of messages.
- **FR-030**: What the UI uses on the server (sessions, live panels, pages under construction) MUST be bounded, and under pressure it MUST give way to receiving and storing calls. When the collector is under pressure, live panels MUST update less often and say so. Identical live data requested by several panels MUST NOT cost the collector the same work once per panel.
- **FR-031**: The system MUST expose metrics of the UI (pages by screen and result, time to answer, sessions, open panels, failed sign-ins). Queries, numbers and identities MUST NOT appear in metrics or logs. Settings of this feature follow the configuration rules of the collector (002 FR-031).

### Key Entities

- **API token** (004): the identity until 008. Gains renewal: a new secret and expiry for the same identity.
- **Session**: the signed-in identity, kind (normal or monitoring screen), start, last activity, limits, source address. It holds no permissions of its own.
- **View state** (screen, filters, range, selection), encoded in URLs.
- **User preferences** (language, time zone, theme, page size, shortcuts on or off). Spec 006 adds the assistance level.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: The live panel shows its first real data in under 1 second on the reference laptop over a LAN.
- **SC-002**: Live updates appear on screen within 2 seconds of capture at p95.
- **SC-003**: A call with 5,000 messages shows its first messages in under 1 second, and scrolling through it never freezes the screen for more than 100 ms.
- **SC-004**: Zero missing translation keys and zero hard-coded UI strings (enforced by test).
- **SC-005**: Automated accessibility checks report zero WCAG 2.1 AA violations on every screen, in both languages and themes.
- **SC-006**: The script injection corpus, sent through every captured field, produces zero script executions.
- **SC-007**: A person who has never used Aztarn finds a given call by number and time, and says how it ended and who released it, in under 2 minutes and without reading documentation.
- **SC-008**: Every screen, action and live stream is tested without identity, without permission, outside its scope and from another site, with zero unexpected answers.
- **SC-009**: With 5,000 simultaneous calls, 20 open live panels add at most 25 % of one processor core and 64 MiB to the collector, and cause no drop of received messages.
- **SC-010**: The values on screen equal those of the API for every golden call and every documented search example.
- **SC-012**: After renewing a token, 100% of the requests with the previous secret are refused, and the person finds 100% of their saved searches and preferences.
- **SC-011**: The collector with the UI and nobody signed in stays within the idle budget of the constitution (100 MB).

## Testing Requirements

- Browser end-to-end tests (headless) for every user story, in both languages and both themes.
- Script injection corpus through every captured field; the tests fail on any violation of the Content Security Policy.
- Access tests for every screen and action, including requests from another site, session expiry, revocation and renewal.
- Automated accessibility checks per screen, and a keyboard-only pass of stories 1 to 4.
- Visual regression snapshots for key screens.
- Load test with open panels during heavy ingest (SC-009).

## Documentation Requirements

- User guide per screen with screenshots in English and Spanish (only synthetic or golden data); keyboard shortcuts; how to read the ladder diagram and the media path analysis table; signing in and ending sessions; creating and renewing the token of a person; opening the UI on the network safely, with the guide of 004. The guide to the diagnostics panel belongs to 006.

## Delivery Passes

These requirements describe screens whose data comes from later features, which deliver them (FR-021). Until this specification's status is `Implemented`, requirement coverage reports them as `pending`:

- FR-013: quality and analytics, delivered by 006.
- FR-015: alerts, delivered by 009.

## Assumptions

- Until 008, each person needs their own token, because the access record names the token. Keeping customers apart needs the tenants of 008; until then an installation is for one organization.
- Users access the UI through a VPN or management network (spec 012 security guidance).
- Current versions of the main desktop browsers (Chromium, Firefox, Safari), with those of the previous year.
- The one-way media of a call in progress is seen from its two bars; naming it as a finding belongs to the rules of 006.
- Concurrency over time is not stored today; the panel shows calls per minute and the present number of calls in progress until 006 adds it.
- Sessions and preferences are few and small; as with the tokens of 004, they are kept in the state directory and not in the call database.
- A single collector serves the UI, as in 002, 003 and 004.

## Out of Scope

- Native mobile apps. Custom dashboards beyond the built-in screens (delegated to Grafana via spec 009).
- Changing the configuration of the collector from the browser.
- The screens that FR-021 assigns to other features.
