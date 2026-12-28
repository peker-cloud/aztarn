---
title: Linked legs
section: 6
status: complete
---

# Linked legs

A call that passes through a PBX is several calls for the network, its [legs](../concepts/calls-legs-hops.md). Aztarn links them, and says how it knows. This guide is about the links that are only probable: how to read them, and how to say whether they are right.

## Find a whole call

- In the live panel and in the results of a search, a call with linked legs has a mark such as *3 legs*. Select it to open the whole call.
- `group:` in the [search](search.md#the-legs-of-a-whole-call) finds every leg of a call, and can be combined with other conditions.
- The page of a call has [its legs](call-detail.md#the-legs-of-a-call), and leads to the whole call.

## Read the confidence

| It says | It means |
|---|---|
| Deterministic | An identifier joins the legs: a header, a transfer, a platform or another program |
| Probable, 97 %, by media | 97 % of the payloads that could be compared are equal, and no other leg was as close |
| Probable, 82 %, by similarity | The score of their numbers and times is 82, and the next candidate had at least 10 points less |

The percentage tells how strong the evidence is. **It is not the probability that the link is right**, and those of two methods cannot be compared. Under the link is what it is based on: open it before you rely on a probable link.

## Review links

**Linked legs**, in the list of screens, has the probable links that nobody reviewed, the newest first. Choose above the time, the state, the method, and the confidence under which to list them. The lowest ones are the best to begin with.

![A probable link with its two legs, what it is based on, and the buttons to confirm or reject it](../images/linked-legs.png)

Each link has both legs side by side, what it is based on, and **Both legs in one flow**. To decide, look at whether:

- the second leg begins and ends when the first one does,
- the numbers are the same, or one that the PBX uses in its place,
- the messages of one follow those of the other in the flow.

Then select **Confirm** or **Reject**, with a note if you like:

- **Confirmed**: the link stays, with your name and the time.
- **Rejected**: the link joins the legs no more, for everybody. It stays in the list, and neither media nor similarity links these two legs again.
- **Undo the review** returns the link to how it was found.

The last person who reviews counts. Each review is in the [audit log](../security/audit-log.md). It needs the permission `correlation.manage`; whoever can view both legs can read the reviews. Both calls have to have ended.

A deterministic link can be rejected too. If a header joins calls that do not belong together, change the [settings](../administration/correlation-settings.md) instead: that corrects all of them.

## Similarity

Similarity is for equipment that keeps no identifier and converts or encrypts the audio, where no other method reaches. An administrator turns it on in the [settings](../administration/correlation-settings.md).

1. Turn it on, and let it work for some days.
2. Review its links: confirm and reject. Reviewing only the wrong ones is not enough.
3. Recalibrate.

### Recalibrate

**Weights of the similarity**, from the settings, proposes values from your reviews. It needs at least 50 confirmed and 50 rejected links.

Select **Propose values**. The page has, for the values in use and for the proposed ones:

- **Precision**: of the links that they would make, how many people confirmed.
- **Found**: of the confirmed links, how many they would make.

Seven of ten reviewed links serve to propose, and the other three to measure, so the figures are not of the same links that the proposal comes from. A wrong link counts as much as four right ones that are missing.

Nothing changes until you select **Apply the proposal**. It is for the next calls; the links that exist stay. **Initial and earlier values** returns to the last ten, or to those of a new installation.

Only the weights and the score are proposed. The margin is not: change it by hand if links are missing because two candidates are close to each other.

The reviewed links are those that the values in use made. A pair that they left out was never in the list, so the proposal cannot learn from it, and *found* does not count it.

## With the API

`GET /correlation/links` lists the links, `PUT /calls/{uuid}/links/{other}/review` reviews one, and `POST /correlation/recalibration` proposes values. See the [API reference](../reference/api.md).

## See also

- [Correlation methods](../concepts/correlation.md): what each one needs, and what it cannot join
- [Correlation settings](../administration/correlation-settings.md)
