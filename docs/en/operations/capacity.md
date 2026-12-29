---
title: Capacity planning and sizing
section: 8
status: complete
---

# Capacity planning and sizing

The numbers of this page were measured, and each one says with which data. They come from synthetic calls on a development machine: a container with PostgreSQL 17 and its default settings. Use them to choose a first size, then read your own values from the metrics.

## Host

| Installation | CPU | Memory |
|---|---|---|
| Collector and PostgreSQL on one host, up to 5,000 simultaneous calls and 50 new calls per second | 2 vCPU | 4 GB |

One hour at that load was measured with collector and PostgreSQL sharing 2 CPUs, 4 GB for the collector and 2.5 GB for the database as limits, and 100,000 calls already in the day:

| In one hour | Measured |
|---|---|
| Calls stored | 179,191 |
| Records dropped | 0 |
| Live delay | p50 223 ms, p95 510 ms, p99 994 ms |
| Write queue, highest | 0.08 % |
| CPU of the collector | 20 % of one core |
| Memory of the collector, highest | 292 MiB |
| Memory of the database container, highest | 1,070 MiB, file cache included |

Both together used less than 1.4 GB. The calls were synthetic, and the CPUs were two threads of a laptop processor of 2020 at 2.4 GHz. A small virtual server can have less margin.

## Disk

A call needs space for its summary with the indexes, kept for `retention.calls`, and for its detail, kept for `retention.details`:

| Per call | Summary and indexes | Detail | Total |
|---|---|---|---|
| Typical call: one `INVITE` dialog seen by two nodes, with RTCP. 20,000 calls in one day | 1,130 bytes | 1,709 bytes | 2,839 bytes |
| Mix of the golden corpus: short and long calls. 20,000 calls in one day | 1,078 bytes | 1,578 bytes | 2,656 bytes |
| Budget for a typical call | | | 8,192 bytes |

Synthetic calls have few and short headers. Real messages with more headers, more nodes or many retransmissions need more, above all in the detail. Until you know your own value, plan with the budget:

```text
bytes = calls per day × (days of calls × summary + days of details × detail)
```

With the default retention of 30 and 15 days:

| Calls per day | As measured | At the budget of 8 KB per call |
|---|---|---|
| 10,000 | 0.6 GB | 1.4 GB |
| 100,000 | 6 GB | 14 GB |
| 1,000,000 | 60 GB | 139 GB |
| 2,400,000 | 143 GB | 333 GB |

Add to that:

- 1 GB for the write-ahead log, or your value of `max_wal_size`;
- the statistics of quality and concurrent calls. With 50 calls per second over 50 trunks, 10 nodes and 20 destination groups, a day takes 463 MiB by minute (30 days are kept) and 42 MiB by quarter of an hour (13 months): 14 GB and 16 GB in full. In standalone mode, a day by minute takes 314 MiB. 20 tenants add 362 MiB and 38 MiB, or 256 MiB and 35 MiB in standalone mode. They depend on the combinations that have calls, not on the number of calls;
- the free space that `storage.disk.min_free_pct` keeps, 10 % of the volume;
- room for ten seconds of writes, because free space is measured at that interval: use a volume of 10 GB or more;
- days that wait for the [archive](../administration/archive.md), if it is enabled and the service does not answer for a time.

`collector_storage_bytes` divided by the calls stored is your own value. `collector_storage_bytes_per_call` shows the encoded size without indexes.

### What is written

Storing a typical call writes 5,549 bytes to the disk: the row, its indexes and the write-ahead log. At 50 calls per second the server wrote 0.64 MB/s over one hour with 100,000 calls already in the day. The rate grows with the calls in the day, because more index pages are touched. The estimate for a full day of 2.4 million calls is at most 6 MB/s, and is not measured yet. See [Database tuning](database-tuning.md).

## Time

| Operation | Data set | Measured |
|---|---|---|
| Open a stored call, day known (p95) | 331,395 calls in 30 days, 150,000 in the fullest day | 8.6 ms |
| Open a stored call, day not known (p95) | The same | 21.2 ms |
| Remove an expired day | 200,000 calls, 468 MiB | 188 ms, without deleting rows one by one |
| Five minutes without the database at 50 calls per second | 16,000 calls | No call lost or repeated, write queue at most 12 % full, empty 30 s after the database was back |

Opening a call reads by its key in one day, so the time depends on the size of a day and on what is in memory, not on the number of days.

## The analysis of calls

| Operation | Data set | Measured |
|---|---|---|
| Analyze a call when it ends | The golden corpus | 0.04 ms on average |
| The same with 1,000 messages | | 2.3 ms on average |
| Look at the calls in progress | More than 5,000 simultaneous calls, 50 trunks, 2 of 100 calls with media in one direction | 0.1 % of one core, and 0.4 % with other work on the host. The collector used 23 % in total, 311 MiB, and dropped nothing |
| Open the quality of 12 hours and 50 trunks, compared with four weeks | 30 days of statistics | p95 251 ms with PostgreSQL, 240 ms with SQLite |
| Open 30 days of one trunk, compared with four weeks | The same | p95 305 ms, 407 ms |
| Concurrent calls of 50 trunks at once over 30 days | The same | p95 1.8 s, 2.0 s. The first time, with nothing in memory, 6.4 s with SQLite |

## Leg correlation

| Operation | Data set | Measured |
|---|---|---|
| Collector with every call in two legs | More than 5,000 simultaneous legs, 50 new ones per second. Half of the pairs have a header in common, the others only their media | 25 % of one core, of which correlation 0.8 %; 389 MiB, and nothing dropped. The legs of correlation took 17 MiB |
| Tell a link after the second leg | 200 pairs in progress, one after another | At most 8 ms |
| Write a batch of calls | 50 calls per second with SQLite, half of the calls with a link | 3.4 ms more than without correlation |
| Similarity, with every call through one host | 50 and 100 calls per second | 2.2 and 7.6 % of one core, 38 and 47 MiB |
| Open a whole call of 4 legs and 200 messages, in the browser | 40 times | p95 301 ms |
| The agent, with 5 new calls per second and streams in progress all the time | 100 simultaneous calls | A tenth more processor, and no more memory or network that can be measured |

A leg stays in memory while it is in progress and 5 minutes more, and takes about 1 KB, or 2 KB with its media. The limit of 64 MiB (`correlation.max_bytes`) is enough for this load. For several times as many calls per second, watch `collector_correlation_bytes` and raise it.

Similarity compares each leg with those that began or ended close to it in the same host, so its cost grows faster than the calls. It is off at first.

## Accounts, tenants and the audit

| Operation | Data set | Measured |
|---|---|---|
| Decide who may ask, with everything else that a small request does | 2,000 accounts, tokens of 200 of them | 0.2 ms on average, p99 0.7 ms |
| 50 people sign in at once | More than 5,000 simultaneous calls, 50 new ones per second | Nothing dropped. The last one entered after 3.4 s. The collector used at most 816 MiB, against 470 MiB without them, and live latency stayed at p99 1.1 s |
| Look for who opened a call in the whole access record | 256 MiB, 700,000 records | At most 0.8 s. The newest 100: 2 ms |
| Search the calls of a tenant that has 30 % of the day, 0.1 % or none | The day of [Searches and the API](#searches-and-the-api) | p95 at most 17 ms with PostgreSQL, 7 ms with SQLite |
| The statistics of a day | 50 trunks, 10 nodes, 20 destination groups | 4.2 % of the space of its calls with PostgreSQL, 3.0 % with SQLite |
| What 20 tenants add to them | The same | 3.4 % and 2.4 % more |

- **Memory**: each password that is checked takes 19 MiB for less than a tenth of a second, two at a time. What it leaves behind is given back a while later, so the most that a round of 50 used is more than that.
- **Tenants**: without any, nothing is added. With them, each call also counts in the statistics of its tenant. The counts per minute have a row for each combination of tenants and trunks: 400 rows became 1,088 for 3,000 calls whose sources reach three outgoing trunks, and there is never more than one row for each call.

## Alerts and metrics

| Operation | Data set | Measured |
|---|---|---|
| Evaluate all the rules, every 15 seconds | 100 rules for each of 200 trunks: 20,000 values, 223 active alerts; 50 calls per second | p50 14 ms, p95 19 ms, the writing of the state included |
| What these rules add | The same | 0.15 % of one core and 23 MiB |
| An engine without rules | | Nothing that can be measured |
| The metrics by trunk, node and tenant, collected every 15 seconds | 200 trunks, 50 nodes and 20 tenants | 0.1 % of one core and 0.2 MiB |
| The collector with the 100 rules | More than 5,000 simultaneous calls, 50 new ones per second, 4 minutes | 27 % of one core in total, nothing dropped |

The memory of a rule grows with the number of its trunks, nodes or tenants and not with the calls. Percentiles take the most. `alerts.max_bytes` is 64 MiB; a rule that does not fit is shown as not evaluated, and the others go on. The preview of a rule reads the statistics like a page of [Quality](../user-guide/quality.md), one at a time for each person.

On the disk of `state.dir`, the history of alerts takes up to 256 MiB. An alert is about 1 to 2 KB.

## Searches and the API

| First page, one day (p95) | PostgreSQL, 2.4 million calls | SQLite, 500,000 calls |
|---|---|---|
| Exact number, or Call-ID | 11 ms | 2 ms |
| Number ending in 4 digits | 30 ms | 9 ms |
| Source address | 52 ms | 33 ms |
| Response code, node or codec that many calls have | 11 ms | 4 ms |
| Node, duration, codec, port or User-Agent that no call has: the whole day is read | 0.8 to 1.9 s | 0.8 to 1.3 s |
| The slowest found: the beginning of a User-Agent, without a result | 5.0 s | 2.1 s |

These were measured one at a time, with the data in memory and no calls arriving. A day that is not in memory takes longer the first time. The User-Agent row and those that read the whole day are the slowest of 3.

| Operation | Data set | Measured |
|---|---|---|
| Open a call through the API with its raw SIP | 331,395 calls in 30 days | p95 25.9 ms |
| 100 live streams of 25 tokens | More than 5,000 simultaneous calls, 50 new ones per second on two nodes | p95 1.4 s from capture to client, no event lost. The collector went from 26 % to at most 73 % of one core, and from 276 to at most 353 MiB |
| 20 live panels of the web interface, 5 filters | The same load, on a virtual machine of 8 cores | p95 1.2 s from capture to panel, nothing dropped. They added between 1 and 5 % of one core, and 8 MiB |
| Deep search over 100,000 and 300,000 short calls | SQLite, PostgreSQL | 0.06 to 0.13 ms per call. At most 49.6 % of one core over 10 s |
| Searches while a deep search works | 50 new calls per second | p95 from 4.3 to 4.7 ms with SQLite, no increase with PostgreSQL, nothing dropped |

What to plan for:

- **Processor**: half a core for deep searches (`deep_search.cpu_cores`) while one works, and half a core for 100 live streams of the API. Live panels cost little: those with the same filter share one, whoever looks at them.
- **Connections**: with PostgreSQL the collector uses at most 7 at the same time. One of them is for deep searches and is open only while one works; with `deep_search.cpu_cores` above one there can be 10 in total.
- **Disk of `state.dir`**: up to 256 MiB for the access record, and the matches of deep searches for 24 hours.

## Size a trunk

The collector keeps the calls in progress of each trunk and node: their maximum and mean per minute for 30 days, and per quarter of an hour for 13 months. [Concurrent calls](../user-guide/quality.md#concurrent-calls) shows them, and `GET /api/v1/concurrency` gives them to other programs.

1. Open the trunk with the last 30 days and note the maximum and its time.
2. Compare it with the week before: a value that repeats is the usual peak, and one that does not is an event.
3. Compare the maximum with the channels that the trunk has. The collector does not know that number, and never compares it.
4. Read the mean of the busiest hour. A maximum far above it lasts seconds, and one close to it lasts the hour.

A trunk without free channels also shows in its failures by code: many answer 503 then. The calls that never reached the trunk are not in its counts.

## The write queue

The write queue holds closed calls while the database does not answer. Its size, `writeq.max_bytes` (256 MiB), is the outage that you can bridge: five minutes at 50 calls per second used 12 % of it, so the default lasts about 40 minutes. Real calls with larger details fill it sooner.

## Not measured yet

- A day of 2.4 million calls with its detail, and 30 days of that size: opening a call, searching, removing the day, and the writes late in the day. This needs the reference hardware described in [Benchmarks](../testing/benchmarks.md#reference-hardware).
- Standalone mode at high rates. It suits small installations; use PostgreSQL for tens of calls per second.

To measure on your own hardware, see [Benchmarks](../testing/benchmarks.md#micro-and-system-benchmarks).
