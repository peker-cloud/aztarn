---
title: Work through the findings
section: 6
status: complete
---

# Work through the findings

A [rule](../concepts/analysis.md) that finds something in a call leaves a finding: what was measured, the threshold, when and where. **Findings** lists the calls that have one, the newest first, so that you do not have to open calls one by one. It shows and stores what was found; nothing is blocked, changed or sent because of it.

![The list of findings](../images/findings.png)

Select **Findings**, or press `g` then `f`. It begins with what is pending in the last hour. Choose above:

| Choice | What it does |
|---|---|
| State | See [below](#acknowledge-what-you-reviewed). Without a choice, what is pending |
| Rule | Calls with a finding of that rule |
| Severity | That one or higher |
| Other conditions | The [search language](search.md), such as `trunk:carrier-a` or `node:edge-a` |
| Period | The last hours or days, or between two times |

One finding has to have the state, the rule and the severity together. The call then has all its findings in the list, also those that you did not ask for.

The search finds the same calls with `finding:media.loss` and `severity:warning`, but it does not know who reviewed them.

A severity has color only when an administrator [set or confirmed](../administration/analysis-rules.md#confirm-the-thresholds) the threshold. SIP error codes are always red.

## Acknowledge what you reviewed

In the call, **Acknowledge** below a finding tells everybody that somebody reviewed it, with a note if you want, of up to 500 characters.

- It is for all the findings of that rule in that call.
- They leave the pending list of everybody. The call and the list show who did it, when, and the note.
- The finding does not change, and neither do the statistics.
- **Set as pending again** takes it back. If two people do it at the same time, the last one counts.

| State | Which findings |
|---|---|
| Pending | Nobody acknowledged them, and they are not suppressed |
| Acknowledged | Somebody did |
| Suppressed | They ended during a [suppression](#suppress-a-rule-for-a-time) |
| All | Every one |

You need the permission `findings.acknowledge` ([tokens](../administration/sso-and-tokens.md)). It leaves an [access record](../security/audit-log.md#access-record), without the note. A call that was brought back from the archive cannot be acknowledged: it is a copy for reading.

An acknowledgement is stored with its call and is deleted with it.

## Suppress a rule for a time

When you expect findings, such as those of a trunk under maintenance, suppress the rule for that time. In the call, **Suppress for a time** below the finding offers the nodes and trunks of the call. In **Rules**, the list **Suppressions** has every node and trunk.

| Field | What to write |
|---|---|
| Applies to | The whole installation, a node or a trunk |
| From | Empty to begin now. A later time plans it |
| For | From one hour to one year. It always ends by itself |
| Reason | Optional. Everybody who sees the rules reads it |

While it lasts, calls that end are analyzed as always. The findings of that rule are stored and marked with the suppression, are not pending, and do not give the call a severity. The findings so far of calls in progress are marked as well. Calls that had already ended do not change, and neither do the statistics, which do not depend on rules.

The rule says that it is suppressed, where and until when. **End now** ends it before its time. A suppression stays in the list for 30 days after it ends, and there can be 500 in it.

You need the permission `rules.manage` in a token without a limit of nodes. Creating and ending one leave a record in the [audit log](../security/audit-log.md).

To turn a rule off permanently in a node or a trunk, [change the rule](../administration/analysis-rules.md#values-for-a-tenant-a-node-a-trunk-or-a-profile) there instead.

## With the API

`GET /findings`, `PUT` and `DELETE /calls/{uuid}/findings/{rule}/acknowledgement`, and `GET` and `POST /suppressions` do the same from a program. See the [reference](../reference/api.md).
