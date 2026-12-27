# Feature Specification: Registrations, Trunk Reachability and Signaling Security

**Feature Branch**: `014-registration-signaling-security`
**Created**: 2026-12-19
**Status**: Draft
**Input**: Observe SIP registrations, trunk reachability from OPTIONS traffic, and suspicious signaling (scanners, brute-force registration, request floods), present them clearly, and optionally publish an opt-in list of suspicious sources that external controls such as an SBC firewall can consume.

## Context

Most SIP traffic is not calls: REGISTER, OPTIONS, SUBSCRIBE and scanner noise. The agent and collector already summarize non-INVITE traffic (specs 001, 002). This feature turns those summaries into views and observations, without storing every message by default (Principle V) and without acting on its own: publishing suspicious sources to external systems is disabled by default and only consumed by systems the operator configures (Principle XIV).

Related specifications: 001, 002, 006 (aggregates and rule engine), 008 (permissions), 009 (alerts), 004 (API).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Registration view (Priority: P1)

An engineer opens the registrations view and sees, per account (AOR): current registration state, contact address and transport, observed source IP, User-Agent, expiry, last successful and failed attempts, failure codes and a history of changes (new IP, new User-Agent).

**Why this priority**: Registration problems are a frequent cause of failed calls and a frequent attack target.

**Independent Test**: Replay captures with registrations, refreshes, failures and contact changes; verify states and history.

**Acceptance Scenarios**:

1. **Given** REGISTER traffic for an account, **When** the view is opened, **Then** the account shows its current state, contact, source, User-Agent and expiry derived from the last successful 200 OK.
2. **Given** a registration whose source IP changes, **When** it happens, **Then** the change appears in the account history with both addresses and times.

---

### User Story 2 - Trunk reachability from OPTIONS (Priority: P1)

An operator sees, per trunk and node, OPTIONS request and response rates, response codes, response time distribution and gaps, observed passively from existing keepalive traffic.

**Why this priority**: Shows trunk reachability degradation before calls fail.

**Independent Test**: Replay OPTIONS traffic with delays, timeouts and 503 responses; verify metrics and gap detection.

**Acceptance Scenarios**:

1. **Given** OPTIONS keepalives between an SBC and a trunk, **When** responses slow down or stop, **Then** response time percentiles and a gap indicator reflect it, and an `options.unanswered` finding is produced if that rule is enabled.

---

### User Story 3 - Suspicious signaling observations (Priority: P1)

An engineer opens the signaling security view and sees sources observed sending scanner-like traffic: requests with known scanner User-Agents, high rates of REGISTER or INVITE with authentication failures, requests to many different extensions, and request floods, each with counts, time range, targets and the rule and threshold that produced the observation.

**Why this priority**: Visibility into attacks against the voice platform, with evidence.

**Independent Test**: Replay captures of scanners and brute-force attempts mixed with legitimate traffic; verify observations, thresholds and absence of observations for legitimate sources under the default profile.

**Acceptance Scenarios**:

1. **Given** a source sending REGISTER attempts with more than the configured number of 401/403 responses in the window, **When** the rule is enabled, **Then** a `security.auth-failures` finding is produced with the source, counts, targeted accounts and threshold.
2. **Given** legitimate devices that occasionally fail authentication, **When** below thresholds, **Then** no finding is produced.

---

### User Story 4 - Feed an external firewall, only if configured (Priority: P2)

An administrator enables the suspicious-source list, chooses which rules and severities contribute, sets an allowlist of networks that must never be listed and an expiry for entries, and configures the SBC firewall to pull the list from an authenticated endpoint.

**Why this priority**: Lets operators close the loop with their own controls, under their explicit decision.

**Independent Test**: Enable the list with a token; verify content, allowlist exclusion, expiry, formats and that nothing is published while disabled.

**Acceptance Scenarios**:

1. **Given** the list is disabled (default), **When** findings occur, **Then** the endpoint returns 404 and nothing is published.
2. **Given** the list is enabled, **When** a contributing finding occurs for a source outside the allowlist, **Then** the source appears in the list with reason, first and last seen and expiry, and the change is audited.
3. **Given** an administrator removes an entry manually, **When** saved, **Then** it disappears from the list and the action is audited.

### Edge Cases

- Registrations through proxies (Path, multiple Contacts, outbound flows): account state derived per contact.
- NAT keepalives (CRLF, OPTIONS from endpoints) at high rates: counted as keepalives, not as floods.
- IPv6 sources and ranges in allowlists.
- Large numbers of accounts: views paginate and search; state is kept in bounded memory with persistence of changes only.

## Requirements *(mandatory)*

### Functional Requirements

**Registrations**

- **FR-001**: The system MUST track registration state per account and contact from REGISTER transactions: state, contact, transport, observed source, User-Agent, expiry, last success, last failure with code, and a history of changes (source, contact, User-Agent), keeping only changes and counters, not every message, by default.
- **FR-002**: The registrations view MUST support search by account, source and User-Agent, and filters by state and failure code.

**Trunk reachability**

- **FR-003**: The system MUST compute per trunk and node, from observed OPTIONS traffic: request and response rates, response codes, response time distribution and gaps longer than a configurable duration.
- **FR-004**: The rule catalog MUST include `options.unanswered` (no response for a configurable time) and `options.slow` (response time percentile above threshold), disabled by default and configurable as any other rule (spec 006).

**Signaling security**

- **FR-005**: The rule catalog MUST include, disabled by default except where documented as Info in the Conservative profile: `security.scanner-ua` (configurable list of User-Agent patterns), `security.auth-failures` (authentication failures per source above threshold in a window), `security.extension-sweep` (requests to more than N distinct accounts or extensions per source in a window), `security.request-flood` (requests per second per source above threshold), and `security.international-spike` (calls to configured prefixes above a multiple of the baseline).
- **FR-006**: Each security finding MUST include source, counts, window, targets (accounts, extensions or prefixes), rule, threshold and evidence (sample messages kept in bounded storage).
- **FR-007**: The signaling security view MUST list sources with findings, with filters by rule, severity, time and network, and links to evidence.

**External feed (opt-in)**

- **FR-008**: The suspicious-source list MUST be disabled by default. When enabled, administrators MUST choose contributing rules and minimum severity, an allowlist of addresses and networks that are never listed, an entry expiry, and a maximum list size.
- **FR-009**: The list MUST be served from an authenticated endpoint (token, optional mutual TLS) in plain text (one address or network per line) and JSON (with reason, first seen, last seen, expiry), and MUST support manual additions and removals by administrators.
- **FR-010**: Every list change (automatic or manual) MUST be audited; enabling or disabling the list, and changes to its settings, MUST be audited.
- **FR-011**: The system MUST NOT push changes to external systems; external systems pull the list.

### Key Entities

- **Account registration** (account, contacts, state, history), **OPTIONS reachability series** (trunk, node), **Security finding**, **Evidence sample**, **Suspicious-source list** (settings, entries, allowlist).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Registration state matches the reference for 100% of golden registration captures.
- **SC-002**: Under the Conservative profile, golden captures of legitimate traffic produce zero security findings above Info; golden scanner and brute-force captures produce the expected findings when the rules are enabled.
- **SC-003**: With the list disabled, the endpoint publishes nothing (verified by test); with it enabled, allowlisted networks never appear.
- **SC-004**: Tracking 100,000 accounts keeps collector memory within the documented bound.

## Testing Requirements

- Golden captures for registrations, NAT keepalives, OPTIONS behavior, scanners, brute force, extension sweeps and floods mixed with legitimate traffic; list endpoint tests (auth, formats, allowlist, expiry, audit).

## Documentation Requirements

- Registrations view guide, trunk reachability metrics, signaling security rules with thresholds and tuning, external list integration examples (pulling from nftables, iptables/ipset and Kamailio-based SBCs), all in English and Spanish.

## Assumptions

- Signaling passes through observed nodes (agents or HEP sources).
- 006 adds no counts of traffic outside calls. The per-minute counts of successful and failed registrations and of requests from scanning sources, which its draft had, are delivered here.

## Out of Scope

- Active probing (Aztarn observes; it does not send OPTIONS or calls).
- Blocking traffic itself.
