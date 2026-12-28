---
title: Correlation settings
section: 7
status: complete
---

# Correlation settings

[Correlation](../concepts/correlation.md) finds the legs of a call that passed through a PBX. It works without any setting. This page is about what makes it more certain, and about the values that you can change.

Open **Linked legs** and then **Correlation settings**. It needs a token with `correlation.manage`. A change is for the next calls, without a restart, and is in the [audit log](../security/audit-log.md).

![The methods with what each one needs, and the headers that identify a call](../images/correlation-settings.png)

## Have the PBX carry an identifier

This is worth more than any other setting. When the call that the PBX makes has an identifier of the call that it received, the link is certain, also with encrypted or converted audio.

Aztarn looks at two headers without being told:

- `X-CID`, with the Call-ID of the incoming call, or any text that both legs have.
- `Session-ID` of RFC 7989, which some equipment has as an option.

In Asterisk with `chan_pjsip`, a handler adds the header to the outgoing leg:

```ini
[add-cid]
exten => s,1,Set(PJSIP_HEADER(add,X-CID)=${ARG1})
 same => n,Return()

[from-carrier]
exten => _X.,1,Set(CID=${CHANNEL(pjsip,call-id)})
 same => n,Dial(PJSIP/${EXTEN},30,b(add-cid^s^1(${CID})))
```

The incoming leg needs no header: its Call-ID is what the other one names. If a proxy in front of the PBX already adds `X-CID`, copy that value instead, so that every leg has the same one.

If you cannot change the dialplan, use a [platform](../integrations/correlation-sources.md#asterisk): Asterisk then says itself which calls it joined.

## Headers that identify a call

If your equipment already uses another header, add it, one for each line:

```text
X-CID
Session-ID compare=session_id
X-Call-Track ignore=carrier-a,carrier-b
```

- `compare=session_id` compares as RFC 7989 says. Without it, the text has to be equal.
- `ignore=` leaves out the calls that come from these [trunks](trunks.md), for a carrier that puts something else in the header.

### Header values that are not used

A value that calls without a relation have identifies none of them. It is set aside, the links that it made are withdrawn, and the page lists it with the reason. The collector records AZ-1613 with the name of the header, never its value. A value is forgotten 24 hours after it was last seen.

If a header is always in this list, take it out or leave out its trunk.

## Methods

Each method can be turned off. The table says what each one needs and what it cannot join. **Similarity** is off at first: it is an estimate, and its links should be [reviewed](../user-guide/correlation.md#review-links).

| Value | At first | What it does |
|---|---|---|
| Equal payloads | 8 | Fewer equal payloads link nothing by media |
| Equal media | 60 % | Of the payloads that both legs could share |
| Margin of the media | 10 | Points over the next candidate |
| Score of the similarity | 75 % | A lower score links nothing |
| Margin of the similarity | 10 | Points over the next candidate |

Empty a field to return to its first value. The weights of the similarity have a page of their own, where they can be [recalibrated](../user-guide/correlation.md#recalibrate).

## Hosts with several addresses

Media and similarity need to know that a call enters and leaves the same host. The addresses of a node with an agent are known. For a PBX that no agent runs on, with an address for each side, write them:

```text
pbx-a: 192.0.2.10, 198.51.100.10
```

## What the page tells

- **Links found** since the start, by method, and the probable ones of the last 24 hours without a review.
- **Platforms**, with their state, the last data, and how many calls they named that were not found.
- **Memory** and the legs in it. The limit is `correlation.max_bytes`; when it is reached, the oldest are forgotten first, and the collector records AZ-1614. See [Capacity](../operations/capacity.md#leg-correlation).

## In the configuration file

These are in `collector.yaml`, not on the page:

| Key | Default | Meaning |
|---|---|---|
| `correlation.enabled` | `true` | With `false` nothing is compared. The links that are stored can still be seen |
| `correlation.window` | `5m` | How long after its close a leg is compared |
| `correlation.max_bytes` | `64MiB` | Limit of memory |
| `correlation.pairs_max_age` | `24h` | How old the calls of a pair can be |
| `correlation.platforms` | none | The [platforms](../integrations/correlation-sources.md#asterisk) to ask |

The agent has its own: `rtp.fingerprint_packets` and `rtp.in_progress`, in the [agent configuration](../installation/agent-configuration.md).

## See also

- [SSO and tokens](sso-and-tokens.md): the permissions
- [Platforms and pairs](../integrations/correlation-sources.md)
