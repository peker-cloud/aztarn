# Contract: `aztarn anonymize` and `aztarn replay`

These are subcommands of the single `aztarn` binary (FR-003). Flags follow the binary's common conventions: long flags, `--help`, and exit code 0 on success. Errors go to stderr with a stable code (`AZ-NNNN`) and English text. Each command and flag below needs an English help string and a Spanish catalog entry.

---

## `aztarn anonymize`

```text
aztarn anonymize [flags] <input.pcap|input.pcapng> <output.pcapng>
```

| Flag | Default | Meaning |
|---|---|---|
| `--rtp-payload` | `zero` | `zero` (keep length, zero the bytes), `drop` (truncate to the RTP header, fixing lengths), `keep` (prints a warning) |
| `--time-shift` | `epoch` | `epoch`: shift all timestamps equally so the first packet is at 2000-01-01T00:00:00Z. `none`: keep the timestamps |
| `--scrub-agents` | `false` | Also replace User-Agent and Server values with `aztarn-anon/<n>` |
| `--mapping` | — | Write the mapping (original → synthetic) to this path. Refused if the path is inside a git working tree |
| `--mapping-in` | — | Load an existing mapping first, so several captures of one incident map the same way |
| `--identifiers` | — | File with one extra literal per line to replace (for example a customer-specific tag). Also used by `--verify` |
| `--verify` | `true` | After writing, scan the output for every original identifier, including some common encodings. Exits non-zero if any survives |
| `--max-ipv4` | `762` | Hard limit (the size of the RFC 5737 pool); can only be lowered |
| `--report` | — | Write a summary YAML: counts per identifier kind, packets rewritten, TCP streams adjusted, fragments rebuilt. Contains no originals |

**Input**: pcap (µs or ns) or pcapng with any number of interfaces. Link types: Ethernet, 802.1Q, Linux SLL and SLL2, raw IPv4 and IPv6. Payloads: SIP over UDP and TCP (TLS is passed through unchanged with a warning, because encrypted payload cannot be inspected), SDP, RTP, RTCP (including SDES), HEP v2 and v3 over UDP and TCP.

**Output**: pcapng, with one comment option on the section header: `anonymized by aztarn <version>; options=<…>`. Relative timing between packets stays exactly the same. Every IPv4, UDP and TCP checksum is valid, Content-Length matches the body, TCP seq and ack are consistent, and fragments are rebuilt.

**Exit codes**: `0` success; `1` usage error; `2` input not parseable; `3` the IPv4 pool ran out; `4` verification found surviving identifiers (the output file is deleted); `5` refused to write the mapping inside a repository.

**Guarantees** (tested):
- No original identifier appears in the output bytes (SC-005).
- The output decodes into the same SIP message sequence, the same call assembly result and the same per-direction RTP packet counts as the input, compared through the golden stages.
- Running twice on the same input with the same `--mapping-in` gives byte-identical output.

---

## `aztarn replay`

```text
aztarn replay [flags] <capture.pcap|capture.pcapng | --synth profile.yaml>
```

Exactly one sink is required:

| Sink flag | Meaning |
|---|---|
| `--iface <name>` | Sends the original frames on the interface with AF_PACKET (needs the capture capability; usually run inside a network namespace) |
| `--hep <scheme>://<host>:<port>` | `udp`, `tcp` or `tls`. Wraps SIP and RTCP (and RTP when `--hep-rtp`) in HEP v3 with the original capture timestamps. `--hep-node-id`, `--hep-node-name`, `--hep-password`; `--tls-ca`, `--tls-cert`, `--tls-key` |
| `--agent <host>:<port>` | Runs the agent pipeline on the capture and sends over the agent protocol with mutual TLS (`--tls-*`). Available once 001 is implemented; until then it exits with code 6 |

| Flag | Default | Meaning |
|---|---|---|
| `--speed` | `1` | Pacing factor relative to capture time (`0.5`, `10`, …) or `max` (no pacing, ordering kept) |
| `--loop` | `1` | Repeat the capture N times. Each iteration rewrites Call-IDs, tags, branches and RTP ports/SSRCs so calls stay distinct |
| `--rate-scale` | `1` | Overlap N shifted copies at once to multiply concurrency (for load tests) |
| `--synth` | — | Generate traffic from a synthetic profile instead of a file (`--synth-calls`, `--synth-cps`, `--seed`) |
| `--start-at` | now | Wall-clock time (RFC 3339) that the first packet maps to for HEP and agent sinks. Relative timing is kept |
| `--stats` | `false` | Print packets, bytes and pacing lag (p50/p99) at the end, as YAML |

**Exit codes**: `0` success; `1` usage error; `2` input not parseable; `3` the sink could not connect; `4` the sink rejected data (for example a HEP authentication failure); `6` the sink is not available in this build.

**Behavior guarantees**:
- Pacing is driven by capture timestamps through `internal/clock`. In tests with the fake clock, delivery order and spacing match exactly.
- Packets are never reordered. With `--speed max`, the order in the file is kept.
- Bounded memory: streaming read, with a bounded send queue that applies back-pressure rather than buffering without limit.
