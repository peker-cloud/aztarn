---
title: Quality over time
section: 6
status: complete
---

# Quality over time

The live panel says what happens now, and the search finds calls. **Quality** says how a trunk, a destination or a node did over hours, days or months, and each value leads to the calls behind it. It reads [statistics](../concepts/aggregates.md) that are kept while calls end, so a view of a month is as quick with a thousand calls as with millions.

It works from the first call. Without trunks the calls are divided by node; to see your carriers, [define trunks](../administration/trunks.md).

## The map

![The quality map with a row for each trunk](../images/quality.png)

Select **Quality**, or press `g` then `q`. There is a row for each trunk, destination or node, and a column for each step of time. Choose above:

| Choice | What it does |
|---|---|
| Metric | What the cells show. [What each one is](../concepts/quality.md#metrics-of-many-calls) |
| Period | The last hours or days, or between two times |
| Step | How long each cell is. Without a choice, 30 minutes up to two days, 1 hour up to 14 days, and then 1 day |
| Compare with | The same time of the weeks before |

Each cell has:

- **The value**. Select it to search its calls, in the [search language](search.md): you can change the conditions there.
- **How many calls** it was measured in, or of how many it is a share. A share of 3 calls says little, so under 20 calls the cell says *few*, and it is not compared with a threshold. The number can be changed in [the rules](../administration/analysis-rules.md).
- **▲ and an outline** when the value is beyond its threshold. There is color only when an administrator set or confirmed the threshold. ASR has none by default, because its usual value depends on the traffic: compare it with the weeks before.
- **∆**, the difference with the same time of the weeks before, together; below it, their value and how many weeks had data. A difference of two percentages is in points (pp).

What a cell can say in place of a value:

| It says | Because |
|---|---|
| – and *0 calls* | The collector was running and no call began |
| – and a number | There were calls, and none of them has this value. For example, their media did not pass through a node |
| *no data* | The collector was not running, or the statistics expired |
| ◐ | The collector was running only in part of that time |
| *calls expired* | The statistics remain, and there is no list of calls to go to |

The last cell is still going on. With the arrow keys you go from cell to cell, and `Enter` opens the search.

**A call with two trunks**, which came from one and went to another, counts in both. The rows can then add up to more calls than there were, and the page says so. Where there are [tenants](../administration/tenants.md#statistics-of-each-tenant), the map can be divided by them too.

A person or a token with [limits](../administration/tenants.md#what-a-limit-does) gets the figures of the calls that they may see. With a limit by nodes, those are the calls that these nodes saw first.

## One trunk over time

![Every metric of a trunk over a day](../images/quality-trend.png)

Select the name of a row. There is a chart for each metric, with the value of the whole period above it. The dashed line is the same time of the weeks before, the dotted lines are the thresholds, and a grey background is time without data. Move the pointer over a chart to read the same moment in all of them, and select it to search its calls. **The values of each step, as a table** has the same numbers.

Below are the parts of what happened, and each number is a search too:

- **Failures by code**: how the attempts that were not answered ended.
- **Findings by rule**: how many calls have each [finding](../concepts/analysis.md).
- **Time until the answer to the call**: how many calls took how long, by whether they were answered.

## Concurrent calls

![The calls in progress over a day](../images/concurrency.png)

**Concurrent calls**, on the map and on the page of a trunk or node, shows how many calls were in progress over time: of all, by trunk, by node, or of one of them. Up to 6 hours it goes minute by minute.

- **The line** is the maximum: the most calls that were in progress at once in each step. It is exact, because it is counted when a call begins. The number over the chart is the highest of the period, with its time.
- **The filled area** is the mean of each step.
- **The dashed line** is the maximum at the same local time a week before.
- **With findings** counts the calls that had a [finding](findings.md) while they were in progress. A finding that is only known when the call ends is not in this line; it is in the map and in the list of findings.
- **A grey background** is time in which the collector was not running, for example during a restart. It has no value, and is not a zero.

In steps of 15 minutes or more, the time of a maximum is its quarter of an hour. Choose a shorter period to see the minute.

**At most**: whoever is limited to several nodes, trunks or tenants gets the sum of their maxima, which can be of different moments, so there could have been fewer calls at once. With one, or without a limit, the maximum is exact.

It is not kept by destination. To size a trunk with it, see [Capacity planning](../operations/capacity.md#size-a-trunk).

## In the live panel

The [live panel](screens.md#live) has NER, ASR and one-way media of the last hour, and a row for each trunk with its calls in progress and the NER of each of the last 12 hours. It is read once a minute, whatever the number of people who look at it.

## Related pages

- [Metrics of many calls](../concepts/quality.md#metrics-of-many-calls): what counts as answered, rejected or ineffective.
- [Trunks and numbers](../administration/trunks.md)
- [Aggregates](../concepts/aggregates.md): how the statistics are kept, and what happens after a stop.
