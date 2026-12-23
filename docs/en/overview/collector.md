---
title: How the collector works
section: 1
status: complete
---

# How the collector works

The collector receives signaling and measurements from agents and HEP sources, joins what every node saw of a call into one ordered ladder, and publishes it live. Calls in progress stay in memory; a call is written once, after it closes.

```mermaid
flowchart LR
  A[Agents, TLS] --> R[Router]
  H[HEP sources] --> R
  R --> S1[Shard]
  R --> S2[Shard]
  S1 --> L[Live events]
  S1 --> C[Closer]
  S2 --> L
  S2 --> C
  C --> Q[Write queue]
  Q --> ST[Storage]
```

Closed calls go to PostgreSQL, or to local files in [standalone mode](../installation/standalone.md). While the storage does not answer, they wait in the write queue and live events continue. How long they are kept is described in [Retention and archive](../administration/retention.md).

## Assembly

Every message is routed by its Call-ID to one of `assembly.shards` shards. A shard is one goroutine that owns its calls, so the messages of a call are always processed by the same shard and no locks are needed. RTCP reports without a Call-ID find their call through the media addresses announced in SDP.

A call starts with its INVITE. A message of an unknown call that is not an initial INVITE starts a *partial* call: the collector was started, or the node was added, in the middle of it. A call closes with one of these reasons:

| Situation | Closes after |
|---|---|
| BYE, CANCEL or a final error response | `timeouts.close_grace` (32 s), so retransmissions still join it |
| Session timer negotiated and not refreshed | Session-Expires plus `timeouts.session_timer_extra` |
| Answered, and neither signaling nor media arrive | `timeouts.no_media` (5 min) |
| INVITE without a final response | `timeouts.unanswered` (3 min) after its last message |
| Any call | `timeouts.max_duration` (24 h) |

A message that arrives up to `assembly.late_window` (5 min) after the close is stored as an addition to that call; the stored call is never rewritten.

## Deduplication

The same message is often seen by two nodes: by the proxy that sends it and by the PBX that receives it. Two observations are one hop when the Call-ID, CSeq, method or status, top Via branch, To tag and body are equal, the nodes differ, and their corrected times are at most `assembly.dedup_window` (2 s) apart. The hop keeps every observation, with its node and its time.

| Seen | Result |
|---|---|
| INVITE, branch `z9hG4bK-1`, on `edge-1` and 2 ms later on `pbx-1` | One hop with two observations |
| The same INVITE again on `edge-1`, 500 ms later | A new hop marked as a retransmission |
| The INVITE the proxy forwards, branch `z9hG4bK-2` | A new hop: another part of the path |

## Clock correction

Each node stamps messages with its own clock. The collector shows times on its own clock: corrected time = capture time − node offset.

- **Agents: measured.** The agent measures its offset to the collector over its connection. Between two measurements the collector interpolates, so a drifting clock is followed.
- **HEP nodes: estimated.** HEP has no clock exchange. When a HEP node and an agent see the same messages, the collector estimates the offset from the shortest transit in each direction. The estimate carries a confidence from 0 to 1 and applies from `clock.min_confidence` (0.3) on.
- **No offset.** Without messages in common with an agent, times are shown as captured and marked as not corrected.

For example, `pbx-1` runs 40 ms ahead. It stamps an INVITE at 10:00:00.042 that `edge-1` sent at 10:00:00.000. With its offset of +40 ms the corrected time is 10:00:00.002: 2 ms of transit.

The captured time is never changed: a call shows both, and the correction applied. An offset or a step above `clock.offset_threshold` or `clock.step_threshold` (50 ms) is recorded as an event (AZ-1170, AZ-1171).

## Ordering

Time alone cannot order messages from several clocks. The collector orders a call by what SIP implies, and uses corrected times only between messages that are otherwise unrelated:

1. a request comes before its responses;
2. an INVITE comes before its CANCEL;
3. a 200 OK comes before its ACK;
4. the answer that establishes a dialog comes before later requests of that dialog;
5. messages captured by one node keep that node's order.

So a 180 Ringing never appears above its INVITE, whatever the clocks say. If these rules contradict each other, which needs corrupted input, the call is marked with an order conflict and the conflict is counted.

## Live events

Subscribers receive `call_started` and `call_closed` at once, and changes of a call at most once per second. Each subscriber has a bounded ring of `live.ring` events; one that reads too slowly loses the oldest events and receives a `gap` event with the number lost, and never slows the shards.

## Closed calls and aggregates

When a call closes, the collector builds a summary and a compressed detail with every hop, observation, flow snapshot and RTCP report. The records wait in a write queue bounded by `writeq.max_bytes`. A failed write is retried; every record has an identifier, so a retry never stores it twice.

SIP outside calls (OPTIONS, REGISTER and others) is counted per minute, node, source address and method. Calls are counted the same way by outcome.

## Under load

Every table has a bound; see [Collector limits](../operations/collector-limits.md). At `limits.active_calls`, a new call evicts the oldest call without a response, then the oldest call that is not established. Established calls stay. Agents wait when a shard is busy and keep their batches, while HEP over UDP, which cannot wait, drops and counts.
