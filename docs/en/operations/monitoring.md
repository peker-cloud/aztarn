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

## The web interface

```bash
curl -s http://127.0.0.1:9062/metrics | grep collector_ui_
```

| Metric | What it tells |
|---|---|
| `collector_ui_request_seconds` | Time to answer, by page |
| `collector_ui_requests_total` | Pages by status. A status of 500 or more has its cause in the log, with the number of the request |
| `collector_ui_sessions` | Open sessions; `kind="monitoring"` are the monitoring screens |
| `collector_ui_sign_ins_total` | Attempts to sign in, by result. Many that were refused are also in the [access record](../security/audit-log.md#access-record), with their address |
| `collector_ui_sessions_ended_total` | Why sessions ended: signed out, unused, at their longest time, with their token or account, after a change of password or second factor, or at the limit |
| `collector_ui_panels`, `collector_ui_boards` | Open live panels, and the boards that prepare them. Panels with the same filter and the same nodes share one board, so the second number is what costs |
| `collector_ui_board_seconds` | Time to prepare one update of a board |

| `collector_sign_ins_total` | Sign-ins with an account by method (password, `oidc`, `ldap`) and result. Many `refused` ones can be somebody trying passwords |
| `collector_users` | Accounts by state |
| `collector_sso_up` | 1 while a provider answers. An alert on 0 tells that people of the organization cannot enter; local accounts can |

`aztarn collector status` also shows the open sessions. The screen **System** has the state of the collector for whoever may see it: see [Nodes and enrollment](../administration/nodes.md#the-state-of-the-system).

## The analysis of calls

```bash
curl -s http://127.0.0.1:9062/metrics | grep -E 'collector_(analysis|findings|series|quality|definitions)_'
```

| Metric | What it tells |
|---|---|
| `collector_analysis_seconds` | Time to analyze one call. `when="close"` is at its end, and `live` while it is in progress |
| `collector_analysis_outcomes_total` | Rules by result: a finding, nothing found, or not evaluated |
| `collector_analysis_not_evaluated_total` | Why rules were not evaluated, for example because no media was captured. Many with the same reason tell what the nodes do not see |
| `collector_findings_total` | Stored findings, by rule and severity |
| `collector_analysis_live_paused` | 1 while calls in progress are not analyzed, because the write queue is filling. They are analyzed when they end |
| `collector_series_bytes`, `collector_series_refused_total` | Memory of the loss and jitter over time of the streams in progress, and the streams without it because `analysis.series_max_bytes` was reached |
| `collector_quality_keys`, `collector_quality_folded_total` | Combinations of node, trunk and destination in the current minute, and how many were joined under `other` because of `limits.quality_keys` |
| `collector_definitions_version` | Version of the trunks and rules in use. 0 are the defaults |

No metric has a number, a name or a Call-ID. Trunks are not labels either; their values are in [Quality](../user-guide/quality.md) and in the [API](../integrations/api-guide.md#quality-and-findings).

## The legs of calls

```bash
curl -s http://127.0.0.1:9062/metrics | grep -E 'collector_(links|correlation|platform|pairs)_'
```

| Metric | What it tells |
|---|---|
| `collector_links_total` | Links found, by method |
| `collector_links_withdrawn_total`, `collector_links_rejected_total` | Links that were taken back because the value of a header was shared, and those that people rejected |
| `collector_links_pending` | Probable links of the last 24 hours without a review, counted every 5 minutes |
| `collector_correlation_not_evaluated_total` | Legs that a method could not compare, by reason. Many `transcoded` or `encrypted` mean that only an [identifier](../administration/correlation-settings.md#have-the-pbx-carry-an-identifier) can join these calls |
| `collector_correlation_seconds` | Time to compare a leg |
| `collector_correlation_bytes`, `collector_correlation_legs` | Memory in use, and the legs in it |
| `collector_correlation_dropped_total` | What was not compared, because the queue or another limit was reached. The calls themselves are stored |
| `collector_correlation_values_set_aside` | Header values that are not used |
| `collector_platform_up`, `collector_platform_last_event_seconds` | Whether each platform is connected, and the time since its last event |
| `collector_platform_errors_total` | Errors of each platform, by reason |
| `collector_pairs_total` | Pairs of Call-IDs from other programs, by result |

No metric has a number, a Call-ID or the value of a header.

## Counts by node

The counts per minute of `/aggregates/calls` count each call once, under the node that observed it **first**. A search by node finds every call that the node observed. With two nodes on the path of the same calls, the second one therefore shows fewer calls in the counts than in a search. The answer says so with `counted_by`. Compare the counts of one node over time, and use a search to know what a node observed.
