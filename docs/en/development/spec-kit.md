---
title: Spec Kit workflow
section: 12
status: complete
---

# Spec Kit workflow

Every feature starts from a specification and follows the Spec Kit flow. The constitution (`docs/speckit/constitution.md`) governs all of them.

1. **Specify**: `specs/NNN-name/spec.md` with user stories, functional requirements (`FR-NNN`) and success criteria.
2. **Clarify**: open questions are answered and recorded in the specification.
3. **Plan**: `plan.md`, `research.md`, `data-model.md`, `contracts/` and `quickstart.md`, with a check of each constitution principle.
4. **Tasks**: `tasks.md`, ordered by user story, each task with its files.
5. **Analyze**: a consistency pass over specification, plan and tasks.
6. **Implement**: tasks are done in order and marked `[X]`.

## Status and requirement coverage

Each specification has a `**Status**:` line: `Draft`, `Planned`, `Implementing` or `Implemented`. Requirement IDs are qualified by their specification, for example `012/FR-003`, and tests cite them.

- While a specification is `Implementing`, `make check` fails on any of its requirements without a test, except those listed under `## Delivery Passes` for a later pass.
- When it is `Implemented`, every requirement needs a test.
- With `STRICT_REQ=1` (releases), every requirement of every specification is enforced.

## Delivery passes

Some features are built in two passes. The foundation pass provides what other features need first; the completion pass finishes what depends on later features. The specification lists the requirements of the completion pass, so coverage reports them as pending until then.
