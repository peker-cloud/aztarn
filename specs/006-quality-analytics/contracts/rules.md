# Contract: Analysis Rules and Profiles

IDs are stable. A change of what a rule measures raises its version. Sources of the values: [research R-14](../research.md). Severity and threshold by profile. "Covered" is defined in [research R-04](../research.md).

| Rule | Needs to have observed | Conservative | Standard | Strict |
|---|---|---|---|---|
| `media.one-way` | Answered; RTP in one direction; the pair of addresses covered by RTP or SIP | Warning, 10 s | Warning, 10 s | Warning, 5 s |
| `media.none` | Answered; the pair of addresses covered by RTP before | Warning, 10 s | Warning, 10 s | Warning, 5 s |
| `media.loss` | 250 packets, or a report | Info, 3 % | Warning, 3 % | Warning, 1 % |
| `media.jitter` | 250 packets, or a report | Info, 30 ms | Notice, 30 ms | Warning, 20 ms |
| `media.mos` | Reported, or a codec with reference | Info, 3.6 | Warning, 3.6 | Warning, 4.0 |
| `media.early-missing` | 180 or 183 with SDP; address covered; trunk that expects it | Info | Notice | Notice |
| `sdp.address-mismatch` | SDP and one packet; the source was announced in no description of the call | Info | Notice | Notice |
| `sdp.negotiation-failure` | Offer | Notice | Notice | Warning |
| `sip.ack-timeout` | Start of the call and both directions of SIP | Warning, 3 repeats | Warning, 3 | Warning, 2 |
| `sip.retransmissions` | – | Info, 4 of one message | Notice, 3 | Notice, 2 |
| `sip.auth-loop` | – | Info, 4 challenges | Notice, 3 | Warning, 3 |
| `session.srd` | Start of the call | Info, 8 s | Notice, 8 s | Warning, 5 s |
| `clock.offset-applied` | Correction | Info, 50 ms | Info, 50 ms | Info, 50 ms |

`media.early-missing` does nothing until a trunk says `early_media_expected`; until then its outcome is `not_evaluated: disabled`.

"Custom" is not a fourth set of values: it is any profile cloned from these three.

Under Conservative, only rules with strong evidence are above Info; the others stay at Info (constitution XIV, decision D21).

## Parameters

| Rule | Parameter | Range |
|---|---|---|
| `media.one-way`, `media.none` | `min_duration` | 1 s – 10 min |
| | `min_duration_vad` (30 s) | 1 s – 10 min |
| `media.loss` | `max_loss_pct`; `source`: `network`, `endpoint`, `either` (`either`); `min_packets` (250) | 0.01 – 100; 1 – 100,000 |
| `media.jitter` | `max_jitter_ms`; `source`; `min_packets` | 1 – 1,000 |
| `media.mos` | `min_mos`; `source` | 1 – 5 |
| `media.early-missing` | `min_duration` (2 s) | 0.5 – 60 s |
| `sdp.address-mismatch` | `contact` (false): look also at Contact | |
| `sip.ack-timeout`, `sip.retransmissions`, `sip.auth-loop` | `min_count` | 1 – 100 |
| `session.srd` | `max_srd` | 0.1 – 120 s |
| `clock.offset-applied` | `max_offset_ms` | 1 – 60,000 |

Durations are written in seconds.

Every rule has `enabled` and `severity`: `info`, `notice`, `warning`, `critical`.

## Thresholds of the views

| Metric | First | Second |
|---|---|---|
| `ner` | under 90 % | under 80 % |
| `one_way`, `no_media` | over 1 % | over 3 % |
| `srd_p95` | over 8 s | over 11 s |
| `loss` | over 3 % | over 5 % |
| `jitter_p95` | over 30 ms | over 50 ms |
| `mos_p50` | under 3.6 | under 3.1 |
| `asr`, `ser`, `seer`, `acd`, `ineffective`, `attempts` | none | none |

For `asr`, `ser`, `seer` and `acd` a threshold means under it; for `ineffective` and `attempts`, over it. The second is never nearer than the first.

"First" and "second" are shown as Warning and Critical once they were set or confirmed.

## Order in which values win

Rule default < profile < whole installation < node < incoming trunk < outgoing trunk, for each parameter. The node is the one of the measurement; for signaling, the one that observed the call first.

## Interface for later features

014 registers rules over traffic outside calls in the same catalog, with the same configuration, severities and suppressions. 009 reads findings and quality rows. Neither changes this contract.
