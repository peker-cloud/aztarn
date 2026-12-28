---
title: Correlation methods
section: 2
status: complete
---

# Correlation methods

Equipment that ends one call and starts another, such as a PBX, splits a call into [legs](calls-legs-hops.md) with different Call-IDs. Correlation finds which legs belong together. It works by itself on a new installation, while the calls are in progress, and it never changes a stored call: a link is kept on its own.

There are six methods. Each link says which one found it and what it is based on.

| Method | Certainty | At first | Needs | Cannot join |
|---|---|---|---|---|
| Header | Deterministic | On, for `X-CID` and `Session-ID` | The same value in the INVITE of both legs, or the Call-ID of one in the header of the other | Equipment that drops the header or never adds it |
| Replaces | Deterministic | On | An INVITE with `Replaces`, and the dialog that it names | Blind transfers |
| Platform | Deterministic | On when one is configured | An Asterisk that says the Call-ID of its channels | Channels from before the connection |
| External | Deterministic | On when a token sends pairs | A program that knows both Call-IDs | Calls that Aztarn did not observe |
| Media | Probable | On | Media of both legs through one host, with the same codec and without encryption | Transcoding, SRTP, direct media, only silence |
| Similarity | Probable | Off | 60 percent of its signals | Two calls that resemble each other equally |

**The first advice** is to have the PBX write an identifier of the call that it receives in the call that it makes. Then nothing has to be estimated. See [how to do it](../administration/correlation-settings.md#have-the-pbx-carry-an-identifier).

## Deterministic methods

### Header

```mermaid
sequenceDiagram
  participant A as Caller
  participant P as PBX
  participant B as Agent
  A->>P: INVITE, Call-ID first@example.com
  P->>B: INVITE, Call-ID second@example.com, X-CID: first@example.com
  Note over A,B: The header names the first leg: one whole call
```

Two legs are linked when both have the same value, or when the value in one is the Call-ID of the other. Upper and lower case are different, and the spaces around the value do not count. `Session-ID` has two identifiers, as RFC 7989 says, and one of them in common is enough.

Some equipment puts the same value in every call. A value that more legs have than a call can have, or that comes back after its calls ended, is **set aside**: it links nothing, and what it linked is withdrawn. The [settings](../administration/correlation-settings.md#header-values-that-are-not-used) list these values.

### Replaces

In an attended transfer, the new INVITE names the dialog that it replaces. That joins the new call with the earlier one, and the link is marked as a transfer.

### Platform and external

A platform knows which channels it joined. Aztarn can [ask an Asterisk](../integrations/correlation-sources.md#asterisk), with an account that can only read, or [receive pairs](../integrations/correlation-sources.md#send-pairs) of Call-IDs from any other program.

## Media

A PBX that sends the audio on without converting it sends the same payloads. The agent computes a hash of the first ones of each stream, and the collector looks for equal hashes that enter a host in one leg and leave it in another.

```mermaid
flowchart LR
  A[Caller] -- "leg 1: hashes 7 3 9 4" --> P[PBX]
  P -- "leg 2: hashes 7 3 9 4" --> B[Agent]
```

- **A call that waited in a queue** began long before its second leg. When a stream starts, the agent also looks for one second at the streams in progress on the other side of the host, and compares the audio of that moment.
- **Silence** says nothing, because all silence is equal. The comparison waits until there is audio.
- **The same recording** in several calls at once gives several candidates that are equally close. Then no link is made.
- The link is *probable*, with the share of the payloads that are equal. No payload is stored or sent, only its hashes: see [How the agent works](../overview/agent.md#the-bounded-payload-exception).

The hashes come from Aztarn agents. HEP sources do not send them.

## Similarity

It compares what two legs do: their numbers, when each one started, rang, was answered and ended, the ports of the host, and the silences. It is off until an administrator turns it on, because it is an estimate. Only legs that meet in one host are compared, those that were answered or ended within 3 seconds of each other.

| Signal | Weight at first |
|---|---|
| Numbers | 25 |
| End | 20 |
| Start | 15 |
| Answer | 15 |
| Ringing | 10 |
| Silences | 10 |
| Ports | 5 |

Each signal gives 0 to 1, and the **score** is their mean with these weights. A signal that was not observed does not count, and with less than 60 percent of the weight there is no score. A link needs a score of 75 %, and 10 points over the next candidate. Two people who call the same number at the same moment resemble each other: then there is no link.

**The score is not a probability.** A score of 80 % does not mean that 80 of 100 such links are right. [How to read it](../user-guide/correlation.md#read-the-confidence) explains more.

### How precise it is

Measured with the initial values on 10,000 generated pairs of legs, through one PBX that keeps no identifier: 83 % of the pairs were linked, and 1 of 8,337 links joined two different calls. The set has waits in a queue, menus, numbers that the PBX changes, simultaneous calls to one number, and messages that were lost.

**The set is synthetic.** Your traffic can give other figures. Review the links that it makes, and [recalibrate](../user-guide/correlation.md#recalibrate) with them.

A link that was found while the calls went on can be withdrawn when what is observed later makes it doubtful, for example when another leg resembles it as much. The page of the call keeps it, with the reason.

## When two legs are compared

- A leg is compared while it is in progress and up to 5 minutes after it closed (`correlation.window`). Pairs from another program reach calls of the last 24 hours.
- A link appears within 5 seconds of its evidence.
- Two legs can be linked through a third one. When part of that path is only probable, the leg is shown as probable, with the lowest confidence of the path.

## When there is no link

The page of a call says, for each method, whether it compared the call without a link or could not evaluate it:

| Reason | What it means |
|---|---|
| the method is off | It is turned off, or there is no source for it |
| several candidates resemble it equally | None was better than the next one by the margin |
| many calls have the same value | The value of the header was set aside |
| the codec changes between the legs | The PBX converts the audio, so its payloads are different |
| the media is encrypted | SRTP: the payloads cannot be compared |
| no media was observed | The media did not pass through a node with an agent |
| no node observed the media of two legs through one host | The media of only one side was observed |
| all the media observed was silence | There was no audio to compare |
| too few signals were observed | Less than 60 percent of the weight of the similarity |
| the clock of a node has no known correction | The times of the legs cannot be compared |
| the source was not connected | The platform did not answer during the call |
| a limit was reached | More candidates than can be compared |
| the collector had too much work at that moment | Receiving and storing calls come first |

## See also

- [Review linked legs](../user-guide/correlation.md)
- [Correlation settings](../administration/correlation-settings.md)
- [Platforms and pairs](../integrations/correlation-sources.md)
