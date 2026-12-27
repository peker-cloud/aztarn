# Contract: Golden case layout and expected-file schemas

FR-002. Every expected file is canonical YAML:
- keys in the order shown here;
- times as integer microseconds relative to the first packet of the case (`t_us`);
- durations as integer microseconds;
- percentages as decimals with 3 digits;
- addresses as `ip:port`.

The `internal/golden` package writes these files with stable formatting, so regenerating them gives an empty diff when nothing changed.

```text
testdata/golden/<case-id>/
├── case.yaml
├── capture.pcapng            # ≤ 2 MB, uncompressed, anonymized or synthetic
├── README.md                 # optional: longer description, how the case was produced
└── expected/
    ├── assembly.yaml
    ├── counters.yaml
    ├── measurements.<profile>.yaml
    ├── findings.<profile>.yaml
    ├── correlation.yaml
    └── <feature-stage>.yaml  # e.g. registration.yaml (014), export.yaml (010)
```

## `case.yaml`

```yaml
id: two-node-skew-40ms
description: Call through two observation points whose clocks differ by 40 ms; ACK must follow 200 OK.
tags: [multi-node, clock-skew]
origin: synthetic            # field-anonymized | synthetic | lab
anonymized:                  # required when origin is field-anonymized
  tool_version: 0.1.0
  options: {rtp_payload: zero, time_shift: epoch, scrub_agents: false}
  verified: true
requirements: [002/FR-004, 002/FR-006]
profiles: [conservative, standard]
clock_skews: {node-b: 40000}
clock_offsets:               # optional: offsets that change during the capture
  node-c: [{t_us: 0, offset_us: 0}, {t_us: 30000000, offset_us: 20000}]
reviewed: false
reviewed_by: ""
```

Multi-node captures have one pcapng interface per observation point, named with the node ID; a capture with a single interface is one node, `node-a`. The assembly stage replays each node's packets through the capture agent pipeline. Each node reports the offset from `clock_offsets` or `clock_skews` (0 when absent) as its measured offset. The exception is a node whose name starts with `hep-`: it is replayed as a HEP source without a measured offset, so its offset is estimated.

## `expected/assembly.yaml`

```yaml
calls:
  - call_key: c1                      # stable label inside the case
    call_ids: [3f2a9c41e0b7]          # anonymized Call-IDs belonging to the call
    hops:                             # causal order (Principle I)
      - seq: 1
        t_us: 0
        node: node-a
        src: 192.0.2.10:5060
        dst: 192.0.2.20:5060
        transport: udp
        message: INVITE sip:5550001@example.org
        cseq: 1 INVITE
        branch: z9hG4bK1a2b
        merged_duplicates: 1          # copies of the same message seen at other nodes
      - seq: 2
        t_us: 412
        node: node-b
        src: 192.0.2.20:5060
        dst: 192.0.2.10:5060
        message: "100 Trying"
        cseq: 1 INVITE
        correction: {offset_us: -40000, source: measured}
    corrections:
      - node: node-b
        offset_us: -40000
        source: measured              # measured | estimated
```

## `expected/counters.yaml`

```yaml
streams:
  - call_key: c1
    node: node-a
    direction: a-to-b                 # relative to the call's caller
    ssrc: 0x1a2b3c4d
    src: 192.0.2.10:40000
    dst: 192.0.2.20:30000
    packets: 1500
    lost: 3
    loss_pct: 0.200
    jitter_us: 1200
    first_t_us: 1803000
    last_t_us: 31803000
    unknown: []                       # fields that cannot be measured, listed by name (Principle I: never 0)
```

## `expected/measurements.<profile>.yaml` and `expected/findings.<profile>.yaml`

```yaml
# measurements
calls:
  - call_key: c1
    pdd_us: 820000
    sdd_us: 15000
    mos_estimated: {a-to-b: 4.31, b-to-a: 4.28}
    rtt_us: null                      # null = unknown (no RTCP LSR/DLSR); never 0
```

```yaml
# findings
calls:
  - call_key: c1
    findings:
      - rule: media.one-way
        rule_version: 1
        severity: warning
        measured: "b-to-a packets 0 after answer"
        threshold: "> 0 packets within 10000000 us"
        evidence: [stream:node-a:b-to-a, hop:7]
        confidence: null
```

Since 006, each call also has `outcomes`: the rules that were not evaluated, each with its reasons. Rule IDs, parameters and reasons are those of [006](../../006-quality-analytics/contracts/rules.md).

A profile with no findings is written as `findings: []`, because explicitly empty is what false-positive tests check against (006 SC-001).

## `expected/correlation.yaml`

```yaml
links:
  - legs: [c1, c2]
    method: header-x-cid             # deterministic | media-fingerprint | similarity | external | user
    certainty: deterministic         # deterministic | probable
    confidence: null                 # required (0..1) when probable
```

## Rules enforced by `make check` (golden sub-check)

1. `case.yaml` validates against the schema above. `id` equals the directory name, and the requirement IDs exist in the catalog.
2. The capture is 2 MB or less and readable by `internal/pcapio`. When `origin` is `field-anonymized`, the section header comment shows it was anonymized by aztarn.
3. At least one expected file is present, and every expected file is canonical (rewriting it gives no change).
4. `reviewed: true` for every case (the suite fails otherwise, and the check lists the case).
5. No email address outside the allowlist in any file of the case (this is also part of the global email scan).
