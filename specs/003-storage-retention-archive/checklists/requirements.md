# Specification Quality Checklist: Storage, Retention and Archive

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-22
**Feature**: [spec.md](../spec.md)

## Content Quality

- [x] No implementation details (languages, frameworks, APIs)
- [x] Focused on user value and business needs
- [x] Written for non-technical stakeholders
- [x] All mandatory sections completed

## Requirement Completeness

- [x] No [NEEDS CLARIFICATION] markers remain
- [x] Requirements are testable and unambiguous
- [x] Success criteria are measurable
- [x] Success criteria are technology-agnostic (no implementation details)
- [x] All acceptance scenarios are defined
- [x] Edge cases are identified
- [x] Scope is clearly bounded
- [x] Dependencies and assumptions identified

## Feature Readiness

- [x] All functional requirements have clear acceptance criteria
- [x] User scenarios cover primary flows
- [x] Feature meets measurable outcomes defined in Success Criteria
- [x] No implementation details leak into specification

## Notes

- Resolved on 2026-12-22: the collector's nodes, tokens, certification authority and audit records stay in its state directory (answer A; FR-005, FR-023, FR-033).
- Accepted deviation: the spec names PostgreSQL, SQLite, zstd, S3 and Parquet. They are product constraints from the constitution (Principles V and XI and Technology Constraints), not free implementation choices.
- Revised on 2026-12-22 against the constitution and the implemented 002 collector:
  - "Alert" replaced by collector events, status and readiness (Principle XIV; notifications belong to 009).
  - A day is archived and frozen only when it is complete: a call may close up to 24 hours after its day ended, so exporting "the previous day" would have missed calls (FR-010, FR-018).
  - A maintenance role was added: an insert-only role cannot drop or create days (FR-007, FR-022; Principle IV).
  - Rehydration needs read credentials, separate from the write-only ones (FR-020).
  - The free-space threshold also covers a database on another host (FR-012).
  - Opening a call includes its late additions (User Story 1, FR-025).
  - Added the record for 002's optional full non-INVITE storage (FR-026), idempotent writes (FR-027), the reading interface (FR-028, FR-029), events, configuration, encryption, audit and a single writer (FR-030 to FR-034), and user stories for disk protection and backup.
  - SC-001 has a target (8 KB); SC-007 completes the one-hour run pending from 002.
- Existing FR numbers are kept; new requirements are FR-025 to FR-034.
