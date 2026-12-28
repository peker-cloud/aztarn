# Specification Quality Checklist: Leg Correlation

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-27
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

- Resolved on 2026-12-27: fingerprints also for streams in progress (FR-011, decision D22), external pairs through the API (FR-017, D23) and settings in the UI and the API (FR-023, D23); constitution 1.0.6.
- Accepted deviation: the spec names SIP, RTP and Asterisk terms. They are the subject of the product and its normative vocabulary (Principle XV).
- Revised on 2026-12-27 against the constitution and the implemented 001 to 006:
  - The same Call-ID across proxies is one call since 002 and is no longer a method.
  - The connection to Asterisk is opened by the collector only: Principle IV allows an agent to connect only to its collector.
  - Silence and shared recordings do not count as a fingerprint, and a constant header value stops linking (FR-014, FR-015).
  - Links appear while calls are in progress (FR-001, SC-004), and a method that could not be applied says why (FR-016).
  - Recalibration only runs when an administrator asks for it (Principle XIV).
  - Added the view of the whole call as first story, and FR-011 to FR-030: defaults, bounds, search, API, access and backups.
- FR-001 to FR-010 and SC-001 to SC-004 keep their numbers.
