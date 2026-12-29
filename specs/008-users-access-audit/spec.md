# Feature Specification: Users, Access Control and Audit

**Feature Branch**: `008-users-access-audit`
**Created**: 2026-12-19
**Status**: Draft (revised 2026-12-28)
**Input**: Complete user management from the first release: local accounts with a second factor, SSO through OIDC and LDAP, editable roles built from fine-grained permissions, data scopes per tenant, trunk or node enforced on the server, API tokens, and an append-only audit log.

## Context

Aztarn shows who called whom, and the text of the signaling. Today (004, 005) whoever has an API token signs in with it: the token takes the place of the person and of their role, it is created with a command on the server, and it can only be limited to nodes. This feature adds people: accounts, roles, sign-in through the organization, limits that keep customers apart, and one place to see who did what.

It extends what exists and does not replace it:

- **One access decision** (004 FR-026, decision D18). Users are another kind of identity in the same place; there is no second check.
- **The same sessions** (005 FR-023, decision D19) and **the same tokens** (004 FR-034), which gain an owner.
- **The records that are already written**: administrative actions (002) and accesses (004 FR-030). This feature adds the actions of users to them, and the screen to read them.
- **The trunks of 006**, from which tenants are built.

This feature delivers its own screens inside the frame of 005 (005 FR-021): sign-in with an account, my account, users, roles, tenants, tokens, SSO mappings and the audit viewer.

Related specifications: 002 (enrollment, administrative records), 003 (operational data, backups), 004 (access decision, tokens, access record), 005 (sessions, frame), 006 (trunks, aggregates, overrides per tenant), 007 (legs outside the access of a person), 009 (alerts per tenant), 010 (export and audio, whose permissions it adds), 011 (the installer calls the command of FR-006), 012 (security suites), 013 (expiring links).

## Clarifications

### Session 2026-12-28

- Q: Once users exist, can a person still sign in to the web interface with an API token? → A: Until the first administrator has their account ready. Afterwards a token only opens the monitoring screen, unless an administrator allows it again (FR-016, decision D24).
- Q: When a call enters by a trunk of one tenant and leaves by a trunk of another, who sees it? → A: Both, whole (FR-020, decision D24).
- Q: Can a tenant have its own administrator? → A: Not in this feature. Only administrators of the whole installation manage people (FR-022).
- Q: When a tenant is added to an installation that already has calls, do its people see the earlier ones? → A: No, only calls from that moment on; the screen says since when there is data (FR-014).
- Q: When an account is deleted, does the name of the person stay in the audit log? → A: Yes, until the records expire by age. Disabling is the recommended action, so that nothing of interest is lost; deleting is a separate step on a disabled account (FR-029).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - First administrator and local accounts (Priority: P1)

Whoever installs Aztarn runs one command on the server and gets a one-time password. They sign in, choose their own password, enroll a second factor with a phone application, and create accounts for the team without going back to the server.

**Why this priority**: Everything else needs accounts to exist.

**Independent Test**: On a new installation and on one upgraded from tokens only, create the first administrator, sign in, enroll the second factor, create an account, and sign in with it.

**Acceptance Scenarios**:

1. **Given** an installation without users, **When** the command for the first administrator runs on the server, **Then** one administrator exists with a one-time password that is printed once, expires, and is never written to a log.
2. **Given** an account with a one-time password, **When** its owner signs in, **Then** they can do nothing until they choose a password of their own.
3. **Given** a role that requires a second factor, **When** one of its users signs in without having one, **Then** they enroll it before they reach any other screen, and receive recovery codes that are shown once.
4. **Given** repeated wrong passwords for an account, **When** the limit is reached, **Then** new sign-ins to it wait for a time, the sessions already open go on, and the answers are the same as for an account that does not exist.
5. **Given** a person who leaves, **When** an administrator disables and later deletes their account, **Then** the audit log still says by name what they did, and their shared searches still work.
6. **Given** a team that signs in with tokens, **When** the first administrator finishes setting up their account, **Then** a token opens only the monitoring screen, the sign-in screen explains it, and programs that use the API notice nothing.
7. **Given** an administrator who lost their password and their second factor, **When** the recovery command runs on the server, **Then** they can sign in again, and the audit log has it.

---

### User Story 2 - Roles with precise permissions (Priority: P1)

An administrator clones the operator role as "Carrier support", removes deep search, adds the review of links, and gives it to two people. Both work with it from their next request.

**Why this priority**: Reading signaling, searching inside messages and changing rules have different consequences; access must be precise.

**Independent Test**: For each permission, use every screen, endpoint, live stream and action with it and without it.

**Acceptance Scenarios**:

1. **Given** a role without "view raw SIP", **When** its user asks for the messages of a call by the screen or by the API, **Then** the server refuses, and the attempt is recorded.
2. **Given** a role that is changed, **When** it is saved, **Then** its users have the new permissions on their next request without signing in again, and what they lost (live streams, deep searches) ends within 5 seconds.
3. **Given** a permission that needs another one, **When** a role is saved without it, **Then** it is refused, and the message names what is missing.
4. **Given** the last active administrator without limits, **When** anybody tries to disable, delete or limit them or to remove their role, **Then** it is refused.

---

### User Story 3 - Keep customers apart (Priority: P1)

An installation observes the traffic of two customers. The administrator defines two tenants, each with its trunks. The people of customer A see only the calls of A, in the live panel, the search, the statistics and by a direct address, and nothing tells them that B exists.

**Why this priority**: It is required for any shared installation, and a leak is unacceptable.

**Independent Test**: With traffic of two tenants and calls of none, use every path that returns data as a person of A, and look for anything of B: calls, names, numbers, totals and suggestions.

**Acceptance Scenarios**:

1. **Given** a person limited to tenant A, **When** they ask for a call of B by its address, **Then** the answer is the same as for a call that does not exist.
2. **Given** a person limited to tenant A with the live panel open, **When** a call of B starts, **Then** nothing of it reaches their browser, and the totals on the screen count only the calls of A.
3. **Given** a whole call with one leg of A and another of B, **When** a person of A opens it, **Then** they see their leg and are told that there are legs outside their access, without any data of them (007).
4. **Given** a tenant defined today over calls of the last month, **When** one of its people searches the month, **Then** they get the calls since today, and are told since when there is data.
5. **Given** a call that belongs to no tenant, **When** a limited person searches, **Then** it does not appear; an administrator can list those calls to complete the definitions.
6. **Given** a call that enters by a trunk of A and leaves by a trunk of B, **When** a person of either opens it, **Then** they see it whole, and the names of the other tenant and of its trunks do not appear.
7. **Given** a person whose limits change while the live panel is open, **When** they are saved, **Then** they apply within 5 seconds.

---

### User Story 4 - Sign in with the account of the organization (Priority: P2)

An organization connects its identity provider through OIDC, or its directory through LDAP. People sign in with the account they already have, and their groups decide the role and the limits they get.

**Why this priority**: Larger organizations require it; the others work with local accounts.

**Independent Test**: With a test provider of each kind: groups that match, that do not match and that change, a provider that does not answer, and hostile answers.

**Acceptance Scenarios**:

1. **Given** a person in a mapped group, **When** they sign in for the first time, **Then** their account is created with the roles and limits of the mapping, without anybody preparing it.
2. **Given** a person who is in no mapped group, **When** they sign in, **Then** access is refused, and the administrator can see in the audit log which groups arrived.
3. **Given** a person who was removed from the mapped groups, **When** their groups are checked again or they sign in, **Then** their sessions end.
4. **Given** a provider that does not answer, **When** a local administrator signs in, **Then** they can, and the screen shows the state of the provider.

---

### User Story 5 - Tokens with an owner (Priority: P2)

A person creates a token for their monitoring script from their account, with fewer permissions than they have and an expiry. The tokens that existed before go on working, and the administrator gives each one an owner.

**Why this priority**: Programs need access, and today only somebody with access to the server can give it.

**Independent Test**: Create, use, renew and revoke tokens from the UI and the API; upgrade an installation with tokens and verify that nothing changes for them; disable an owner.

**Acceptance Scenarios**:

1. **Given** a person who creates a token, **When** they ask for a permission or a limit wider than theirs, **Then** it is refused.
2. **Given** a token whose owner loses a permission, **When** it is used, **Then** it no longer has it; if the owner is disabled, the token does not work until it has another owner.
3. **Given** an installation with tokens, **When** it is upgraded, **Then** every token goes on with the same permissions and nodes, media keys apart (FR-010), and is listed as without an owner.
4. **Given** a token without an owner, **When** an administrator assigns it to a person, **Then** its saved searches and preferences pass to that person.

---

### User Story 6 - See who did what (Priority: P1)

A customer asks who looked at a certain call. The administrator opens the audit viewer, filters by that call, and sees who opened it, when and from where. For another question they filter by person and week, and export the result.

**Why this priority**: The records exist since 004, but reading them needs access to the server and to its files.

**Independent Test**: Do every recorded action, and find each one in the viewer by person, action, object and time; alter a record outside Aztarn and verify that it is detected.

**Acceptance Scenarios**:

1. **Given** any recorded action, **When** it takes place in the UI, the API or a command, **Then** exactly one record says who, what, on what, from where, when, and with which result.
2. **Given** any person, administrators included, **When** they look for a way to change or delete a record, **Then** Aztarn offers none, and a change made from outside is detected and shown.
3. **Given** an action that needs a record, **When** the record cannot be written, **Then** the action does not take place.

### Edge Cases

- The administrator locks themselves out: a command on the server restores the access, and leaves a record.
- The clock of a phone is a little fast or slow: the code of the previous and of the next period is accepted, and a code never works twice.
- Somebody blocks the account of another person on purpose with wrong passwords: open sessions go on, the wait has a maximum, and an administrator or the server command ends it.
- The database does not answer: signing in and the live panel go on.
- Somebody leaves the team: their account is disabled, and their searches, tokens and history remain for whoever takes over. An account whose provider no longer lets it in has no access, and is never deleted by itself.
- A person has several roles: their permissions add up. Their limits are those of the person, not of each role.
- Two administrators change the same role or user at the same time: the second one is told, as in 006 FR-027.
- A person of the provider has the same name as a local account: they are two accounts, and one never takes over the other.
- A trunk moves from one tenant to another: new calls belong to the new one, and those already stored stay with the previous one.
- Trunks of two tenants match the same address: the priorities of 006 decide the trunk, and the trunk decides the tenant.
- A backup is restored: accounts come back as they were in it, but what this installation knows as revoked or disabled stays so, as with tokens (004 FR-036). Sessions are never restored.
- Shared links (005 FR-018) ask for sign-in, and open with the permissions and limits of who opens them.

## Requirements *(mandatory)*

### Functional Requirements

Numbers FR-001 to FR-014 are stable; later requirements continue the sequence inside their group.

**Sign-in**

- **FR-001**: Local passwords MUST be hashed with argon2id using documented parameters. A password MUST have at least 12 characters and MUST NOT be in a list of common passwords that comes with Aztarn. No other composition rule and no periodic change is imposed. The work of verifying passwords MUST be bounded, so that many sign-ins at once do not take resources from receiving calls.
- **FR-002**: A TOTP second factor MUST be supported, with recovery codes that are shown once and work once. Each role says whether it is required: it is in the built-in administrator role, and optional in the others by default. An administrator can remove the second factor of a person who lost it, which leaves a record. For accounts of a provider, the second factor belongs to the provider.
- **FR-004**: Sessions are those of 005 (FR-023 and R-04, with their limits and cookie). They MUST change their secret at sign-in and when the permissions of the person grow. A person MUST be able to see and end their own sessions, and an administrator those of anybody. Changing a password MUST end the other sessions of the account.
- **FR-005**: Sign-in MUST be limited per account and per source address, with a wait that grows up to a maximum (15 minutes by default). Answers and their timing MUST NOT reveal whether an account exists or which factor was wrong. A limit MUST NOT end open sessions nor affect other people behind the same address who are signed in.
- **FR-006**: The first administrator MUST be created with a command on the server, which the installer (011) also uses. The command MUST print a one-time password once, valid for 24 hours by default, that must be changed at the first sign-in. While there is no user, the sign-in screen MUST say which command to run. The same command recovers the access of an administrator. Accounts created by an administrator start in the same way; Aztarn sends no mail.
- **FR-015**: Signing in with a local account, the administration of users, and the commands on the server MUST work while the database of calls does not answer.
- **FR-016**: Signing in to the web interface with an API token MUST work as in 005 until the first administrator has signed in with their account and finished its setup. From then on it MUST only open the monitoring screen of 005 FR-023, for wall displays, and the full sessions that were opened with a token MUST end. The sign-in screen MUST explain it to whoever tries. An administrator MUST be able to allow full sessions with tokens again, which leaves a record. The use of tokens in the API does not change.

**Single sign-on**

- **FR-003**: OIDC (authorization code with PKCE) and LDAP over an encrypted connection (including Active Directory) MUST be supported, with groups mapped to roles and limits. A mapping MUST exist for a person to enter; when several match, roles add up and limits add up. An account is created at the first sign-in and is identified by the permanent identifier of the provider, never by its name or mail.
- **FR-017**: Groups MUST be checked at every sign-in and, when the provider allows it, at least once per hour during a session. When it does not allow it, the sessions of that provider MUST last at most 12 hours by default. If a check finds that access was withdrawn, sessions MUST end; if the provider does not answer, the session goes on until its limit. The tokens of a person of a provider MUST stop working when a check finds that access was withdrawn, and when no check has confirmed it for a configurable time (30 days by default); the screens MUST say so before it happens.
- **FR-018**: Addresses and credentials of a provider stay in the configuration file, and mappings are changed in the UI and the API, as decision D23 does for the sources of 007. Credentials MUST never be shown, logged or included in a diagnostic bundle. An administrator MUST be able to test a provider and see what a person would get, without giving access: by name with LDAP, and by a trial sign-in with OIDC. Local accounts MUST keep working beside SSO.

**Permissions and roles**

- **FR-007**: Permissions are those that exist, with the same names: view calls; view raw SIP; deep search; manage nodes and enrollment; manage settings (state, trunks and normalization); manage analysis rules, profiles and suppressions; acknowledge findings; manage correlation and review links; send correlation pairs (007 FR-017). This feature adds: manage users, roles, tenants, tokens and SSO mappings; view the audit log; and listen to audio, which until 010 only allows seeing media keys (FR-010). Export and RTP captures arrive with 010, and alerts with 009; a permission MUST NOT be offered before what it allows exists (005 FR-021). Deep search needs view raw SIP, and view raw SIP needs view calls (004 FR-035); a role or token without them MUST be refused.
- **FR-008**: Roles MUST be editable sets of permissions, and a person can have several. Built-in roles: viewer (view calls), operator (viewer plus raw SIP, deep search and acknowledging findings), listener (operator plus listen to audio), administrator (all). Built-in roles can be cloned but not changed or deleted. A later feature MAY add its permissions to the built-in roles, which its documentation says; it MUST NOT add them to a role that somebody created.
- **FR-019**: Nobody MUST be able to give a permission that they do not have, or limits wider than their own, to a person, a role, a mapping or a token. At least one active local administrator without limits, whose setup is complete, MUST always exist; only the commands on the server may reset the last one.
- **FR-010**: Media keys found in SDP MUST be shown only to those who can listen to audio. For the others, the screens and the API MUST say that a key is present and hidden, in the message and wherever its text is returned, and searching inside messages MUST NOT reveal it. The stored message stays as it was captured. This also applies to the tokens that exist when this feature is installed.

**Limits and tenants**

- **FR-009**: A person or a token MUST be able to be limited to tenants, trunks or nodes; several limits add up, and without any everything is visible. Limits MUST be applied on the server in every path that returns data: search, live calls, call detail, linked legs, aggregates and quality views, concurrency, findings, deep search, totals, suggestions, lists of nodes and trunks, exports and the API. What is outside MUST be answered as if it did not exist. A limit by node shows a whole call when at least one of its nodes observed it (004 FR-035); keeping customers apart is done with tenants, and the screen where limits are set MUST say so.
- **FR-014**: Tenants MUST be definable with their trunks and nodes. A trunk or a node belongs to at most one tenant. A call takes its tenants (at most two, FR-020) from its trunks and, when none of them has one, from the node that observed it first; they are stored with the call. Definitions apply to new calls; those stored before keep what they have. When a limited person asks for a period that begins before their tenant had its first trunk or node, the screens and the API MUST say since when there is data. Calls without a tenant are visible only to people without limits, who MUST be able to list them. An installation without tenants MUST work as today, without any mention of them outside their own screen.
- **FR-020**: A call whose incoming and outgoing trunks belong to different tenants belongs to both. The people of each one MUST see it whole, because both took part in it, and it MUST count once in the statistics of each tenant and once in the totals, as with trunks (006 FR-022). The names that the administrator gave to the other tenant and to its trunks MUST NOT be shown to them. The screen of tenants and the documentation MUST say that such a call shows to each one the numbers and addresses of the other.
- **FR-021**: The statistics of 006 MUST be available per tenant, so that a limited person sees totals and rates of their own calls only, and rules MUST accept overrides per tenant, with their place in the documented order (006 FR-009). The bound on combinations (006 FR-019) applies.
- **FR-022**: Only administrators without limits manage people, roles, tenants, tokens of others and mappings; a tenant has no administrator of its own. Permissions that act on the whole installation (users, nodes, settings, rules, correlation settings, audit log) MUST NOT be combined with a limit in new accounts and tokens; existing tokens keep what they have.
- **FR-023**: Saved searches MUST be shareable with roles (004 FR-009). One shared by a limited person MUST only reach people whose limits include theirs, and the result is always that of who runs it.

**Tokens**

- **FR-011**: People MUST be able to create, renew and revoke their own tokens from the UI and the API, with a name, permissions, limits and expiry, under the rules of 004 FR-034 and 005 FR-032: the secret is shown once and stored only as a hash. What a token can do is never more than what its owner can at that moment. Creating or renewing one's own tokens needs the session of the person: a token MUST NOT be able to obtain another one for its owner. Administrators see and revoke those of everybody and can change their owner. The commands on the server stay.
- **FR-024**: Tokens that exist when this feature is installed MUST keep working with the same permissions and nodes (004 FR-037), except that media keys are hidden from them (FR-010). They are listed as without an owner until an administrator assigns one; then their saved searches and preferences pass to that person. Tokens for programs MAY stay without an owner, and only administrators manage those.

**Audit**

- **FR-012**: Besides what is already recorded (002, 004 FR-030, 005, 006, 007), the system MUST record: sign-ins (accepted, refused, limited) and sign-outs with their method, password and second-factor changes, the result of SSO mappings, changes to users, roles, limits, tenants, mappings and tokens with the values before and after, sessions ended by somebody else, exports of the audit log, calls opened without their raw SIP (once an hour for each person and call), and refusals for lack of permission. Every record names the person, and the token when one was used. Audio, captures, exports and alerts are added by 009 and 010.
- **FR-013**: Records MUST be append-only: Aztarn MUST NOT offer a way to change or delete one, and a change from outside MUST be detectable, as with the records of 002 and 004. Administrative actions and accesses keep separate limits, so that many searches never prevent an administrative action. Both have a configurable retention (365 and 90 days by default) and size; deleting by age or size MUST be recorded with the period deleted. They MAY be forwarded to syslog; it is off by default, and a syslog that does not answer MUST NOT stop anything.
- **FR-025**: The audit viewer MUST show both records in one list, filtered by person, token, action, object (a call, a number searched, a role), source address, result and time, with pages, and export what it shows as CSV and JSON. It MUST include the records from before this feature. Searching it MUST have a time range and a limit, like any search.

**Operation**

- **FR-026**: What this feature keeps (users, roles, tenants, sessions, waits of sign-in, pending second factors) MUST be bounded, with documented limits. Disabling a person MUST take effect on their next request, and MUST end their sessions, live streams and deep searches within 5 seconds.
- **FR-029**: An account MUST be able to be disabled and enabled again; disabling keeps everything it has. It is the action that the screens offer first when somebody leaves, and they say why. Deleting MUST only be possible for a disabled account, and MUST say before confirming what is lost (password, second factor, preferences, private searches) and what stays: its records with the name, and its shared searches, which pass to the administrator who deletes it. Its tokens are revoked, unless they were given another owner before. A name can be used again by another person, and the records MUST tell the two apart.
- **FR-027**: Everything the screens show or change MUST be available in the API under the rules of 004, except signing in, choosing one's own password and enrolling a second factor. It MUST work in server and standalone modes with the same results, and be included in backups, whose list of secrets (003 FR-023) MUST name password hashes and second-factor secrets.
- **FR-028**: Metrics of sign-ins by method and result, active sessions, users, and state of each provider MUST be exposed. Names of people, addresses and groups MUST NOT appear in metrics or logs.

### Key Entities

- **User**: permanent identifier, name, kind (local or of a provider), state (active, disabled), roles, limits, second factor, last sign-in, preferences and saved searches.
- **Role**: name, permissions, whether it requires a second factor, built-in or created.
- **Tenant**: name, trunks, nodes.
- **Limits**: none (everything), or a list of tenants, trunks and nodes.
- **Session** (005): identity, kind, start, last use, source address.
- **API token** (004): gains an owner and the limits by tenant and trunk.
- **Identity provider**: kind, address and credentials (configuration file), state.
- **Mapping**: provider, group, roles, limits.
- **Audit record**: who, action, object, source address, program used, time, result, values before and after.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: The access matrix covers 100 % of screens, endpoints, live streams and actions, with every permission present and absent, with zero unexpected answers.
- **SC-002**: The isolation tests find zero data of another tenant in 100 % of the paths that return data, totals, suggestions and error messages included.
- **SC-003**: Every action of FR-012 leaves exactly one record, and 100 % of the alterations made in the tests are detected, those of the newest record included.
- **SC-004**: Deciding the access adds under 5 ms on average to a request, and the search and call budgets of the constitution are met with a limit by tenant.
- **SC-005**: On a new installation, a person reaches the live panel with their own account in under 5 minutes, second factor included, with one command on the server and without editing configuration.
- **SC-006**: After an upgrade, 100 % of the existing tokens give the same answers as before, media keys apart (FR-010).
- **SC-007**: What is withdrawn (person, role, permission, limit, token) stops working on the next request, and its live streams end within 5 seconds.
- **SC-008**: 50 sign-ins at once cause no drop of received messages at the sustained load of 003 SC-007, and the collector stays within its budgets, idle ones included.
- **SC-009**: In the viewer, an administrator answers "who opened this call?" in under 1 minute, without documentation and without access to the server.

## Testing Requirements

- Access matrix and isolation suites generated from the declared screens and endpoints, so that a new one without its case fails the build (012 FR-006).
- Sign-in abuse: limits, blocked accounts, answers and timing that reveal accounts, reused codes, stolen and fixed sessions.
- Integration tests with a test provider of OIDC and of LDAP, including hostile answers, expired keys and a provider that does not answer. Fuzz targets for every new parser of external input.
- Upgrade from an installation with tokens, saved searches and records; backup and restore; the same results in both storages and both modes.
- Alteration of the records; two administrators at once; the last administrator.
- Browser, accessibility and script injection tests of 005 for every new screen, in both languages.
- Benchmarks for SC-004 and SC-008.

## Documentation Requirements

- First administrator and recovery of access; what to do when somebody leaves (disable, not delete); users and roles, with a reference of permissions; tenants and limits, with an example of two customers and what a limit by node does not do; SSO with OIDC and LDAP, step by step; tokens; reading, exporting and forwarding the audit log; moving a team from tokens to accounts; in English and Spanish.

## Assumptions

- Until 011 exists, the first administrator is created by hand with the command.
- The records of 002 and 004 are already append-only, detect alterations and work without the database. They stay where they are, and accounts are kept beside the tokens, so that both work without it; 003 FR-005 was amended for this (plan, R-02 and R-10).
- People and tokens number in the hundreds, and tenants in the tens.
- Organizations without SSO use local accounts with a second factor.

## Out of Scope

- Administrators of one tenant only.
- SAML (can be added later through the same SSO interface), SCIM provisioning.
- Passkeys and security keys as a second factor.
- Mail: invitations and password recovery by mail.
- An SQL console for administrators: no specification delivers it, so its permission is not created.
- Different retention, rules catalog or appearance per tenant, beyond the overrides of FR-021.
