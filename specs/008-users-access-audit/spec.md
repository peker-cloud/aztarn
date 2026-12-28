# Feature Specification: Users, Access Control and Audit

**Feature Branch**: `008-users-access-audit`
**Created**: 2026-12-19
**Status**: Draft
**Input**: Complete user management from the first release: local accounts with a second factor, SSO through OIDC and LDAP, editable roles built from fine-grained permissions, data scopes per tenant, trunk or node enforced on the server, API tokens, and an append-only audit log.

## Context

Aztarn exposes call records and, optionally, audio. Access control and auditability are part of Principle IV. Scopes are the base of multi-tenant use: one installation can serve several customers, each seeing only their data.

Spec 004 is built first and already provides basic API tokens (permissions, node limits, expiry, creation on the server with a command) and the single place where access is decided. This feature extends them and does not replace them (decision D18). Spec 005 comes before this one too: it provides browser sessions, opened with a token, and the renewal of tokens (decision D19). This feature adds users who sign in to those sessions.

This feature delivers its own screens inside the frame of 005 (005 FR-021): users, roles, tokens, SSO, settings and the audit viewer.

Related specifications: 003 (tables), 004 (API authorization and tokens), 005 (screens), 010 (listen and export permissions).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - First admin and local users (Priority: P1)

The installer creates the first admin and prints a one-time password. The admin logs in, is forced to set a new password and enroll a second factor, then creates users with roles.

**Why this priority**: Nothing else is usable without secure access.

**Independent Test**: Fresh install; verify bootstrap flow, forced password change and TOTP enrollment, and user creation.

**Acceptance Scenarios**:

1. **Given** a fresh installation, **When** the installer finishes, **Then** exactly one admin exists with a one-time password valid for a limited time, printed once and never logged.
2. **Given** a user enters a wrong password repeatedly, **When** the threshold is reached, **Then** the account is temporarily locked and the event is audited; error messages never reveal whether the user exists.
3. **Given** a role that requires a second factor, **When** a user of that role logs in without one, **Then** they must enroll TOTP before accessing anything.

---

### User Story 2 - Fine-grained roles (Priority: P1)

An admin creates a "Carrier support" role that can view calls and raw SIP and export pcaps, but cannot listen to audio or change settings, and assigns it to two users.

**Why this priority**: Listening and exporting have legal and privacy implications; access must be precise.

**Independent Test**: Authorization matrix test: for each permission, every endpoint and screen is checked with and without it.

**Acceptance Scenarios**:

1. **Given** a role without "listen to audio", **When** its user requests live or recorded audio through UI or API, **Then** the server returns forbidden and audits the attempt.
2. **Given** an edited role, **When** saved, **Then** active sessions of its users get the new permissions on their next request.

---

### User Story 3 - Data scopes for multi-tenant use (Priority: P1)

An installation monitors traffic for two customers. Users of customer A are scoped to tenant A (its trunks and nodes); they never see customer B's calls in search, live panel, aggregates, alerts or exports, even by guessing URLs.

**Why this priority**: Required for any shared installation; leaks are unacceptable.

**Independent Test**: Scope tests across every data path (search, live SSE, call detail by ID, exports, aggregates, alerts, API).

**Acceptance Scenarios**:

1. **Given** a user scoped to tenant A, **When** they request a call of tenant B by direct ID, **Then** the server answers as if the call did not exist.
2. **Given** a scoped user subscribed to the live stream, **When** calls of other tenants start, **Then** no events for them are sent.

---

### User Story 4 - SSO with group mapping (Priority: P2)

An organization connects its identity provider via OIDC (or its directory via LDAP/Active Directory). Users log in with SSO; their groups map to Aztarn roles and scopes.

**Why this priority**: Larger organizations require central identity.

**Independent Test**: Test against an OIDC test provider and an LDAP test server; verify mapping, deprovisioning and fallback.

**Acceptance Scenarios**:

1. **Given** a user in a mapped group, **When** they log in through SSO, **Then** they receive the mapped roles and scopes.
2. **Given** a user removed from all mapped groups, **When** they next log in, **Then** access is denied and existing sessions are revoked at their next validation.

---

### User Story 5 - API tokens (Priority: P2)

An admin creates a token for a monitoring script with read-only permissions, scope limited to one trunk and an expiry of 90 days. The token is shown once.

**Independent Test**: Create, use, expire and revoke tokens; verify hashing at rest and audit records.

**Acceptance Scenarios**:

1. **Given** a new token, **When** it is created, **Then** its secret is shown once and stored only as a hash.
2. **Given** a revoked token, **When** used, **Then** the API returns 401.

---

### User Story 6 - Audit log (Priority: P1)

An admin reviews who logged in, who searched for a number, who exported a pcap, who listened to a call and who changed a role, filtered by user and time.

**Why this priority**: Accountability for access to sensitive data.

**Independent Test**: Perform every audited action and verify records; attempt to modify the audit table with application roles and verify it fails.

**Acceptance Scenarios**:

1. **Given** any audited action, **When** it occurs, **Then** a record with actor, action, target, source IP, user agent, time and result is written.
2. **Given** the application database roles, **When** an update or delete on the audit table is attempted, **Then** the database refuses it.

### Edge Cases

- Admin locks themselves out: a local CLI command (`aztarn admin reset-password`, requires host access) restores access and is audited.
- Clock skew affecting TOTP: accept a small window.
- SSO provider unreachable: local admin accounts still work if enabled (configurable "break-glass" accounts).
- Scope changes while a user has the live stream open: enforced on the next event.
- Shared links (spec 005): they require login and respect the viewer's scope.

## Requirements *(mandatory)*

### Functional Requirements

**Authentication**

- **FR-001**: Local passwords MUST be hashed with argon2id using documented parameters; minimum length and breached-password checks against a bundled list of common passwords.
- **FR-002**: TOTP second factor MUST be supported, optional or mandatory per role, with recovery codes shown once.
- **FR-003**: OIDC (authorization code with PKCE) and LDAP/LDAPS (including Active Directory) MUST be supported with group-to-role and group-to-scope mapping.
- **FR-004**: Sessions MUST use secure, HttpOnly, SameSite=Strict cookies (without the secure mark only on a local address without encryption, 005 R-04), rotate on login and privilege change, expire on idle and absolute timeouts, and be revocable individually and per user.
- **FR-005**: Login MUST be rate limited per account and per source IP with temporary lockout; responses MUST not reveal whether an account exists.
- **FR-006**: The installer MUST create the first admin with a one-time password that expires and forces a change.

**Authorization**

- **FR-007**: Permissions MUST include at least: view calls; view raw SIP; deep search; export; listen to audio; create RTP captures; manage alerts; manage nodes and enrollment; manage correlation and review links; send correlation pairs (007 FR-017); manage analysis rules, profiles and suppressions; acknowledge findings; manage users, roles, tokens and SSO; view audit log; manage settings (retention, archive, trunks, normalization); use admin SQL console (when enabled). Deep search needs view raw SIP, and view raw SIP needs view calls (004 FR-035); a role or token without them MUST be refused.
- **FR-008**: Roles MUST be editable sets of permissions. Built-in roles: viewer (view calls), operator (viewer plus raw SIP, deep search, export), listener (operator plus listen to audio), admin (all). Built-in roles can be cloned but not deleted.
- **FR-009**: Data scopes MUST restrict a user or token to tenants, trunks or nodes. Scope filters MUST be applied on the server in every data path: search, live stream, call detail, aggregates, alerts, exports, captures and API. A scope by node shows a whole call when at least one of its nodes observed it (004 FR-035); keeping customers apart is done with tenants.
- **FR-010**: SRTP keys found in SDP MUST be viewable only with the listen permission (spec 010).

**Tokens**

- **FR-011**: API tokens MUST have a name, owner, permissions (subset of the owner's), scope, expiry and last-used time; secrets MUST be shown once and stored hashed; tokens MUST be revocable. Tokens created with 004 (FR-034) MUST keep working with the same permissions and nodes, and MUST receive an owner when this feature is installed; the preferences and saved searches of a token (005) pass to the user who becomes its owner. Owners MUST be able to renew their tokens from the UI and the API, under the rules of 005 FR-032.

**Audit**

- **FR-012**: The system MUST audit: logins (success, failure, lockout), logouts, password and second-factor changes, SSO mapping results, searches (query and range), deep searches, call detail views of raw SIP, exports, audio listening (start and stop), capture rules, link confirmations and rejections, node enrollment and revocation, alert and setting changes, user, role, scope and token changes, and authorization failures.
- **FR-013**: Audit records MUST be append-only at the database level for application roles, have their own retention, and be exportable (CSV and JSON) and optionally forwarded to syslog.

**Tenancy**

- **FR-014**: Tenants MUST be definable with their trunks and nodes; data MUST carry its tenant at ingest based on trunk and node mapping.

### Key Entities

- **User**, **Role**, **Permission**, **Scope** (tenants, trunks, nodes), **Tenant**, **Session**, **API token**, **SSO provider and mapping**, **Audit record**.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: The authorization matrix test covers 100% of endpoints and screens with zero unexpected allows.
- **SC-002**: Scope isolation tests find zero cross-tenant leaks across all data paths.
- **SC-003**: Every audited action in FR-012 produces exactly one audit record in tests.
- **SC-004**: Password hashing and session checks add under 5 ms per authenticated request on average (excluding login hashing).

## Testing Requirements

- Authorization matrix and scope isolation suites; login abuse tests (rate limits, lockout, enumeration); OIDC and LDAP integration tests with test providers; database-level tests for audit immutability.

## Documentation Requirements

- Users and roles guide, permission reference, tenancy and scopes guide, SSO setup (OIDC and LDAP/AD), token management, audit log guide, account recovery, in English and Spanish.

## Assumptions

- Organizations without SSO use local accounts with TOTP.

## Out of Scope

- SAML (can be added later through the same SSO interface), SCIM provisioning.
