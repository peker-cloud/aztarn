---
title: Analysis rules, profiles and findings
section: 2
status: complete
---

# Analysis rules, profiles and findings

When a call ends, Aztarn looks at it with a fixed set of **rules**. A rule compares what was observed with a threshold. When its condition is met there is a **finding**: the rule, the measured value, the threshold, the time, and links to what it is based on.

A finding describes what was observed. It does not say who or what caused it, starts nothing and sends nothing.

It works from the first call, without configuring anything. The thresholds have default values, and they can be [changed](../administration/analysis-rules.md).

## Three results

| Result | It means |
|---|---|
| Finding | The condition was met |
| Evaluated, condition not met | There was enough data, and the condition was not met |
| Not evaluated | There was not enough data, and the reason is written |

A call without findings is not a statement that everything went well: it says what was looked at and what was not.

## Something that is absent

"There was no media" can only be said by a node that would have seen it. The media can go straight from one telephone to the other, or through a route without a node. So the rules about absent media ask first whether a node sees both directions between those two addresses:

- **One-way media**: a node counted RTP in one direction, and it is known to see the other: because it counted media in both directions between these addresses in the last 24 hours (confidence 90%), or because the signaling between them passed through it both ways in this call (70%).
- **No media**: a node counted media between these two addresses before. Signaling is not enough. So the first call between two addresses never gives this finding.

Time on hold and the moments in which a node dropped data do not count. With silence suppression the minimum duration is longer.

These percentages and the default minimum of ten seconds are choices of Aztarn, not of a standard.

## While the call is in progress

The two rules about absent media are also evaluated during the call, every two seconds, with the same calculation as at the end. What they find is shown "so far" in the [live panel](../user-guide/screens.md#live) and in the open call, with the time when it began. When the media comes back or the call goes on hold, it says when it ended, and stays.

When the call ends, all the rules are evaluated over the whole call, and their findings take the place of those so far. Only these are stored. Under load, receiving calls goes first: the evaluation during the call waits, and nothing is lost for the end.

## Severity and color

Each rule has a severity: Info, Notice, Warning or Critical. It is always written.

**A color appears only when an administrator set or confirmed the threshold.** Until then findings are shown in neutral colors with the word "default", because nobody has said yet that those values suit this network. The red of a SIP error code (400 to 699) is something else: it is part of the protocol and does not depend on any threshold.

## Profiles

A profile is a set of thresholds and severities:

| Profile | For |
|---|---|
| `conservative` | The default. Only rules with strong evidence are over Info |
| `standard` | The usual values, with more severities over Info |
| `strict` | Lower thresholds, to look closely at a network |

They can be copied and the copy changed. A stored call can be evaluated again with another profile, to compare: nothing of what is stored changes.

## Assistance

Each person chooses in [Preferences](../user-guide/screens.md) how much the screens say beside the measurements:

| Level | Shows |
|---|---|
| Off | Only the measurements |
| Metrics only | The measurements with their thresholds |
| Findings | Also the findings, and the first segment of the path that crossed a threshold. The default |
| Findings with suggestions | Also possible causes and what to look at next, apart from the findings |

Suggestions are general possibilities for a rule. They are written by hand, are the same for every call, and no data leaves the collector.

![A finding with suggestions apart from it](../images/diagnostics-suggestions.png)

## What is stored

The findings are stored with the call and live as long as it. What they are based on lives as long as the detail. After that, the findings stay without their links.

Each finding keeps the version of its rule, and each call the profile and the version of the definitions that it was analyzed with. Changing a threshold does not change earlier calls.

When the collector cannot keep up with writing calls, it skips the rules and says so ("not evaluated"). Measurements are never skipped. Messages that arrive after the analysis are shown and counted, and the findings do not include them.
