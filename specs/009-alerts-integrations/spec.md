# Feature Specification: Alerts and Integrations

**Feature Branch**: `009-alerts-integrations`
**Created**: 2026-12-19
**Status**: Draft
**Input**: An alert engine that evaluates rules in memory over the aggregates the collector already computes, sends notifications to Alertmanager, Zabbix and signed webhooks, and exposes low-cardinality Prometheus metrics with ready-made Grafana dashboards that link back to calls.

## Context

Alerting needs call context that generic metrics lack (one-way media rate by trunk, bursts of a specific failure response). Everything else is delegated to the operator's existing monitoring stack. Rules evaluate in memory, never by querying the database (Principles III and V).

This feature delivers its own screens inside the frame of 005 (005 FR-021): alert rules, destinations, silences and history.

Related specifications: 002 (self metrics, clock offsets), 006 (aggregates), 008 (permissions, scopes), 005 (alerts screens).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Get alerted about one-way media on a trunk (Priority: P1)

An admin enables the alert rule "one-way media rate above 3% for 5 minutes per trunk, minimum 50 answered calls". When a trunk starts carrying media in only one direction, Alertmanager and Zabbix receive an alert with the trunk, the rate, the window and a link to the affected calls; when it recovers, a resolve notification follows.

**Why this priority**: Detecting media degradation before end users report it is a primary goal.

**Independent Test**: Inject a synthetic degradation; verify firing time, payload, deduplication and resolve.

**Acceptance Scenarios**:

1. **Given** the rule is active, **When** the condition holds for its duration, **Then** one alert fires per trunk with labels and a link to a pre-filtered search.
2. **Given** a firing alert, **When** the condition clears for its recovery duration, **Then** a resolve is sent.
3. **Given** a silence for that trunk, **When** the condition fires, **Then** no notification is sent and the alert shows as silenced.

---

### User Story 2 - Use the existing monitoring stack (Priority: P1)

An operator scrapes `/metrics` with Prometheus (or VictoriaMetrics) and imports the bundled Grafana dashboards: concurrency, ASR, PDD, one-way rate and loss per trunk, ingest health and node clock offsets. Clicking a panel opens the matching calls in Aztarn.

**Why this priority**: Operators already have dashboards and alert routing; Aztarn must fit in.

**Independent Test**: Scrape metrics during a synthetic load and validate names, labels, cardinality and dashboard queries.

**Acceptance Scenarios**:

1. **Given** traffic on 20 trunks and 10 nodes, **When** metrics are scraped, **Then** the number of time series stays within the documented bound and no label contains numbers, Call-IDs or IPs of calls.
2. **Given** an imported dashboard, **When** a panel link is clicked, **Then** Aztarn opens search with the same trunk and time range.

---

### User Story 3 - Self-monitoring alerts (Priority: P2)

The system alerts when a node stops sending data, a node's clock drifts beyond a threshold, an agent drops data, the write queue is filling, disk space is low, or the archive job fails.

**Why this priority**: A monitoring tool must report its own blind spots.

**Independent Test**: Simulate each condition and verify alerts.

**Acceptance Scenarios**:

1. **Given** a node silent for longer than its threshold, **When** the check runs, **Then** a "node without data" alert fires naming the node.

### Edge Cases

- Flapping conditions: hysteresis through for-durations and recovery durations.
- Destination down: notifications retried with backoff, bounded queue, failures counted and shown.
- Rule scoped to a tenant: evaluated only on that tenant's aggregates; notifications only to destinations allowed for that tenant.
- Huge number of trunks: per-rule cap on simultaneous firing instances with an overflow alert.

## Requirements *(mandatory)*

### Functional Requirements

**Rules**

- **FR-001**: Rules MUST evaluate in memory over per-minute aggregates and live counters, on a configurable interval, without database queries.
- **FR-001a**: No alert rule and no destination is active after installation. Bundled rules are templates that an administrator enables and tunes explicitly (Constitution Principle XIV).
- **FR-002**: Rule types MUST include: threshold on an aggregate metric (ASR, NER, SER, SEER, ACD, SRD percentile, one-way media rate, no-media rate, loss, jitter, MOS, concurrency, failure response count), count of findings per analysis rule and severity, rate of change, comparison against the same period in previous weeks, count of a SIP response code in a window, node without data, clock offset, agent drops, write queue, disk space, archive job failure, international prefix spikes (configurable prefixes and multiplier).
- **FR-003**: Each rule MUST have: name, scope (all, tenant, trunk, node, saved search), grouping labels, for-duration, recovery duration, severity, destinations, enabled flag, minimum sample size (for rates).
- **FR-004**: Silences MUST be configurable by label matchers and time window; alert history MUST be kept with its own retention.

**Destinations**

- **FR-005**: Alertmanager: POST to the v2 alerts API with labels (rule, severity, trunk, node, tenant), annotations (summary, description, link) and start and end times, including resolves.
- **FR-006**: Zabbix: send through the trapper protocol (zabbix_sender compatible) to configured host and item keys, with documented template; optional HTTP agent endpoint mode.
- **FR-007**: Webhook: JSON payload signed with HMAC-SHA256 (signature and timestamp headers), configurable URL, timeout and retries.
- **FR-008**: Delivery MUST use bounded queues with retries and backoff, and failures MUST be visible in the UI and metrics.

**Metrics and dashboards**

- **FR-009**: The collector MUST expose `/metrics` in Prometheus format with only low-cardinality labels (trunk, node, tenant, code class, direction); never numbers, Call-IDs or call IPs. Access to `/metrics` MUST be restricted by network binding or a bearer token.
- **FR-010**: Metrics MUST include call counters and gauges (active calls, attempts, answered, failures by class), SRD and duration histograms, findings by rule and severity, loss and jitter summaries, non-INVITE counters, ingest rates, drops by reason, queue lengths, write latency, node clock offsets, agent health, archive job status and process resources.
- **FR-011**: The repository MUST include Grafana dashboards (JSON) for traffic, quality by trunk, ingest health and nodes, with data links back to Aztarn search.

### Key Entities

- **Alert rule**, **Alert instance** (labels, state, start, end), **Silence**, **Destination**, **Notification attempt**.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An injected degradation triggers its alert within the rule's for-duration plus one evaluation interval.
- **SC-002**: Alert evaluation for 100 rules over 200 trunks takes under 50 ms per cycle on the reference hardware.
- **SC-003**: Metric series count stays below the documented bound for 200 trunks and 50 nodes.
- **SC-004**: Notifications are delivered to all configured destinations with zero duplicates per state change in tests.

## Testing Requirements

- Rule evaluation unit tests with synthetic aggregates; integration tests with a test Alertmanager, a Zabbix trapper stub and a webhook receiver verifying signatures; metrics cardinality test; dashboard query validation.

## Documentation Requirements

- Alert rules reference with examples, destination setup for Alertmanager, Zabbix (with template) and webhooks, metrics reference, Grafana dashboard import guide, in English and Spanish.

## Assumptions

- Operators run their own Alertmanager, Zabbix or webhook consumers.

## Out of Scope

- Sending email, chat or SMS directly (delegated to Alertmanager or webhook consumers).
