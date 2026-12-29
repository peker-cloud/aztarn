---
title: Call detail and call flow
section: 6
status: complete
---

# Call detail and call flow

Open a call from the list of the [search](screens.md#search), with a click or with `Enter`. The page shows what the nodes observed of it: a summary, the messages, the media and the clock corrections. A dash (–) always means **not observed or not measured**, never zero.

## Summary

- **State** is in progress or ended. **How it ended** says why the collector took the call for ended: a BYE, a final status, or a time without messages or media.
- **Ended by** is who released the call. Beside it are the final status, the `Reason` header and the Q.850 cause, when a message had them.
- **First sender** and **Last receiver** are the two ends of the path that the nodes saw. They are not always the telephones.

**Copy link** copies the address of the page. Whoever opens it needs to be allowed to see the call. **Who opened it** is for those who may read the [audit](../security/audit-log.md).

## The ladder

Time goes down. Each vertical line is an address, under the name of the first node that saw it. Each arrow is a message, from the address that sent it to the one that received it. An answer has the method that it answers: `200 (INVITE)`.

![The summary and the messages of a call that three nodes saw](../images/call-detail.png)

The order is the one in which things happened: an answer never comes before its request, even when the clocks of the nodes differ.

| You see | It means |
|---|---|
| `×2` beside the time | Two nodes saw the same message. Open it to see each one, with its own time |
| A dashed arrow, *Retransmission* | The same message was sent again |
| A red arrow | An answer with an error code of SIP, from 400 to 699. This includes the ones of a normal call, such as `401`, which asks for a password |
| *Late* | The message reached the collector after others that came later |
| `+4 ms` | The time was corrected by that much, because the clock of the node differs. Point at it to see the node |
| `+4 ms, estimated (66%)` | The same, but nobody measured the difference: it was estimated from messages that two nodes saw, with that confidence |

A notice above the ladder says when the start of the call was not observed, when messages were beyond the limits of a call, and when the corrected times contradict the order of SIP.

### Read a message

Select a message to read it as it was captured. The text is loaded at that moment, and this leaves a reading in the [access record](../security/audit-log.md): one for each time that you open the call, however many messages you select. Opening the call, or a link to one of its messages, leaves none.

![A message as it was captured, beside the ladder](../images/call-detail-raw.png)

- Characters that cannot be seen, and bytes that are not text, are written out, such as `\xff`. **Exact bytes** shows every byte.
- **Copy** copies the message. With bytes that are not text, it copies what you see.
- Long messages are shown in part; a button shows the rest.

You need the permission `calls.view_raw`. Without it you see the ladder and the measurements, and a notice.

**Media keys**: the messages of an encrypted call can have the key of its audio (`a=crypto`, `a=key-mgmt` and `k=` in the SDP). Without the permission `audio.listen` it is shown as `[hidden]`, with a notice, in every screen and in the API. Deep search does not search in keys for anybody. What is stored does not change.

### Keys

| Key | What it does |
|---|---|
| `j` `k`, or the arrows down and up | Next and previous message |
| `Page Down`, `Page Up`, `Home`, `End` | Move further |
| Arrows right and left | Show and hide each node of a message that several saw |
| `Enter` | Read the message |
| `r` | Show and hide the captured text |
| `Esc` | Close the captured text; then, back to the list |

## The legs of a call

After the summary are the other [legs](../concepts/calls-legs-hops.md) of the same call, when there are any, in the order in which they started. The number of a leg opens it.

![The legs of a call, with how each link is known](../images/call-legs.png)

- **Link** says how the leg is known to be part of this call: *Deterministic*, or *Probable* with its score. Below it is the method and, when the link is not with the open call, with which leg it is.
- **How the links are known** has what each link is based on: the header and its value, how much of the audio is equal, or each signal that was compared.
- **What each method observed** tells, for each method, whether it linked the call, compared it without a link, or could not be evaluated, with the reason.
- Legs outside what you can see are only a number.

In a call in progress, a leg appears by itself when it is linked.

### The whole call

**Open the whole call** puts the messages of every leg in one ladder, and below it the media of each leg, one after another, so that you can see in which leg a loss appears.

![The messages of the four legs of a call in one ladder](../images/whole-call.png)

- The number beside the time of each message is that of its leg.
- Inside a leg the order is the one in which things happened. Between legs it is by corrected time. The page says how much the largest correction was.
- Mark the legs that you want and select **Show the marked legs** to see only those. The flow has up to 16 legs.
- Selecting a message shows its captured text, as in a call. It leaves one reading in the access record for each leg that you read.

To read the confidence of a link, and to confirm or reject it, see [Linked legs](correlation.md).

## Diagnostics

Then comes what the [analysis rules](../concepts/analysis.md) found when the call ended. Each finding has the value measured, the threshold and whether it is a default, when and where it was, and links to what it is based on: a message, a stream, or a time of the chart.

Below, in two lists that open with a click, are the rules whose condition was not met, and those that could not be evaluated, with the reason. This is how you know what a call without findings means.

![A finding of a call, and what was evaluated](../images/diagnostics.png)

**Evaluate again** looks at the call with another profile and shows the result beside the stored one, which does not change.

Below a finding you can [acknowledge it](findings.md#acknowledge-what-you-reviewed) or [suppress its rule for a time](findings.md#suppress-a-rule-for-a-time), if you have the permissions.

How much is shown depends on your level of assistance, in [Preferences](screens.md). With "Findings with suggestions" there are also possible causes and what to look at next.

## A call in progress

New messages and media counters appear by themselves, and the message that you selected stays selected. The page says when the call ends, and when its values are not current because the connection was lost. Following a call does not keep your session open.

## Media path

There is a row for each stream and each node that measured it, so you can compare the same stream at two points of the network. When the loss is 0% at one node and 5% at the next, the packets were lost between them.

![The media of a call and its clock corrections](../images/call-detail-media.png)

- **Direction** is from the caller or from the callee. Below it are the SSRC of the stream and, when the reports have it, the CNAME of its sender.
- **Addresses** are from where to where the packets went. The line **SDP** compares the address that was announced with the one observed. They differ behind a NAT.
- **Packets, loss, jitter** and **longest gap** are what the node measured. Below the loss is the most that was lost in a row.
- **MOS** is estimated, with the reason when it cannot be. [How it is estimated](../concepts/quality.md#mos) says what it does not know.
- The columns **RTCP** are what the two ends reported about the same stream: the loss, jitter, round trip and MOS that the receiver says it had and, below the loss, the packets that the sender says it sent. Not every device sends reports: then it says "not reported".

Below a value is its threshold. `▲` marks a value beyond it. A stream that only the reports tell of has a row without measurements.

Above the table is the MOS of what each side heard and, when a value crossed its threshold, the **first segment** where it was observed:

> From the caller, Loss: the first segment observed over the threshold is between edge-a and edge-b, with 4.8% (threshold 3%). The point before it measured 0%.

This compares measurements: what happened is between those two points, or before the first one, or after the last one when only the receiver reported it. When the order of the nodes along the path is not known, no segment is indicated and the reason is written.

### Over time

The chart has the packets per second, the loss and the jitter of each stream, in steps of five seconds or more. The first and the last step are seldom complete, so they show fewer packets per second. The marks at the top are the messages of the call. A dotted line is the threshold.

Move over it, or use the arrow keys, to read the values of a moment. A click, or `Enter`, goes to the nearest message. **As a table** has the same values.

![The packets, loss and jitter of a call over time](../images/call-detail-series.png)

## Clock corrections

The last table has what was added to the times of each node, and where that comes from: measured by the agent, estimated against another node, or not known. In the last case the times are as they were captured. [Clocks and ordering](../concepts/clocks-and-ordering.md) explains how this works.

## Compare two calls

In the list of the [search](screens.md#search), mark the box of two calls and select **Compare**. The page puts them side by side: first their values, such as codecs, times and how they ended, and then their messages.

![Two calls side by side](../images/compare.png)

Each message is beside its equivalent in the other call, with the time since the start of its own call. Below it is what differs: the first line, each header, and each line of the SDP. The order of the headers is not a difference.

| Sign | It means |
|---|---|
| `=` | Equal |
| `≠` | Different. In a header or a line of SDP, the part that differs is underlined |
| `−` | Only in the first call |
| `+` | Only in the second call |

Some values are never the same in two calls: the moments of the call, tags, branches, the Call-ID, sequence numbers, the answer to a request for a password, the session and the ports of the SDP, and others of that kind. They are left out. **Show also the values of each call** shows them.

- The time of each message is shown and not marked. The times to ringing and to the answer, and the duration, are compared with the other values.
- The first 500 messages of each call are compared. The page says when a call has more.
- Without the permission `calls.view_raw`, the values and the order of the messages are compared, but not headers nor SDP. The page says so.
- A comparison with captured text leaves two readings in the [access record](../security/audit-log.md), one for each call. Showing the values of each call, or swapping the sides, reads them again.

The address of the page can be shared: it has the internal IDs of the two calls, and no number.

## When only the summary is there

The messages and measurements of a call can be gone while its summary stays. The page says why:

- **Their retention ended.** See [retention](../administration/retention.md).
- **They are only in the archive.** An administrator can [bring them back](../administration/archive.md) with the command that the page shows.
- **They were too large** to be stored, or cannot be read.

A call that does not exist and one that you may not see have the same page.

## Without JavaScript

The messages are a table, in pages of 200, and each one opens on a page of its own. There, each message that you open is one reading in the access record.

## Not available yet

- Export to pcap, and audio: specification 010.
