---
title: Analysis rules
section: 7
status: complete
---

# Analysis rules

The screen **Rules** (`g` `r`) has every rule with the values in use and where each one comes from. Whoever can see calls can read it. Changing something needs the permission `rules.manage` on a token without a limit of nodes.

What the rules are and how to read their findings is in [Analysis rules, profiles and findings](../concepts/analysis.md).

You do not have to do anything here for the rules to work. Two things are worth it after some days: change the values that do not suit your network, and confirm the rest.

![The rules with their values and where they come from](../images/rules.png)

## Confirm the thresholds

**Confirm all thresholds** keeps the values as they are and marks them as chosen by you. From then on, what crosses them has the color of its severity. One rule can also be confirmed alone, on its page.

Confirmed values stay as they are when the profile changes or when a new version brings other defaults.

## Change a rule

Open the rule, write the values and save. A field without a value uses the one written below it. A decimal can have a point or a comma. A change is used by the calls that end from that moment on.

![The values of one rule](../images/rule.png)

**Return to default** removes everything that was set there.

If somebody else saved meanwhile, nothing is lost: the page shows what is saved now below each field, beside what you wrote. Saving again puts yours in its place.

## Values for a tenant, a node, a trunk or a profile

At the end of the page of a rule, **Applies to** opens the same rule for one tenant, one node, one trunk or a profile of your own. When there are several values, the one furthest to the right wins, for each value separately:

default → profile → whole installation → tenant → node → incoming trunk → outgoing trunk

For example, a node behind a satellite link can have 80 ms of jitter while the rest keeps 30 ms. In the list, the values of a node are below those of the rule.

## The rules and their defaults

| Rule | Conservative | Standard | Strict |
|---|---|---|---|
| One-way media (`media.one-way`) | Warning, 10 s | Warning, 10 s | Warning, 5 s |
| No media (`media.none`) | Warning, 10 s | Warning, 10 s | Warning, 5 s |
| Packet loss (`media.loss`) | Info, 3% | Warning, 3% | Warning, 1% |
| Jitter (`media.jitter`) | Info, 30 ms | Notice, 30 ms | Warning, 20 ms |
| MOS (`media.mos`) | Info, under 3.6 | Warning, under 3.6 | Warning, under 4.0 |
| Expected early media missing (`media.early-missing`) | Info | Notice | Notice |
| SDP / Contact address mismatch (`sdp.address-mismatch`) | Info | Notice | Notice |
| Codec negotiation failure (`sdp.negotiation-failure`) | Notice | Notice | Warning |
| ACK timeout pattern (`sip.ack-timeout`) | Warning, 3 times | Warning, 3 | Warning, 2 |
| Retransmissions (`sip.retransmissions`) | Info, 4 times | Notice, 3 | Notice, 2 |
| Repeated challenges (`sip.auth-loop`) | Info, 4 times | Notice, 3 | Warning, 3 |
| Setup time over the threshold (`session.srd`) | Info, 8 s | Notice, 8 s | Warning, 5 s |
| Clock offset correction (`clock.offset-applied`) | Info, 50 ms | Info, 50 ms | Info, 50 ms |

The page of each rule says what it needs to have observed. "Expected early media missing" does nothing until a trunk is known to send early media.

Where the values come from:

| Value | Source |
|---|---|
| Loss of 3% and 1% | ITU-T G.1010, table I.1 |
| MOS of 3.6 and 4.0 | ITU-T G.107, table B.1 |
| Setup time of 8 s and 5 s | ITU-T E.671, post-selection delay |
| Jitter of 30 ms | Common practice. No standard gives one |
| Ten seconds without media, the counts, the clock | Choices of Aztarn |

The second table of the screen has the thresholds of the quality views. ASR, ACD and the number of calls have none, because what is usual depends on each installation.

## Profiles

**Profiles and levels** chooses the profile in use. To make your own, copy one, give it a name, and open its rules from the same page. The copied one stays as it is. The profile in use cannot be deleted.

What was set for the whole installation, a tenant, a node or a trunk wins over any profile. If a new profile seems to change nothing for a rule, look at the origin of its values in the list.

## Assistance

On the same page: the level of who has not chosen one, the highest level that a person can choose, and whether suggestions are offered. A person who had chosen a higher level gets the highest one that is allowed.

## With commands

The definitions are one document, in the file `definitions.json` of the state directory. Do not edit the file while the collector runs: these commands check the document, record the change and put it into use.

```bash
sudo aztarn collector definitions show > rules.json
aztarn collector definitions check rules.json
sudo aztarn collector definitions apply rules.json
sudo aztarn collector definitions reset
```

- `show --effective` has every value in use with its origin.
- `apply` shows the differences and asks. `--yes` is for scripts, and `--version N` refuses the change if somebody made another one after version N.
- `reset` returns everything to the defaults. If the file could not be read, it is kept with another name.

Programs can do the same with [the API](../reference/api.md): `GET` and `PUT /definitions`, and `POST /definitions/confirm`.

If the file cannot be read at start, the collector runs with the defaults, says so (AZ-1507) and does not write over it. Restore the file or use `reset`.

Every change leaves in the [audit log](../security/audit-log.md) who made it, and each value before and after. If the record cannot be written, nothing changes.
