# Feature Specification: Investigation Workspace

**Feature Branch**: `013-investigation-workspace`
**Created**: 2026-12-19
**Status**: Draft
**Input**: Support real incident work: open an investigation case, preserve a time window and selected calls beyond normal retention, pin calls, add notes, build a timeline, compare periods, share expiring links with colleagues, and export a case evidence package for a post-incident report.

## Context

Engineers investigating an outage or a carrier dispute need to keep evidence while normal retention keeps deleting old data, collect the relevant calls in one place, write notes and share them. This feature adds cases on top of search (004), call detail (005), metrics and baselines (006), exports (010) and permissions and audit (008). Preservation copies data into protected storage instead of disabling retention, so storage behavior stays predictable (Principles III and V). Nothing in a case changes the stored calls or their findings (Principle XIV).

Related specifications: 003, 004, 005, 006, 008, 010.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Open a case and preserve evidence (Priority: P1)

During an incident between 15:20 and 16:10, an engineer opens a case "Trunk carrier-a, one-way media", sets the time window and scope (trunk carrier-a), and enables preservation. The calls and per-minute statistics of that window are copied into protected case storage, so they remain available after the normal retention would have deleted them.

**Why this priority**: Evidence that disappears with retention makes incident analysis and disputes impossible.

**Independent Test**: Create a case with preservation, advance the clock beyond retention, and verify the preserved calls (rows and detail) and statistics remain accessible from the case while normal data was dropped.

**Acceptance Scenarios**:

1. **Given** a case with a time window and scope, **When** preservation is enabled, **Then** matching call rows, detail blocks and per-minute statistics are copied into case storage in the background, with progress and a size estimate shown before confirming.
2. **Given** preservation would exceed the configured case storage quota, **When** the engineer confirms, **Then** the operation is refused with the required and available sizes.
3. **Given** a preserved case, **When** normal retention drops the original partitions, **Then** the case's calls open normally from case storage.

---

### User Story 2 - Pin calls, take notes, build a timeline (Priority: P1)

The engineer pins representative calls to the case from search or call detail, writes notes (Markdown) on the case and on individual calls, and adds timeline entries ("15:22 first one-way media finding", "15:40 carrier ticket opened"). The case shows pinned calls with their key metrics and findings, the notes and the timeline in time order.

**Why this priority**: Investigation work needs a shared place for selected evidence and reasoning.

**Independent Test**: Pin and unpin calls, add notes and timeline entries, verify ordering, edit history and permissions.

**Acceptance Scenarios**:

1. **Given** an open case, **When** a call is pinned, **Then** it appears in the case with its summary, highest finding severity and a link to its detail; pinning also preserves that call if case preservation is enabled.
2. **Given** notes edited by two users, **When** the case is viewed, **Then** the latest version is shown and earlier versions are available in the note history with author and time.

---

### User Story 3 - Compare periods (Priority: P2)

From the case, the engineer compares the incident window with the same weekday and time in the previous four weeks for ASR, NER, SRD p95, one-way media rate, loss and MOS, by trunk.

**Why this priority**: Distinguishes an incident from normal behavior for that time of week.

**Independent Test**: Generate synthetic traffic with a window of injected loss and failures; verify the comparison values against aggregates.

**Acceptance Scenarios**:

1. **Given** a case window, **When** the comparison opens, **Then** metrics for the window and for each comparison period are shown with absolute and relative differences, computed from per-minute aggregates.

---

### User Story 4 - Share with colleagues safely (Priority: P2)

The engineer creates a link to the case (or to one call) that expires in 7 days and sends it to a colleague. The colleague must log in and sees only what their own permissions and scope allow.

**Why this priority**: Collaboration without weakening access control.

**Independent Test**: Create links with different expiries; open them as users with and without access; verify expiry, revocation and audit.

**Acceptance Scenarios**:

1. **Given** a share link, **When** a logged-in user within scope opens it, **Then** the case or call opens; **When** a user without scope opens it, **Then** the server answers as if it did not exist.
2. **Given** an expired or revoked link, **When** opened, **Then** it shows an expired message and the attempt is audited.

---

### User Story 5 - Export the case (Priority: P2)

At the end, the engineer exports a case evidence package: case summary, timeline, notes, period comparison, list of pinned calls with metrics and findings, and the capture files of the selected calls, ready to attach to a post-incident report or a carrier ticket.

**Why this priority**: Closes the loop with stakeholders outside Aztarn.

**Independent Test**: Export a case and verify the package contents, language selection and that capture files open in Wireshark.

**Acceptance Scenarios**:

1. **Given** a case, **When** exported, **Then** a zip contains a report (Markdown and PDF), the timeline, notes, comparison tables and one evidence package per selected call (spec 010), in the selected language.

### Edge Cases

- Overlapping cases preserving the same calls: stored once, referenced by both, released when the last case releases them.
- Case closed: becomes read-only; preservation retention for closed cases is configurable (for example 1 year), then storage is released with a warning to case owners beforehand.
- Calls whose detail had already expired when the case was created: listed with a notice; preserved from the archive if archiving is enabled.
- Large windows: preservation runs as a bounded background job; the UI shows the estimate first.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Users with permission MUST be able to create cases with title, description, owner, participants, status (open, monitoring, closed), time window and scope (tenant, trunks, nodes, saved search).
- **FR-002**: Preservation MUST copy matching call rows, detail blocks and per-minute statistics into protected case storage with its own quota and retention, deduplicating data shared between cases.
- **FR-003**: Preservation MUST show an estimate before confirmation, run as a bounded background job with progress, and be refused when it would exceed quota.
- **FR-004**: Users MUST be able to pin and unpin calls (from search, call detail or live panel) to a case; pinned calls MUST be preserved when case preservation is enabled.
- **FR-005**: Cases MUST support Markdown notes at case and call level, with version history (author, time), and timeline entries with time, author, text and optional links to calls or findings.
- **FR-006**: Cases MUST offer period comparison against configurable previous periods (default: same weekday and time over the previous four weeks) for standard metrics from per-minute aggregates.
- **FR-007**: Share links MUST target a case or a call, have an expiry (configurable maximum), require authentication, apply the viewer's permissions and scope, be revocable, and be audited when created, used or rejected.
- **FR-008**: Case export MUST produce a zip with a report (Markdown and PDF), timeline, notes, comparison tables and per-call evidence packages, in English or Spanish.
- **FR-009**: Closing a case MUST make it read-only; closed-case retention MUST be configurable, with notification to owners before release.
- **FR-010**: Case actions (create, preserve, pin, note, share, export, close, release) MUST be audited, and MUST NOT modify stored calls or their findings.

### Key Entities

- **Case** (title, status, owner, participants, window, scope, preservation state), **Preserved item** (call or aggregate reference, storage reference, cases referencing it), **Pin**, **Note** (with versions), **Timeline entry**, **Share link** (target, creator, expiry, revoked), **Case export job**.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Preserved calls remain fully accessible after their original partitions are dropped (100% in tests).
- **SC-002**: Preservation of a 1-hour window with 100,000 calls completes within 10 minutes on the reference hardware without raising search p95 latency by more than 25%.
- **SC-003**: Share links never grant access beyond the viewer's scope (zero leaks in the scope isolation suite).
- **SC-004**: Case exports open correctly and their capture files decode in Wireshark command-line tools (100% in tests).

## Testing Requirements

- Preservation lifecycle tests with simulated retention; quota tests; deduplication across cases; share link scope and expiry tests; export content tests in both languages.

## Documentation Requirements

- Investigation workflow guide (open case, preserve, pin, notes, timeline, compare, share, export, close), case storage sizing and retention, in English and Spanish.

## Assumptions

- Case storage uses the same database as call data, in dedicated tables or partitions excluded from normal retention.

## Out of Scope

- Ticketing system integration (cases can be linked by URL in notes).
