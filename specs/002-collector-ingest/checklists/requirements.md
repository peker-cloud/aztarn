# Specification Quality Checklist: Collector Ingest and Call Assembly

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

- Accepted deviation: the spec names HEP v2/v3, mutual TLS, `/healthz` and `/readyz`, `--check-config` and `SIGHUP`. These are product constraints from the constitution (Principles IV, IX, XIII and Technology Constraints) and from the 001 agent protocol, not free implementation choices. No language or library is named; "database" stays generic outside the reference hardware.
- Revised on 2026-12-22 against the constitution and the implemented 001 agent:
  - "Alert" replaced by collector events and self metrics (Principle XIV: nothing notifies by itself; alert rules belong to 009) in FR-010, FR-015 and User Stories 3 and 4.
  - FR-012 late messages no longer "append to the stored call"; they are stored as an addition without rewriting it (Principle V, insert-only).
  - Added the collector side of 001: agent protocol (FR-024), enrollment, renewal and revocation (FR-025, User Story 5), node status (FR-026), truncated fields (FR-028).
  - Added capture timestamps only (FR-027, Principle I), diagnostic bundle (FR-029, Principle XIII), graceful stop (FR-030), configuration and reload (FR-031, Principle IX), SC-007 idle footprint and SC-008 HEP acceptance (constitution budgets).
  - Defaults set for the close grace period and timeouts (aligned with 001's clarified defaults), the deduplication window, the late window, the clock thresholds and the cap sizing.
  - Skew in User Story 1 aligned with SC-002 (50 ms); SC-006 now states its targets; product names of HEP sources replaced by generic roles.
  - Existing FR numbers are kept, because 001 and 012 cite 002 FR-004, FR-005, FR-006 and FR-009; new requirements are numbered FR-024 to FR-031.
- Resolved on 2026-12-22: scale-out is deferred (answer A). FR-020 and FR-021 now keep call ownership and correlation summaries behind interfaces for a single collector; several collectors are Out of Scope.
- Clarification session 2026-12-22: HEP key required by default with a per-source "no key" exception (FR-002), the collector's clock as the reference for corrected time (FR-009), and evicted early dialogs counted in aggregates rather than stored (FR-014).
- Terminology checked against `docs/speckit/terminology.md`: no judgment words found.
