---
title: Golden corpus
section: 11
status: complete
---

# Golden corpus

The golden corpus is the source of truth for call assembly, ordering, correlation, quality metrics and findings. Each case is a small capture plus the expected result of every stage. Every issue found in the field becomes a golden case before it is fixed.

## Layout of a case

```text
testdata/golden/<case-id>/
├── case.yaml
├── capture.pcapng
├── README.md
└── expected/
    ├── packets.yaml
    ├── assembly.yaml
    └── findings.standard.yaml
```

`case.yaml` describes the case:

```yaml
id: basic-call
description: One answered INVITE dialog over UDP between two documentation addresses.
tags: []
origin: synthetic
requirements: [012/FR-002]
profiles: []
reviewed: false
reviewed_by: ""
```

- `origin` is `synthetic`, `lab` or `field-anonymized`. Field captures must be anonymized first (see [Anonymizing captures](anonymization.md)); their `capture.pcapng` carries the `anonymized by aztarn` comment.
- The capture is at most 2 MB, uncompressed.
- `requirements` lists the requirements the case verifies.
- `reviewed_by` is a role or a handle, never an email address.

The expected files are canonical YAML: keys in a fixed order, times in integer microseconds relative to the first packet, percentages with three decimals. Regenerating them gives an empty diff when nothing changed.

## Adding a case

1. Create the directory with `case.yaml` and `capture.pcapng`.
2. Run every stage and write the expected files:

```bash
make golden-add CASE=testdata/golden/two-node-skew-40ms
```

3. Read every file in `expected/`. It is the result the code must keep producing.
4. Set `reviewed: true` and `reviewed_by` in `case.yaml`.

`make golden-add` validates the case first and exits with code 1, writing nothing, when `case.yaml` is missing, the capture is over 2 MB, a field capture is not anonymized, or a requirement does not exist. It always sets `reviewed: false`, because new expected files need a person to read them.

## Running the corpus

```bash
make test-golden
make test-golden RUN=TestGolden/basic-call/packets
```

A difference prints the expected and the actual result side by side, and for call flows an ASCII ladder of both. An unreviewed case fails, and `make check` (sub-check `golden`) lists unreviewed or malformed cases.
