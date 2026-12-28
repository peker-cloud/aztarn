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
├── definitions.json          # optional: the definitions that an administrator made (006 configuration.md); the defaults without it
├── README.md                 # optional: longer description, how the case was produced
└── expected/
    ├── assembly.yaml
    ├── counters.yaml
    ├── measurements.yaml
    ├── findings.<profile>.yaml
    ├── trunks.yaml           # only with definitions.json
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
node_drops:                  # optional: when a node dropped data (006)
  node-a: [{from_us: 5000000, to_us: 9000000}]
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

## `expected/measurements.yaml`

What 006 measures does not depend on the analysis profile, so there is one file. Times are microseconds; `null` is unknown (never 0). A part (`early`, `answered`) that a stream does not have is absent.

```yaml
calls:
  - call_key: c1
    session: {ring_us: 100000, answer_us: 2000000, srd_us: 100000, sdd_us: 30000, duration_us: 8140000, released_by: caller, final_status: null}
    media_class: both                   # both | one_way | no_media | null
    scores:
      - {direction: from_caller, mos: 4.310, estimated: true, delay_us: 150000, delay_from: assumed}
    streams:
      - node: node-a
        direction: from_caller
        src: 192.0.2.10:10000
        dst: 198.51.100.20:20000
        codec: PCMU
        answered: {packets: 400, lost: 3, loss_pct: 0.744, max_burst: 1, jitter_mean_us: 125, jitter_max_us: 310, out_of_order: 0, duplicates: 0, silences: 0, first_t_us: 2040000, last_t_us: 10020000}
        mos: 4.310                      # or null, with the reason
    reports:
      - {node: node-a, direction: from_caller, blocks: 2, loss_pct: 0.750, jitter_mean_us: 1200, mos: null}
```

## `expected/findings.<profile>.yaml`

```yaml
calls:
  - call_key: c1
    findings:
      - rule: media.one-way
        rule_version: 1
        severity: warning
        direction: from_callee
        node: node-a
        measured: 15 s
        threshold: 10 s
        from_us: 2000000
        to_us: 17000000
        evidence: [stream:node-a:0, message:4]
        confidence: 0.900
    segments: []                        # where a measurement crosses its threshold first
    not_evaluated:
      - {rule: media.early-missing, reasons: [disabled]}
```

Every rule that is in neither list was evaluated and its condition was not met. Rule IDs, parameters and reasons are those of [006](../../006-quality-analytics/contracts/rules.md). Evidence of a time range is not repeated, because it is `from_us` to `to_us`.

A profile with no findings is written as `findings: []`, because explicitly empty is what false-positive tests check against (006 SC-001).

## `expected/trunks.yaml`

What the definitions of the case say of each call. `null`: without it.

```yaml
calls:
  - call_key: c1
    trunk_in: customer
    trunk_out: carrier-b
    caller_digits: "15550001"
    callee_digits: "15550002"
    destination: national
```

## `expected/correlation.yaml`

```yaml
links:
  - legs: [c1, c2]
    method: header                   # header | replaces | platform | external | media_fingerprint | similarity (007)
    kind: deterministic              # deterministic | probable
    confidence: null                 # required (percent, 1..99) when probable
    transfer: true                   # only of a transfer
    in_progress: true                # only when it was found while both calls went on, from their media
    also: [media_fingerprint]        # only when other methods found it too
groups:
  - [c1, c2]                         # each whole call, its legs by start
not_evaluated:
  - {leg: c3, method: media_fingerprint, reason: encrypted}
```

Only cases with the tag `legs` have this file. `links` are those left at the end, without the withdrawn ones; `not_evaluated` is what each call says when it closes, without the methods that are off.

## Rules enforced by `make check` (golden sub-check)

1. `case.yaml` validates against the schema above. `id` equals the directory name, and the requirement IDs exist in the catalog.
2. The capture is 2 MB or less and readable by `internal/pcapio`. When `origin` is `field-anonymized`, the section header comment shows it was anonymized by aztarn.
3. At least one expected file is present, and every expected file is canonical (rewriting it gives no change).
4. `reviewed: true` for every case (the suite fails otherwise, and the check lists the case). An unreviewed case is compared too: a difference is shown as such.
5. `definitions.json`, when present, is valid and has nothing unknown.
6. No email address outside the allowlist in any file of the case (this is also part of the global email scan).
