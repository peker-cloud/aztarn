---
title: Anonymizing captures
section: 11
status: complete
---

# Anonymizing captures

`aztarn anonymize` turns a field capture into one that can be shared or added to the golden corpus. It replaces every identifier with a stand-in from the documentation ranges, keeps the capture valid for every tool, and checks its own output.

```bash
aztarn anonymize --mapping ~/aztarn-mappings/case-17.yaml field.pcapng testdata/golden/case-17/capture.pcapng
```

## What it replaces

Discovery reads the whole capture first, then a second pass rewrites it:

- IPv4 and IPv6 addresses, in headers, SIP, SDP, RTCP and HEP, as text and in encoded forms;
- host and domain names, user parts, display names and telephone numbers;
- Call-IDs, tags, branches, digest parameters and other tokens;
- `User-Agent`, `Server` and similar strings with `--scrub-agents`;
- extra values listed one per line in the file given with `--identifiers`.

Stand-ins are assigned in order of first appearance and are one-to-one per kind: IPv4 addresses from 192.0.2.0/24, 198.51.100.0/24 and 203.0.113.0/24, IPv6 from 2001:db8::/32, names under example.com, example.org and example.net, numbers in the fictitious 555 range. Content-Length, IP, UDP and TCP lengths and checksums, TCP sequence and acknowledgment numbers and IP fragments are rebuilt.

## Options

| Flag | Default | Meaning |
|---|---|---|
| `--rtp-payload` | `zero` | `zero` keeps RTP packets with a zeroed payload; `drop` removes them; `keep` leaves the audio and prints a warning |
| `--time-shift` | `epoch` | `epoch` moves the first packet to 2000-01-01T00:00:00Z; `none` keeps the original times |
| `--scrub-agents` | `false` | Replace product strings |
| `--mapping` | — | Write the mapping from original to stand-in values. Refused inside a git working tree |
| `--mapping-in` | — | Reuse an earlier mapping, so related captures get the same stand-ins |
| `--identifiers` | — | File with extra values to replace |
| `--verify` | `true` | Search the output for every original value and delete it if one is found |
| `--max-ipv4` | `762` | Maximum distinct IPv4 addresses; can only be lowered |
| `--report` | — | Write a YAML summary of the run |

The output starts with the section comment `anonymized by aztarn <version>; options=…`.

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Written and verified |
| `1` | Usage error |
| `2` | The input is not a pcap or pcapng capture |
| `3` | More distinct IPv4 addresses than the pool holds |
| `4` | Original values survive in the output; the output was deleted |
| `5` | The mapping path is inside a git working tree |

Keep mapping files outside every repository: they link the stand-ins back to real values.
