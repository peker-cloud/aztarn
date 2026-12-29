# Feature Specification: Alerts and Integrations

**Feature Branch**: `009-alerts-integrations`
**Created**: 2026-12-19
**Status**: Draft (revised 2026-12-28)
**Input**: An alert engine that evaluates rules in memory over the statistics the collector already computes, sends notifications to Alertmanager, Zabbix and signed webhooks, and exposes low-cardinality Prometheus metrics with ready-made Grafana dashboards that link back to calls.

## Context

Aztarn already measures what an alert needs: statistics per minute by trunk, node, tenant and destination (006, 008), findings, calls in progress, and the events of the collector itself (002, 003). Today somebody has to be looking at a screen to notice. This feature tells them, through the monitoring tools that they already use, with the context those tools lack: which trunk, what was measured, against which threshold, and a link to the calls.

It extends what exists and does not replace it:

- **The statistics of 006.** An alert uses the same formulas as the quality view. That view counts a call in the minute in which it started. An alert about results or media counts it when it ends, because in the last minutes only the calls that failed quickly have ended. So the same few minutes can show different values, and every screen says which one it uses.
- **The events of the collector** (002, 003, 004, 007, 008), which until now only appear in the state of the system.
- **The metrics endpoint** that the collector already has, which gains the traffic and quality of calls. Those by trunk were left to this feature (006).
- **The definitions changed in the web interface** (decision D20) and the access decision of 008.

Nothing is active after installation, and nothing is sent anywhere until an administrator decides it (Constitution, Principle XIV). An alert reports a measurement and a threshold. It is not a conclusion about a cause.

This feature delivers its own screens inside the frame of 005 (005 FR-015, FR-021): alerts now, history, rules, silences and destinations.

Related specifications: 002 (events, own metrics), 003 (operational data, backups, storage conditions), 004 (search language, saved searches, API), 005 (frame), 006 (statistics, findings, trunks, destination groups), 007 (platforms), 008 (permissions, limits, tenants, audit), 011 (installation), 014 (its rules over traffic outside calls can be used by alerts).

## Clarifications

### Session 2026-12-28

- Q: Where are the address and the secret of a destination configured? → A: In the configuration file, as those of platforms and providers; rules choose among them in the web interface (FR-017).
- Q: Does Aztarn send email itself? → A: Not in this version; a later one may add it (FR-018).
- Q: Who can silence alerts? → A: Operators and administrators, always with a reason and an end, and recorded (FR-023).
- Q: Can a rule work only on certain days and hours? → A: Yes, with an optional weekly schedule for each rule; without one it always works. There is no calendar of holidays (FR-030).
- Q: Does Aztarn send reminders of an alert that goes on? → A: Not by default. Each rule can turn them on with an interval, and only webhooks get them (FR-031).
- Q: Is there one action to enable all the rules about Aztarn itself? → A: Yes. It shows the list first, where rules can be left out and destinations chosen; rules about calls are enabled one by one (FR-032).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Know about one-way media on a trunk (Priority: P1)

An administrator opens the template "Share of calls with one-way media, by trunk", sees when it would have fired in the last week, sets 3 % during 5 minutes with at least 50 answered calls, and enables it. When a trunk crosses it, the alert appears on screen and at the destinations with the trunk, the measured value, the threshold, the minutes and a link to those calls. When the value recovers, everybody who was told is told that too.

**Why this priority**: Knowing about a degradation before customers report it is the reason for this feature.

**Independent Test**: Inject a degradation on one of several trunks and verify the time, the content, that there is one alert and its end.

**Acceptance Scenarios**:

1. **Given** the rule is enabled, **When** its condition holds for its duration on one trunk, **Then** one alert starts for that trunk and none for the others.
2. **Given** an alert, **When** its link is opened, **Then** the search shows the calls of that trunk and those minutes that have one-way media, as many as the alert says.
3. **Given** an alert that is firing, **When** the condition stops holding for the recovery duration, **Then** the alert ends and the destinations that got its start get its end.
4. **Given** a trunk with 5 answered calls, 2 of them with one-way media, **When** the rule asks for at least 50, **Then** nothing fires, and the screen says that there are too few calls to evaluate.
5. **Given** many calls in progress with one-way media so far, **When** a rule on calls in progress is enabled, **Then** it fires without waiting for those calls to end.
6. **Given** a rule that an administrator is editing, **When** they ask for the past days, **Then** they see when it would have fired, before enabling it.
7. **Given** a rule "absence of calls" from Monday to Friday, 8 to 20, **When** the trunk has no calls at 3 in the morning, **Then** nothing fires, and the screen says that the rule is outside its schedule.
8. **Given** a new installation, **When** nobody has enabled anything, **Then** no rule is evaluated and no connection leaves the server.

---

### User Story 2 - Fit in the tools that are already there (Priority: P1)

An operator collects the metrics with Prometheus or a compatible tool, imports the dashboards, and sees traffic, quality by trunk, reception and nodes. A click on a panel opens those calls in Aztarn. Another team uses Zabbix: they import the template, and the alerts arrive as they do from any other host.

**Why this priority**: These teams already have dashboards, shifts and routing of alerts. Aztarn has to join them, not to be another place to look at.

**Independent Test**: Collect the metrics under a known load, verify names, labels, number of series and values, run every query of the dashboards, and deliver alerts to a real instance of each destination.

**Acceptance Scenarios**:

1. **Given** traffic on 20 trunks and 10 nodes, **When** metrics are collected, **Then** the number of series is within the documented limit, and no label has a number, a Call-ID, an address of a call or the name of a person.
2. **Given** an imported dashboard, **When** a panel is clicked, **Then** Aztarn opens the search with the same trunk and times.
3. **Given** a dashboard and the quality view of Aztarn, **When** both show the same trunk and a time that contains the whole of its calls, **Then** the counts are the same.
4. **Given** a destination that was just added to the configuration, **When** the administrator sends a test, **Then** the screen says within seconds whether it arrived and, if not, what the destination answered.
5. **Given** a destination that does not answer for an hour, **When** it is back, **Then** it gets the alerts that are still firing and the end of those that it knew, and the reception of calls was not affected.

---

### User Story 3 - Aztarn reports its own blind spots (Priority: P1)

A node stops sending, a clock drifts, an agent drops data, writes pause because the disk is full, or the archive fails. The people in charge know, because without this data the absence of calls would look like silence.

**Why this priority**: A monitoring tool that is silently blind gives false confidence. The conditions are already detected; only the notice is missing.

**Independent Test**: Cause each condition and verify its alert and its end.

**Acceptance Scenarios**:

1. **Given** a node silent for longer than its limit, **When** the rule is enabled, **Then** an alert names the node and says since when.
2. **Given** a maintenance in which the collector restarts, **When** it is back, **Then** no node is reported as silent before it had time to connect again.
3. **Given** the database does not answer, **When** the rule for it is enabled, **Then** the alert is evaluated and delivered all the same.
4. **Given** the collector itself is stopped, **When** the periodic signal is enabled for a destination, **Then** that tool notices that the signal is missing.
5. **Given** an installation without rules, **When** an administrator uses the action that enables the rules about Aztarn itself, **Then** they see the list with its thresholds, leave out one, choose a destination, and the others are active after one confirmation.

---

### User Story 4 - Silences and history (Priority: P2)

Before a planned change, an operator silences the alerts of a trunk for two hours with a reason. The next day the team reviews what fired during the week, how long it lasted and who was told.

**Why this priority**: Without silences, planned work teaches people to ignore alerts. The feature is useful without it for a first deployment.

**Independent Test**: Silence a trunk during a degradation, let the silence end while the condition holds, and read the history.

**Acceptance Scenarios**:

1. **Given** a silence for a trunk, **When** an alert starts on it, **Then** nothing is sent, and the screen shows it as silenced, by whom, why and until when.
2. **Given** an alert that is still firing, **When** its silence ends, **Then** it is notified then.
3. **Given** an alert of last week, **When** it is opened in the history, **Then** it shows its start, end, highest and last value, threshold at that time, and the result of each delivery.

---

### User Story 5 - Alerts that keep customers apart (Priority: P2)

A provider serves two tenants. A rule by tenant alerts on each one, and the webhook of the first tenant never gets anything about the second. A person limited to a tenant sees only the alerts of that tenant.

**Why this priority**: 008 separates customers everywhere else; an alert must not be the exception. It only matters with several customers.

**Independent Test**: With two tenants, fire alerts on each one and on a call between both, and verify every screen, the API and each destination.

**Acceptance Scenarios**:

1. **Given** a destination reserved for tenant A, **When** a rule on the whole installation or on tenant B is saved with it, **Then** it is refused with the reason.
2. **Given** a person limited to tenant A, **When** they open the alerts, **Then** they see those about A or its trunks only, without the names of others and without a sign that there are more.

### Edge Cases

- **A value that goes above and below the threshold all the time**: the duration to start and the one to recover prevent a chain of notifications.
- **No data is not zero**: a trunk without calls does not fulfil "ASR below 40 %", and does not end an alert as recovered either; after a time without data the alert ends as "without data", and says it. Absence of calls has its own rule type.
- **Everything at once**: a failure of one node can fire on 200 trunks. Alerts of one rule are limited and grouped in the notifications; what exceeds the limit is counted and announced in one alert.
- **Restart of the collector**: alerts that were firing go on without a second start, and end only after the value was seen to recover. A rule over calls waits until it has observed a whole window again, and the screen says it.
- **A rule is changed, disabled or deleted while it fires**: its alerts end, with that reason, and the destinations are told.
- **A trunk, node, tenant or destination group that a rule uses is deleted or renamed**: before saving, the screen says which rules use it. A rule whose object is gone is shown as not evaluated.
- **A node that was revoked** is not a silent node: no rule evaluates it, and its alerts end as "object removed".
- **Calls are counted when they end**: a rate over calls of one hour arrives an hour late. Rules on calls in progress cover that, and the screen of each rule says which of both it uses.
- **Clock changes and a new week without history**: a comparison with previous weeks says how many weeks it had, and does not fire below the minimum configured.
- **The clock of the server jumps**: durations are not shortened by it.
- **A destination that answers with an error for ever, or slowly**: it does not delay the others, and old notifications are dropped first, counted and shown.
- **A redirection or an address of the own server** as a webhook: redirections are not followed.
- **No public address is configured**: notifications go without a link, and the screen says what to configure.
- **Two administrators edit the same rule**: the second one is told, as with every definition (006 FR-027).
- **An alert about the destinations themselves**: a destination that fails is shown on screen and in the metrics, and can be announced at the others.

## Requirements *(mandatory)*

### Functional Requirements

Numbers FR-001 to FR-011 are stable; later requirements continue the sequence inside their group.

**Rules**

- **FR-001**: Rules MUST be evaluated in memory over the calls that end, start and are in progress, with the formulas of 006, and the state of the collector, at a configurable interval (15 seconds by default). An evaluation MUST NOT query the database. Results and media count a call when it ends; traffic (attempts, absence of calls) when it starts. What a comparison with previous weeks needs is read beforehand, in the background and with limits; while it is missing, the rule is shown as not evaluated.
- **FR-001a**: No alert rule and no destination is active after installation. The rules that come with the product are templates that an administrator enables and adjusts explicitly (Constitution, Principle XIV).
- **FR-032**: The templates about Aztarn itself (the last group of FR-002) MUST be enabled together with one action of an administrator, which first shows each rule with its threshold and lets them leave out rules and choose destinations, or none. The screen of alerts offers it to those with the permission while none of these rules is enabled, and it can be dismissed. Each rule is recorded as enabled, and can be changed or disabled afterwards like any other. Templates about calls are enabled one by one, because their thresholds depend on the traffic.
- **FR-002**: Rule types MUST include:
  - a threshold on a metric of 006: ASR, NER, SER, SEER, ACD, number of calls, a percentile of SRD, share of one-way media and of no media, loss, jitter, MOS, and concurrent calls;
  - the number or share of calls with a response code or class of codes;
  - the number of findings, by rule and minimum severity;
  - calls in progress with one-way media or without media so far (006 FR-026);
  - change against the minutes before, and against the same weekday and time of previous weeks (006 FR-021);
  - attempts to a destination group (006 FR-030) above a multiple of its usual value;
  - absence of calls where there usually are;
  - node without data, clock offset, drops of an agent or of the collector, write queue, storage paused or unreachable, disk space, failed archive or maintenance, a certificate about to expire, and the state of a platform (007) or provider (008).
- **FR-003**: Each rule MUST have: name, what it is limited to (everything, tenants, trunks, nodes, destination groups, or a search), what it is divided by (one alert for each trunk, node, tenant or destination group, or one in all), window, threshold, duration to start, duration to recover, minimum number of calls for shares and averages, severity, destinations, an optional schedule (FR-030), an optional reminder (FR-031), an optional note for whoever receives it, and whether it is enabled. A second, more severe threshold MAY be set in the same rule. A rule limited to a search keeps the text of that search, so that changing or deleting a saved search does not change it.
- **FR-030**: A rule MAY have a weekly schedule: days, hours and time zone, also past midnight; without one it works all the time. Outside it, the rule MUST NOT be evaluated and the screen MUST say so and when it starts again. The minutes from before the schedule began do not count for the duration to start. The schedule follows the local time across clock changes. An alert that is firing when the schedule ends, ends with that reason. The view of the past days (FR-014) applies the schedule.
- **FR-012**: An alert MUST have one of these states: pending (the duration has not passed), firing, silenced, or ended, with the reason of its end (recovered, without data, outside the schedule, rule changed, object removed, expired, restored). Each combination of a rule and what it is divided by has one alert at a time. Too few calls and missing data MUST be shown as such, never as within the threshold.
- **FR-013**: Every alert MUST show the measured value, the threshold, the window, the number of calls in which it was measured and the number of those that the link shows, such as "6 of 125 calls", and lead with one action to the latter, as a search that any person can edit (006 FR-035), or to the node or state that it is about.
- **FR-014**: Before saving a rule, administrators MUST be able to see when it would have fired during the last days (7 by default, 30 at most) from the stored statistics, without sending anything. It is an approximation, because the stored statistics count calls by their start, and the screen says it. Where there is no stored history for a condition, the screen says so too.
- **FR-015**: Alerts that are firing and silences MUST survive a restart. A restart MUST NOT repeat a notification that was delivered, start an alert because data was missing meanwhile, or end one before its value was seen again. After a restart, a rule over calls waits until it has observed one whole window, and the screen says from when it evaluates.
- **FR-016**: Rules, silences and which destinations they use MUST be changed in the UI and the API, not in the configuration file (decision D20). Each change MUST be validated as a whole, apply without a restart, be refused when somebody else changed the same thing meanwhile, and be recorded with the values before and after; without the record, the change MUST NOT take place.
- **FR-004**: Silences MUST be configurable by rule, trunk, node, tenant and severity, for a period of at most 30 days, with a reason; they can start later, and be ended before. An alert that is still firing when its silence ends is notified then. The history of alerts MUST be kept with its own retention (90 days by default).

**Destinations**

- **FR-017**: The kind, address and secret of each destination, and the tenants for which it is reserved, MUST be in the configuration file, as those of platforms (007) and providers (008), and apply without a restart. The screens MUST show each destination with its state, without its secret, and MUST NOT change it; which rules use it is chosen in the UI and the API (FR-016). Removing one that rules use MUST NOT stop the collector: those rules go on, and the screens say that the destination is missing.
- **FR-005**: Alertmanager: alerts MUST be sent with its version 2 API, with labels (rule, severity, trunk, node, tenant, destination group), annotations (summary, description, link), start and end. An alert that goes on MUST be refreshed so that Alertmanager does not end it, and several addresses of one cluster can be given.
- **FR-006**: Zabbix: values MUST be sent with its trapper protocol to the configured host, with TLS and certificates when it is configured (shared keys are not supported in this version), and a documented template MUST be included with its items, discovery of trunks and nodes, and triggers. As an alternative, Zabbix can read the state of the alerts from the API with a token.
- **FR-007**: Webhook: each notification MUST be a JSON document with a documented, versioned format, signed with HMAC-SHA256 over the body and the time, sent over HTTPS unless an administrator allows otherwise. It has an identifier that is the same in each attempt, so that the receiver can recognize a repetition. Redirections are not followed.
- **FR-018**: The kinds of destination are Alertmanager, Zabbix and webhook. Aztarn does not send email itself in this version. A later one may add it: a new kind of destination MUST NOT need changes in rules, alerts or their history.
- **FR-008**: Delivery MUST use limited queues for each destination, with repeated attempts at growing intervals. A destination that does not answer MUST NOT delay the others, the evaluation or the reception of calls. What is dropped MUST be counted. When a destination is back it MUST get the present state, not every change that it missed. The state of each destination and its last error MUST be visible on screen and in the metrics.
- **FR-031**: By default a destination gets the start of an alert, a change of its severity and its end. A rule MAY have a reminder, off by default, with an interval of 15 minutes to 7 days. Only webhooks get it, marked as a reminder of the same alert, because Alertmanager and Zabbix have their own. A silenced alert has no reminders.
- **FR-019**: A test notification MUST be possible for each destination, marked as a test, with its result on screen.
- **FR-020**: Notifications MUST NOT contain the number of a caller or callee, the text of a message or a Call-ID. The link leads to them for whoever may see them. It uses the public address of the installation; without one, the notification says nothing about a link and the screen explains what to configure.
- **FR-021**: Alerts of one rule that start together MUST be sent together where the destination allows it. The number of simultaneous alerts MUST be limited for each rule (100 by default) and in total; when a limit is reached, one alert says how many are missing.
- **FR-022**: A periodic signal ("Aztarn is running") MUST be available for each destination, off by default, so that another tool notices when the collector stops. The documentation MUST explain how to use it, because the collector cannot announce its own absence.

**Permissions and tenants**

- **FR-023**: Alerts MUST be visible to those who can view calls, within their limits: a limited person sees the alerts about their tenants, trunks or nodes only. Managing rules, and testing destinations, MUST be a permission of its own, on the whole installation (008 FR-022), given to the administrator role. Whoever can view calls and has no limits can read the rules and their present state, without changing them. Creating and ending silences MUST be another permission, given to the operator, listener and administrator roles (008 FR-008) and not to roles that somebody created; a limited person can only silence alerts within their limits. Every silence has a reason and an end, and is recorded with who made it and who ended it.
- **FR-024**: A destination MUST be able to be reserved for some tenants. A rule that could send it something about any other MUST be refused when it is saved, also when it is limited by a search, because a search cannot show whose calls it will find. What is sent MUST NOT have the names of other tenants or of their trunks (008 FR-020).

**Metrics and dashboards**

- **FR-009**: The collector MUST expose its metrics in the Prometheus format with only low-cardinality labels (trunk, node, tenant, class of code, direction, rule, severity); never numbers, Call-IDs, addresses of calls or names of people. The names of trunks and tenants can be those of customers: they MUST only be served to the server itself or to whoever presents the token of the metrics, and an administrator can turn those labels off, or require the token always. The documentation MUST say that a proxy on the same server can look like the server itself. What is collected today from another host without a token MUST go on working, without those labels.
- **FR-010**: To the metrics that exist, this feature adds those of calls: attempts, answered and failed by class of code, calls in progress, one-way media and no media, SRD and duration as histograms, and loss and jitter summaries, by trunk, node and tenant; and those of alerts: rules by state, alerts by severity, time of the evaluation, and deliveries by destination and result. The counts MUST be the same as those of the quality view for the same calls.
- **FR-025**: The number of series MUST have a configurable limit. What exceeds it MUST be joined under "other" and counted, never lost silently, and the documentation MUST say how to calculate it.
- **FR-011**: Grafana dashboards MUST be included for traffic, quality by trunk, reception of data and nodes, with links to the search of Aztarn. They MUST also be obtainable from the installation itself, and their queries MUST be verified against the metrics of each version.

**Operation**

- **FR-026**: The screens MUST show: the alerts that are firing, with their number in the frame on every page; the history, with filters; rules with their present value beside the threshold; silences; and destinations. They MUST be useful without any destination. Colors follow 005 FR-006 and 006 FR-034: the threshold of an alert was set by an administrator, so it may have the color of its severity, whose name is always written.
- **FR-027**: Alerting MUST give way to receiving and storing calls. The number of rules (500 by default), alerts, silences, notifications in the queues and history MUST be limited and documented. If the storage does not answer, evaluation and delivery go on.
- **FR-028**: Everything the screens show or change MUST be available in the API under the rules of 004. It MUST work in server and standalone modes with the same results. Rules, silences and the state of the alerts MUST be included in backups; after a restore, no notification is sent about alerts of the past.
- **FR-029**: Secrets of destinations MUST NOT appear on screen, in the API, in logs, in the diagnostic bundle or in the audit, and MUST be listed among the secrets of a backup (003 FR-023).

### Key Entities

- **Alert rule**: name, type, limits, division, window, thresholds, durations, minimum number of calls, severity, destinations, schedule, reminder, enabled, version.
- **Rule template**: a rule that comes with the product and does nothing until an administrator enables a copy.
- **Alert**: rule, what it is about, state, start, end and its reason, first, highest and last value, threshold at that time.
- **Silence**: what it covers, period, reason, who.
- **Destination**: name, kind, address, secret, tenants for which it is reserved, state.
- **Delivery**: alert, destination, change of state, attempts, result.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An injected degradation is on screen and at a destination that answers within the duration of the rule plus one evaluation interval plus 5 seconds, once the calls that show it were counted.
- **SC-002**: 100 rules over 200 trunks take under 50 ms for each evaluation and add under 2 % of a processor core on the reference hardware, and cause no drop of received messages.
- **SC-003**: With 200 trunks and 50 nodes the number of series stays under the documented limit, and collecting them takes under 1 second.
- **SC-004**: In the tests, each change of state reaches 100 % of the destinations that answer, and none of them gets the same change as two different ones, restarts and lost answers included.
- **SC-005**: With a destination that is down for an hour, the other destinations have no additional delay and the reception of calls does not change.
- **SC-006**: From a template, an administrator who has never used the feature enables an alert and receives a test of it in under 5 minutes, with the documentation of the destination at hand.
- **SC-007**: From the notification, a person reaches the calls behind it with one click, and what they see has the count that the alert gives for its link, unless the calls have expired or are still in progress.
- **SC-008**: During seven simulated days of normal traffic, the templates with their default values fire no alert; with each injected condition, its template fires.
- **SC-009**: The isolation tests find zero data of another tenant in alerts, history, notifications and metrics.
- **SC-011**: On an installation without rules, an administrator has all the rules about Aztarn itself active in under 1 minute.
- **SC-010**: An installation without rules or destinations opens no connection, and alerting uses no memory or processor in it, within the error of measurement. The metrics of calls (FR-010) are always counted: with 200 trunks and 50 nodes they take under 16 MiB and under 0.5 % of a processor core at the sustained load.

## Testing Requirements

- Evaluation of every rule type with synthetic statistics and a simulated clock: start, recovery, too few calls, no data, restart, clock changes.
- The same values from an alert, the quality view and the metrics for the same calls.
- Delivery to a real Alertmanager and a real Zabbix, and to a webhook receiver that verifies signatures, repeats, delays and errors.
- Number of series and labels under maximum load; every query of the dashboards run against real metrics.
- Access matrix and isolation (008) extended to the new screens, endpoints and destinations; hostile names of trunks and rules in screens and notifications.
- Benchmark of the evaluation with ingest at the sustained load.

## Documentation Requirements

- Rule types with an example of each and what they are calculated from; how to choose thresholds and durations; silences and history.
- Each destination step by step: Alertmanager, Zabbix with its template, and webhooks with the format and how to verify the signature, with an example of forwarding to a chat.
- Metrics reference, how to protect the endpoint, number of series; import of the dashboards; how to notice that Aztarn itself is stopped.
- In English and Spanish.

## Assumptions

- Operators run their own Alertmanager, Zabbix, Prometheus-compatible tool, Grafana or webhook receiver. None of them is needed to see alerts on the screens of Aztarn.
- Principle IX of the constitution names what is changed in the web interface, and alert rules are not in its list yet: the plan amends it, as decisions D20, D23 and D25 did.
- The metrics endpoint keeps its present address, only for the server itself by default.
- One collector evaluates each installation; there is no second one that takes over.
- Routing by shifts, escalation and acknowledgement of alerts belong to the tools that receive them.

## Out of Scope

- Email sent by Aztarn itself: possible in a later version (FR-018).
- SMS, phone calls and direct integrations with chat services (through Alertmanager, Zabbix or a webhook receiver).
- Shifts, escalation and acknowledgement of alerts; a calendar of holidays.
- Any action on the telephony (blocking, rerouting) and any automatic capture because of an alert.
- Rules over registrations and attacks (014), which use this engine when they exist.
- Dashboards that people build inside Aztarn.
