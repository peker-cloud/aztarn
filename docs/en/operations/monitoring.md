---
title: Monitoring Aztarn itself
section: 8
status: stub
---

# Monitoring Aztarn itself

The collector serves its own measurements on `observe.listen`, by default `127.0.0.1:9062`, without authentication: `/healthz`, `/readyz` and `/metrics`. [Collector troubleshooting](collector-troubleshooting.md#not-ready) explains each condition of `/readyz`, and the [metrics reference](../reference/metrics.md) lists every metric. Dashboards and alert rules are written with specification 009.

## The API and searches

```bash
curl -s http://127.0.0.1:9062/metrics | grep -E 'collector_(api|search|deep_search|access_log)_'
```

| Metric | What it tells |
|---|---|
| `collector_search_seconds` | Time of the searches. `kind="indexed"` are those that an index leads |
| `collector_search_total` | Searches by result. `partial` reached the time limit or lost a day while reading; `refused` had a query that is not valid, or found the limit of simultaneous searches |
| `collector_api_request_seconds` | Time to answer, by endpoint |
| `collector_api_refused_total` | Refused requests: `unauthenticated`, `permission`, `scope`, `rate`, `streams`, `connections`, `size`, `site` (a change sent from another site) and `monitoring` (not available to a monitoring screen) |
| `collector_api_certificate_expiry_timestamp_seconds` | End of the certificate |
| `collector_deep_search_jobs`, `collector_deep_search_busy_seconds_total` | Deep searches by state, and the processor time that they used |
| `collector_access_log_records_total` | Records of the access record. When `failed` grows, searches are being refused |
| `collector_access_log_deleted_total` | Deleted files. With the reason of the size, records were lost before their retention |

## Counts by node

The counts per minute of `/aggregates/calls` count each call once, under the node that observed it **first**. A search by node finds every call that the node observed. With two nodes on the path of the same calls, the second one therefore shows fewer calls in the counts than in a search. The answer says so with `counted_by`. Compare the counts of one node over time, and use a search to know what a node observed.
