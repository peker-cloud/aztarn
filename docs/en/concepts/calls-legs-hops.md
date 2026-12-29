---
title: Calls, legs and hops
section: 2
status: complete
---

# Calls, legs and hops

A telephone call that goes through a PBX is seldom one call for SIP. This page has the words that Aztarn uses for its parts.

## The parts

| Word | What it is |
|---|---|
| **Hop** | One message seen by one node: an INVITE, a `200 OK`, a BYE. When two nodes see the same message, they are two observations of it |
| **Call**, or **leg** | Everything with the same Call-ID: its messages, its media and its measurements. The list of the search has one row for each |
| **Whole call** | The legs that belong together: what the person who called would name "my call" |

Equipment that only passes messages on, such as a SIP proxy, keeps the Call-ID. The call is still one leg, seen at several points. Equipment that ends one call and starts another, such as a PBX or an SBC, uses another Call-ID on the other side. This is a **B2BUA**, and it makes legs.

```text
 caller            PBX              agent
   |   leg 1        |                |
   |--------------->|   leg 2        |
   |                |--------------->|  486 Busy Here
   |                |
   |                |   leg 3              carrier
   |                |------------------------>|
```

These three legs have three Call-IDs. Aztarn stores three calls and links them, so that you can open any of them and see the others.

## Links between legs

A link says that two legs are part of the same whole call. It always says how this is known:

- **Deterministic**: an identifier in the messages, or the platform itself, says so.
- **Probable, 82%**: nothing names the other leg, and what was observed of both is alike: their audio, or their numbers and times. The percentage says how much, and the link is never shown without it.

Two legs can be linked through a third one: when leg 1 is linked with leg 2, and leg 2 with leg 3, the three are one whole call.

When a call has no links, its page says what each method observed, or why it could not be evaluated. "No link was found" and "nobody could compare" are different answers.

## Where it is observed

- A **capture point** is a network interface of a node where the agent captures.
- An **observation point** is a place in the path of one stream where it was measured. A call through two nodes has two observation points, so what happens between them can be told.

The messages of one leg are in the order in which things happened: an answer never comes before its request. Between legs there is no such rule, so their order is that of the [corrected time](clocks-and-ordering.md).

## What you may see

A person or a token can be limited to some tenants, trunks or nodes. Then the legs outside those limits are a number, "2 more legs, outside what you can see", without anything else about them.

## See also

- [Call detail](../user-guide/call-detail.md#the-legs-of-a-call): the legs on the screen
- [Correlation](correlation.md): how each method links legs
- [Glossary](../glossary/index.md)
