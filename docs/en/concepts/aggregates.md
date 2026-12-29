---
title: Aggregates
section: 2
status: complete
---

# Aggregates

An aggregate is a count that Aztarn keeps per minute, in addition to the calls themselves. A chart of a year reads the counts and not millions of calls, and the counts stay after the calls have expired.

## What is counted

| Aggregate | One value per | Kept |
|---|---|---|
| Closed calls | minute, node, source address, outcome (`answered` or the final status), and the trunks and [tenants](../administration/tenants.md) of the call | 396 days |
| Quality and calls in progress | minute, and trunk, destination and node; and the same for each tenant | 30 days |
| The same | quarter of an hour | 396 days |
| Messages outside calls, such as `REGISTER` and `OPTIONS` | minute, node, source address and method | 7 days |

A call is counted in the minute in which it started. A quarter of an hour has everything of its fifteen minutes, so [quality over time](../user-guide/quality.md) reads few rows for a long period.

## Corrections

Data about a minute can arrive after that minute was stored: a call that started at 10:00 may close at 11:30, and an agent that was disconnected sends its queue later. Stored rows are never changed. The difference is stored as another row marked as a correction, and the value of a minute is the **sum** of its rows. Reads do this for you. If you query the tables or an [archive](../administration/archive.md) yourself, add the rows; do not take the first one.

At most 5,000 combinations of trunk, destination and node are counted for one minute (`limits.quality_keys`). The rest are joined as *Others*, the total always has every call, and the event `quality_folded` says so.

## After a stop

When the collector stops in order, it writes what it had. After a crash or a power failure, what up to 15 minutes of calls added to earlier minutes can be missing from the quality statistics, although the calls are stored. Compute those days again from their calls:

```bash
sudo aztarn collector statistics recompute --from 2026-03-05 --to 2026-03-05 --dry-run
sudo aztarn collector statistics recompute --from 2026-03-05 --to 2026-03-05
```

It writes only the difference, waits while calls arrive faster than they are stored, and leaves a record in the [audit files](../security/audit-log.md). A second time it writes nothing. It works for days that are complete and whose calls are still stored; it names the others and ends with exit code 11. The time in which the collector was not running stays without data.

## Counts and calls may differ

- Counts exist for minutes whose calls have expired.
- With `non_invite.store_full`, transactions above `storage.non_invite_tx.max_per_day` are counted and not stored.
- A call whose record was dropped because the write queue was full can still be in the counts, which are stored separately. `collector_drops_total` has the number of dropped records.

How long each kind is kept is described in [Retention and archive](../administration/retention.md).
