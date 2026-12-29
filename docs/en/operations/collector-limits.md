---
title: Collector limits
section: 8
status: complete
---

# Collector limits

Every table and queue of the collector has a bound, so its memory stays bounded whatever arrives. When a bound is reached, the collector evicts, refuses or drops, and counts what it did. The reasons in the table are labels of `collector_drops_total`, or of `collector_hep_refused_total` for those that start with `hep_`.

| Bound | Default | Key | When it is reached |
|---|---|---|---|
| Active calls | 20,000 | `limits.active_calls` | Evicts in the order below; `collector_evicted_total` |
| Hops per call | 1,000 | `limits.hops_per_call` | Further messages are counted by method in the call (`hops_cap`) |
| Raw SIP per call | 1 MiB | `limits.raw_bytes_per_call` | Same as hops |
| Media flows per call | 32 | `limits.flows_per_call` | `flows_cap` |
| RTCP reports per call | 2,000 | `limits.rtcp_per_call` | `rtcp_cap` |
| Dialogs per call | 16 | `limits.dialogs_per_call` | `dialogs_cap` |
| Observations per hop | 8 | fixed | `observations_cap` |
| Dialog close records per call | 64 | fixed | `closes_cap` |
| Fingerprints per call | 64 | fixed | `fingerprints_cap` |
| Correlation of legs | 64 MiB | `correlation.max_bytes` | The oldest fingerprints are forgotten first, then the legs that closed first (AZ-1614) |
| Legs that wait to be compared | 65,536 | `correlation.queue` | The leg is not compared at that moment; `collector_correlation_dropped_total` |
| Legs of a whole call | 64 | fixed | Further legs are not linked |
| Candidates of a leg for similarity | 1,024 | fixed | The leg is not evaluated (`limit`). It takes hundreds of calls that begin or end in one host within 3 seconds |
| Values of headers | 65,536 | fixed | The one seen longest ago is forgotten |
| Pairs that wait for their calls | 10,000 | fixed | The request is refused (AZ-1604) |
| Call-ID length | 1,024 bytes | fixed | The message is refused (`call_id_too_long`) |
| Shard inbox | 16,384 items | `assembly.inbox` | Agents and HEP over TCP wait; HEP over UDP fills its queue |
| HEP UDP queue | 65,536 packets | `hep.queue` | The packet is dropped (`hep_queue_full`) |
| HEP packet size | 64 KiB | fixed | `hep_too_large` |
| HEP connections | 256 | fixed | The new connection is closed (`hep_connection_limit`) |
| Agent connections | 2,000 | `agents.max_connections` | The new connection is refused |
| Agent frame | 4 MiB | fixed | The session closes with AZ-1022 |
| Write queue | 256 MiB | `writeq.max_bytes` | The oldest record is dropped (`write_queue_full`, AZ-1161) |
| Late index | 200,000 calls | `limits.late_index` | The oldest entry is evicted; its later messages are dropped (`late_dropped`) |
| Aggregate keys per minute | 100,000 | `limits.aggregate_keys` | Further keys are counted under `other` (`aggregate_keys_cap`) |
| Live subscribers | 256 | `live.max_subscribers` | The new subscriber is refused (AZ-1163) |
| Events per subscriber | 8,192 | `live.ring` | The oldest is dropped; a `gap` event tells how many |
| Rows of a live query | 1,000 | fixed | The answer says that there are more |
| Collector events | 1,000 | fixed | The oldest is overwritten |
| Unused tokens | 1,000 | fixed | A new token is refused (AZ-1112) |
| Nodes with their own metrics | 1,000 | fixed | The rest are summed as `other` |
| Admin request | 64 KiB | fixed | The connection is closed |
| Audit files | 256 MiB, and 365 days | `audit.max_bytes`, `storage.retention.audit` | The oldest file is deleted, and a record says so (AZ-1722) |
| Records waiting for the syslog server | 10,000 | fixed | The oldest is dropped (`collector_audit_forward_dropped_total`); the files have it |
| Accounts | 2,000 | fixed | A new one is refused (AZ-1711) |
| Roles of your own, mappings of groups | 100, 500 | fixed | A new one is refused (AZ-1711) |
| Roles of a person, and limits of each kind | 16, 100 | fixed | The change is refused |
| Providers of single sign-on | 8 | fixed | The configuration is refused |
| Alert rules | 500, of them 50 enabled with a search | fixed | A new one is refused (AZ-1803) |
| Active alerts of a rule | 100 | `alerts.max_per_rule` | One more alert says how many are missing |
| Active alerts in all | 2,000 | fixed | The same |
| Trunks, nodes, tenants or groups of a rule | 1,000 | fixed | Those that arrive later are one, `other` |
| Memory of the alert rules | 64 MiB | `alerts.max_bytes` | The rule is shown as not evaluated |
| Silences in force or planned | 1,000 | fixed | A new one is refused |
| History of alerts | 256 MiB, and 90 days | `alerts.history_max_bytes`, `storage.retention.alerts` | The oldest days are deleted |
| Destinations of alerts | 16 | fixed | The configuration is refused |
| Notifications that wait for a destination | 1,000 | fixed | It gets the present state when it answers; `collector_alert_dropped_total` |
| Series of the metrics of calls | 25,000 | `observe.max_series` | New names are counted under `other` |
| Passwords verified at the same time | 2 | fixed | The next ones wait, and after 5 seconds are refused (AZ-1702) |

## Eviction at the active-call cap

A new call at `limits.active_calls` evicts another call, in this order:

1. the oldest call without a response beyond 100 Trying. It is not stored, only counted in the per-minute aggregates with outcome `evicted`;
2. the oldest call that is not established: ringing, failed, ending or partial. It is closed with reason `evicted` and stored.

Established calls are never evicted by a new call. When only established calls are left, the new call is dropped and counted (`active_calls_cap`). An AZ-1162 event is recorded at most once per minute and shard.

The cap is divided evenly between the shards, and calls are spread by a hash of their Call-ID. A shard can therefore reach its share slightly before the total reaches the cap.

Lowering the cap with a reload evicts in the same order, and established calls last.

## Reading the counts

```bash
curl -s http://127.0.0.1:9062/metrics | grep -E 'collector_(drops|evicted|hep_refused)_total'
```

A count that grows is a sizing measurement: compare it with the traffic. Evictions of calls without a response usually follow a scan or a flood, and need no larger cap. Evictions of stored calls (`stored="true"`) or `active_calls_cap` mean that the traffic has more simultaneous calls than the limit. Limits reload with `SIGHUP`, except `assembly.inbox` and `hep.queue`. See [Collector configuration](../installation/collector-configuration.md#reloading).
