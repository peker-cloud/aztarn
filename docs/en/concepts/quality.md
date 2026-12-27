---
title: Quality sources and standard metrics
section: 2
status: complete
---

# Quality sources and standard metrics

Aztarn measures the media of a call from two sides, and keeps them apart:

- **What the network carried**: each node counts the RTP packets that pass by it. This needs nothing from the telephones.
- **What the ends reported**: telephones and servers can send RTCP reports with what they received. Aztarn reads them and does not correct them.

They answer different questions. A node between the ends cannot know what was lost after it; a receiver cannot tell where. A dash (–), "not reported" or "not estimated" means that there is no value. It is never written as 0.

Encrypted media (SRTP) is measured as well, because its headers are not encrypted. Encrypted RTCP (SRTCP) cannot be read, and the call detail says so.

## Measurements of each stream

| Measurement | How it is obtained | Precision |
|---|---|---|
| Packets | Counted by the node, by SSRC | Exact, except for what the node itself dropped |
| Loss | Missing sequence numbers, over those expected (RFC 3550) | Exact at that point. A packet that arrives late is not lost |
| Most lost in a row | The longest run of missing packets | Exact |
| Jitter | Interarrival jitter of RFC 3550, section 6.4.1 | Its mean is that of the values every five seconds or more; the maximum is the largest of these |
| Longest gap | The longest time without a packet | Exact |

What came before the answer (early media) is told apart with a precision of about one second, because nodes send their counters once per second. Thresholds look only at what came after the answer.

## Reports of the ends

| Value | Where it comes from |
|---|---|
| Packets sent | Sender report of the sender |
| Loss and jitter | Receiver reports, one block for each source |
| Round trip | The times that come back in the reports (LSR and DLSR of RFC 3550), or RTCP-XR |
| MOS | RTCP-XR, VoIP metrics block (RFC 3611), when the receiver sends it |

A report that is out of range, or about a source that nobody saw, is not used.

## MOS

MOS goes from 1 to 5 and says how a conversation sounds. When the receiver reports one, Aztarn shows it as reported. Otherwise it **estimates** one with the E-model (ITU-T G.107, 06/2015) from the codec, the loss and the delay, and says that it is an estimate.

| Codec | Has an estimate |
|---|---|
| G.711 (PCMU, PCMA), G.729, G.723.1, GSM-EFR | Yes, with the values of ITU-T G.113, table I.4 |
| G.722, Opus, AMR-WB and other wideband codecs | No. They belong to another scale |
| A codec that Aztarn does not know | No |

Read an estimate with its limits in mind:

- The best value of the scale is 4.4 with G.711 and 4.1 with G.729.
- **Delay**: with reports of both ends it is measured. With those of one end it covers only that part, and without reports the delay of the network is taken as 0. The page says which one it is. Packet time and 40 ms for the jitter buffer are added.
- It supposes that losses are spread out. Several packets lost in a row sound worse than the estimate says.
- It does not know about echo, volume, noise or the telephones.
- G.711 supposes that the telephone conceals losses, which nearly all do.

Each side heard something different, so there are two values: what the callee heard and what the caller heard. The list and the search have the lower one.

## Over time

While a call lasts, each stream keeps its packets, losses and jitter in steps of five seconds. In long calls the steps grow, so there are never more than 240. See [the media path of a call](../user-guide/call-detail.md#media-path).

All series together have a limit of memory (`analysis.series_max_bytes`). Over it, new streams have no series, and the call detail says that they were not kept. Everything else is measured as always.

## Metrics of the session

| Metric | It is |
|---|---|
| SRD (setup time) | From the INVITE to the first response other than 100 (RFC 6076, section 4.3.1) |
| Ring time | From the INVITE to the first 18x response |
| Time to answer | From the INVITE to the 200 |
| SDD | From the BYE to its answer |
| Duration | From the answer to the end |

They are absent when a message of theirs was not observed.

## Metrics of many calls

[Quality over time](../user-guide/quality.md) computes these for each trunk, destination and node. An **attempt** is a call whose start was observed. It counts once, although the server asked for authentication and the INVITE was repeated, or several nodes saw it. A call that the collector had to leave before its result was known is not one.

| Metric | It is | Comes from |
|---|---|---|
| ASR | Answered / attempts | ITU-T E.411 |
| NER | (Answered + ended by the called side + unanswered after it rang) / attempts | ITU-T E.425. The SIP codes are the choice of Aztarn: E.425 names none |
| SER | Answered / (attempts − redirected) | RFC 6076, section 4.6 |
| SEER | (Answered + ended by the called side) / (attempts − redirected) | RFC 6076, section 4.7 |
| Ineffective attempts | Those that something on the way did not carry / attempts | RFC 6076, section 4.8 |
| ACD | Mean duration of the answered calls | ITU-T E.411 |
| Setup time, 95th percentile | 95 of each 100 answered calls had a shorter SRD | RFC 6076, section 4.3.1 |
| One-way media, no media | Share of the answered calls whose media could be observed | [Findings](analysis.md) say how it is known |
| Packet loss | Packets lost / packets expected, of all the calls | RFC 3550 |
| Jitter, 95th percentile; MOS, median | Over the calls that have one | The direction with more jitter, or with the lower MOS |

How each final answer counts:

| Final answer | In words | NER | SER | SEER | Ineffective |
|---|---|---|---|---|---|
| 2xx | Answered | yes | yes | yes | no |
| 480, 486, 600, 603 | Ended by the called side: unavailable, busy or declined | yes | no | yes | no |
| 487, 408 or none, after 180 or 183 | It rang and nobody answered, or the caller gave up | yes | no | no | only 408 |
| 487 or none, before 180 or 183 | The caller gave up before it rang | no | no | no | no |
| 408 before 180 or 183, and 500, 503, 504 | The network or a server did not carry it | no | no | no | yes |
| 3xx | Redirected | no | not counted | not counted | no |
| Any other from 400 to 699 | | no | no | no | no |

Percentiles come from distributions with steps of up to a fifth of the value, so they are close and not exact.

## Related pages

- [Analysis rules, profiles and findings](analysis.md): what is said about these measurements.
- [Clocks and ordering](clocks-and-ordering.md): why times of several nodes can be compared.
