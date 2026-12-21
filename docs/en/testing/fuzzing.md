---
title: Fuzzing
section: 11
status: complete
---

# Fuzzing

Every parser that reads network input has a Go fuzz target: pcap and pcapng, Ethernet, IP and fragments, UDP and TCP, HEP, and each protocol parser that features add. `make check` (sub-check `parsers-fuzzed`) fails when a parser has no fuzz target.

```bash
make fuzz
make fuzz FUZZ=HEP FUZZTIME=10m
```

- `FUZZ` is a regular expression that selects targets; the default runs all of them.
- `FUZZTIME` is the time per target; the default is `60s`.
- Before running, the seed corpus of each target is filled from the golden captures, so fuzzing starts from real traffic.

When a target finds an input that makes the parser panic, hang or break an invariant, Go writes it to `testdata/fuzz/<FuzzName>/` and `make fuzz` exits with code 1. That file then runs as a regular test case in `make test-unit`. Fix the parser, keep the file, and commit both.
