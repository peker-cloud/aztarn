---
title: Replay and synthetic traffic
section: 11
status: complete
---

# Replay and synthetic traffic

`aztarn replay` sends a capture, or generated traffic, to a destination at the pace of its timestamps. Tests, load tests and benchmarks use it.

```bash
aztarn replay --hep udp://192.0.2.40:9060 capture.pcapng
aztarn replay --hep tls://hep.example.net:9061 --tls-ca ca.pem --hep-rtp --speed 2 capture.pcapng
aztarn replay --iface veth0 --loop 10 --rate-scale 5 capture.pcapng
aztarn replay --hep udp://192.0.2.40:9060 --synth testdata/synth/profiles/typical.yaml --synth-calls 1000 --synth-cps 20 --stats
```

## Destinations

Exactly one is required:

- `--iface <name>` sends the original frames on a network interface (Linux, needs the capture capability; usually inside a network namespace).
- `--hep udp|tcp|tls://host:port` wraps SIP and RTCP, and RTP with `--hep-rtp`, in HEP v3, with `--hep-node-id`, `--hep-node-name`, `--hep-password` and `--tls-ca`, `--tls-cert`, `--tls-key`.
- `--agent host:port` sends through the agent protocol. It is available once the capture agent is built; until then it exits with code 6.

## Pacing

- `--speed` is a factor of capture time (`0.5`, `2`, `10`) or `max`.
- Packets are never reordered. A bounded queue between the reader and the destination holds the reader back when the destination is slower.
- `--loop N` repeats the input; each repetition rewrites Call-IDs, tags, branches, RTP ports and SSRCs so the calls stay distinct.
- `--rate-scale N` overlaps N shifted copies to multiply concurrency.
- `--start-at` sets the wall-clock time of the first packet for HEP and agent destinations.
- `--stats` prints packets, bytes and pacing lag (p50 and p99) as YAML at the end.

Exit codes: `0` sent, `1` usage, `2` input not parseable, `3` the destination did not accept the connection, `4` the destination rejected the data, `6` the destination is not available in this build.

## Synthetic traffic

`--synth` generates calls from a profile instead of reading a file. The same seed always gives the same traffic. The profile sets:

```yaml
seed: 20261221
call_mix:
  answer_ratio: 0.62
  final_responses: {404: 0.10, 480: 0.12, 486: 0.30, 487: 0.38, 503: 0.10}
duration: {mu: 4.0, sigma: 0.9, cap_s: 3600}
quality: {loss: 0.05, burst: 0.02, jitter: 0.05, one_way: 0.01, no_media: 0.005, missing_rtcp: 0.20}
topology: {nodes: 2, b2bua_legs: 2, forking_ratio: 0.03, clock_skews_us: {node-b: 40000}}
noise: {options_per_second: 2, registers_per_second: 1, register_challenge_ratio: 0.5, scanner_bursts: 2, scanner_burst_packets: 50}
```

The full example, with codecs, is `testdata/synth/profiles/typical.yaml`. Quality rates are fractions of answered calls. All addresses and names come from the documentation ranges.
