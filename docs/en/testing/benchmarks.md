---
title: Benchmarks and reference hardware
section: 11
status: complete
---

# Benchmarks and reference hardware

The resource budgets of the constitution are requirements. `make bench` measures them and compares every result with the budget and with the previous release.

```bash
make bench
make bench-micro
make bench-system
make bench-micro BENCH_REGRESSION=5 BENCH_BASELINE=bench/reports/v0.3.0.json
```

## Budgets

`bench/budgets.yaml` holds one entry per budget of the constitution, with the same value. A unit test fails when the constitution gains a budget without an entry.

| Budget | Threshold |
|---|---|
| `agent.cpu` | below 1% of one core, 100 concurrent calls |
| `agent.rss` | below 30 MiB resident memory |
| `agent.disk_writes` | 0 bytes |
| `agent.net_per_call` | at most 4096 bytes per second per active call |
| `collector.sustain_drops` | 0 drops at 5,000 concurrent calls and 50 new calls per second on 2 vCPU and 4 GB |
| `live.latency` | below 2000 ms from capture to browser |
| `call.open_p95` | below 200 ms at p95 |
| `search.1d_p95` | below 500 ms at p95 over one day of 2.4 million calls |
| `collector.idle_rss` | below 100 MiB when idle |
| `storage.bytes_per_call` | measured and documented, never failing |
| `storage.call_size` | at most 8192 bytes for a typical call, with indexes |
| `storage.queue_fill` | write queue below 10 % at 50 calls closing per second |
| `storage.write_rate` | at most 6 MB/s written by the database at 50 calls closing per second |
| `search.wildcard_p95` | below 500 ms at p95 for a number with a wildcard, over one day |
| `search.overrun` | a search ends at most 1000 ms after its time limit |
| `api.open_p95` | below 200 ms at p95 to open a stored call through the API |
| `api.live_p95` | below 2000 ms at p95 from capture to one of 100 subscribers |
| `deep.share` | deep searches at most 50% of one core, over 10 seconds |
| `deep.search_p95` | searches at most 25% slower at p95 while a deep search works |
| `deep.drops` | 0 drops while a deep search works |
| `ui.panels_cpu` | 20 live panels add at most 25 % of one core |
| `ui.panels_rss` | 20 live panels add at most 64 MiB |
| `ui.panels_p95` | at most 2000 ms at p95 from the capture of a new call to a live panel |
| `ui.panels_drops` | 0 drops with 20 live panels |
| `ui.page_weight` | each page below 300 KiB with its styles and scripts, compressed |
| `ui.live_first` | below 1000 ms from opening the live panel to its first data |
| `ui.call_first` | below 1000 ms from opening a call of 5,000 messages to its first messages |
| `ui.call_pause` | at most 100 ms between two images while going through that call |
| `analysis.close_mean` | below 1 ms of one core on average to analyze a call when it ends |
| `analysis.live_share` | analyzing the calls in progress takes at most 3 % of one core at the sustained load |
| `quality.view_p95` | below 1000 ms at p95 for 12 hours of 50 trunks, and 30 days of one trunk |
| `quality.size` | the statistics of a day take less than 5 % of the space of its calls |
| `quality.tenants_size` | the statistics of 20 tenants add less than 5 % of that space |
| `correlation.store_added` | a batch of calls is written in at most 10 ms more with correlation, at 50 new calls per second |
| `correlation.link_delay` | a link is told at most 5000 ms after the second leg |
| `correlation.open_p95` | below 500 ms at p95 to open a whole call of 4 legs and 200 messages |
| `correlation.similarity_cpu` | similarity uses at most 5 % of one core with 50 new calls per second through one host |
| `access.decision_mean` | a small request takes less than 5 ms on average with 2,000 accounts, its access decision included |
| `access.search_p95` | below 500 ms at p95 for the searches of somebody who is limited to a tenant |
| `access.audit_search` | the largest access record of the defaults is looked through in less than 10,000 ms |
| `access.sign_in_drops` | nothing is dropped while 50 people sign in at once at the sustained load |
| `access.sign_in_live` | live latency below 2000 ms at p99 meanwhile |
| `alerts.evaluation_p95` | an evaluation of 100 rules over 200 trunks takes less than 50 ms at p95 |
| `alerts.cpu` | those rules add less than 2 % of one core at 50 calls per second |
| `alerts.idle_cpu` | without rules, alerting adds nothing beyond the error of the measurement (0.1 %) |
| `alerts.metrics_cpu`, `alerts.metrics_memory` | the metrics of 200 trunks and 50 nodes take less than 0.5 % of one core and 16 MiB |

The results of the last runs, with the size of their data, are in [Capacity planning](../operations/capacity.md). Search over 30 days of 2.4 million calls, and deep searches beside 5,000 simultaneous calls, wait for the reference hardware.

## Micro and system benchmarks

- **Micro** benchmarks are Go `Benchmark` functions on hot paths (packet decoding, parsers). They run six times each, and the median is compared.
- **System** benchmarks start real processes at the profile's traffic rates and read CPU, peak memory and disk writes from `/proc` over a steady window. The collector runs inside a cgroup of 2 vCPU and 4 GB. Each feature adds the system benchmarks for its budgets; until then a budget is reported as not measured yet.

A profile can name its own system benchmarks. The collector has four, on Linux:

```bash
unshare -rn make bench-system BENCH_PROFILE=collector-sustain
unshare -rn make bench-system BENCH_PROFILE=collector-idle
unshare -rn make bench-system BENCH_PROFILE=live-api
unshare -rn make bench-system BENCH_PROFILE=ui-panels
```

- `collector-sustain` holds 5,000 concurrent calls at 50 new calls per second, sent by synthetic agents over the agent protocol, for ten minutes. 50 trunks of 20 tenants are defined, every rule is on, and 2 of 100 calls have media in one direction; the run reports the processor time of the calls in progress and the memory of their values over time. `AZTARN_BENCH_COLLECTOR_WINDOW_S` changes the time measured. `AZTARN_BENCH_COLLECTOR_LOG` names a file for the log of the collector, with the live delay of each minute. The run fails instead of reporting a result when the load was not reached. Closed calls go to memory with a simulated write latency, or to PostgreSQL with `BENCH_SINK=postgres`.
- `collector-idle` reads the resident memory of the collector after 60 seconds without input.
- `live-api` puts 100 subscribers of `GET /live/events`, from 25 tokens and with several queries, on the load of `collector-sustain`. It measures from the capture of the newest message of an event until the client has it (`api.live_p95`). The clock of a virtual machine can be set forward in steps. `live-api` and `collector-sustain` leave them out of the delays, and report how many there were and the delays with them.
- `ui-panels` puts 20 live panels of the web interface, with 5 filters, on the same load. It runs twice, so it takes twice as long: first without panels, for the memory, and then with parts of the window without them and with them, for the processor.

With `BENCH_SINK=postgres` the run also reports how full the write queue was and how much the database server wrote. Run it as root without `unshare`, because a network namespace of its own reaches the database only through a Unix socket. `AZTARN_BENCH_STORAGE_CALLS` stores that many calls in the current day first, because writes grow with the size of the indexes.

Four profiles measure storage, on every platform:

```bash
make bench-system BENCH_PROFILE=storage-size
make bench-system BENCH_PROFILE=storage-open
make bench-system BENCH_PROFILE=storage-retention
make bench-system BENCH_PROFILE=storage-outage
```

- `storage-size` stores typical calls and the calls of the golden corpus, and reports the bytes on disk per call with every index.
- `storage-open` fills 30 days and opens calls chosen at random, with and without their day. The full data set needs about 20 GB; `AZTARN_BENCH_STORAGE_CALLS` sets a smaller fullest day, and the run states the size it used.
- `storage-retention` applies the retention to a day of 2.4 million calls and reports the time and the rows deleted one by one, which must be none. The full day needs about 7 GB; `AZTARN_BENCH_STORAGE_CALLS` sets a smaller one.
- `storage-outage` takes the database away for five minutes while 50 calls close per second, and reports the calls that are missing or repeated afterwards, which must be none. `AZTARN_BENCH_OUTAGE_S` sets a shorter outage.

One profile measures searches:

```bash
make bench-system BENCH_PROFILE=search
```

`search` fills one day with 2.4 million calls without their detail in PostgreSQL and 500,000 in SQLite, and searches them through the search service, one at a time. It reports the time of the first page for each kind of search, and how far broad searches go over their time limit when three run at a time. It needs about 5 GB; `AZTARN_BENCH_STORAGE_CALLS` sets a smaller day. No calls arrive during the run. Some of the searches are of somebody limited to a tenant that has 30 % of the calls, 0.1 % or none.

Another measures the API:

```bash
make bench-system BENCH_PROFILE=api-open
```

`api-open` fills the same 30 days as `storage-open`, runs a collector on them, and opens calls chosen at random over HTTP with their raw SIP, one at a time. Each one checks the token and writes the access record. `AZTARN_BENCH_STORAGE_CALLS` sets a smaller fullest day.

One measures deep searches:

```bash
make bench-system BENCH_PROFILE=deep-search
```

`deep-search` fills a day of calls with their detail, in PostgreSQL and then in SQLite, runs a collector on it, and lets 50 short calls per second arrive all the time. In turns of 20 seconds it searches without and with a deep search beside it. It reports the largest share of a processor over 10 seconds, by how much the p95 of the searches grows, and what was dropped. SQLite gets at most 100,000 calls. The full day needs about 7 GB; `AZTARN_BENCH_STORAGE_CALLS` sets a smaller one, and `BENCH_SINK=postgres` or `BENCH_SINK=sqlite` measures only one database.

These seven use the database server of the storage tests (see [prerequisites](prerequisites.md)), started so that it writes to the disk as a production one does.

Two measure the analysis and its statistics, on every platform:

```bash
make bench-system BENCH_PROFILE=analysis
make bench-system BENCH_PROFILE=quality
```

- `analysis` analyzes the calls of the golden corpus, and calls with 1,000 messages, as the collector does when a call ends. It needs no database server.
- `quality` fills 30 days of statistics with 50 trunks, 20 tenants, 10 nodes and 20 destination groups, the last day by minute, in PostgreSQL and in SQLite. It opens the views over time 60 times each, and compares the space of a day with that of its calls. It uses the same database server; `BENCH_SINK=postgres` or `BENCH_SINK=sqlite` measures only one database.

One measures the pages in a browser of the same computer, on every platform:

```bash
make bench-system BENCH_PROFILE=ui-open
```

`ui-open` opens every page in both languages, and then the live panel and a call of 5,000 messages five times each, always with an empty cache. It needs [Chromium](prerequisites.md#chromium-for-the-end-to-end-suite-and-the-documentation), and no database server. The network between a person and the collector is not in the times.

One measures the correlation of legs, on every platform:

```bash
make bench-system BENCH_PROFILE=correlation
```

`correlation` gives the same calls to a collector with correlation and to one without, for a minute at 50 per second and then as fast as they are taken. It takes the time until a link is told, opens a whole call 40 times in a browser, and compares the legs of a server that keeps no identifier. It needs Chromium, and no database server.

One measures accounts, access and the audit, on Linux:

```bash
unshare -rn make bench-system BENCH_PROFILE=access
```

`access` signs in 50 people at once, three times, during two minutes of the load of `collector-sustain`. Then it makes 2,000 accounts and asks a collector with the tokens of 200 of them, and fills an access record of 256 MiB to look through all of it. It needs no database server. The searches of somebody limited to a tenant are in `search`.

One measures alerts and the metrics of calls:

```bash
unshare -rn make bench-system BENCH_PROFILE=alerts
```

`alerts` counts the same half hour of calls, in simulated time, four ways: the statistics alone, with alerting and no rules, with 100 rules over 200 trunks, and with the metrics read every 15 seconds. It does so three times and compares their processor time and memory. Then it runs the load of `collector-sustain` with those rules, for what is dropped. The first part runs on every platform.

Without a systemd user manager, the collector is pinned to 2 CPUs and its peak memory is checked against the limit.

## Regressions

The baseline is the newest `bench/reports/vX.Y.Z.json` measured with the same profile, or the report named in `BENCH_BASELINE` (`none` turns the comparison off). A result is a regression when it is more than `BENCH_REGRESSION` percent (default 10) above the baseline and the difference is statistically significant (Mann-Whitney U test, 0.05). A regression is reported even when the budget is met.

| Code | Meaning |
|---|---|
| `0` | Every budget met, no regression |
| `1` | A budget was not met |
| `3` | Budgets met, at least one regression |

## Reference hardware

Budgets are measured on the class described in `bench/profiles/reference.yaml`: x86-64, 4 physical cores of a 2020 or newer microarchitecture at 2.5 GHz base or more, 16 GB of memory, local NVMe storage, Linux kernel 6, CPU governor `performance`, no other load. Each report records a short fingerprint of the CPU model, so comparisons happen only between runs of the same machine class.
