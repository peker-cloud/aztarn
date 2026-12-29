# Contract: Metrics

Additions to [002](../../002-collector-ingest/contracts/metrics.md). What describes calls or agents begins with `aztarn_`, as `aztarn_agent_` of 001; what describes the collector keeps `collector_`. No name of today changes. `trunk`, `tenant` and `node` are the names of the definitions, `none` and `other`.

## Calls

In families `aztarn_calls_…` (total), `aztarn_trunk_…{trunk,tenant,direction}`, `aztarn_node_…{node}` and `aztarn_tenant_…{tenant}`. `direction` is `in` or `out`; a trunk that is both the incoming and the outgoing one of a call counts once, as `in`.

| Suffix | Type | Counted |
|---|---|---|
| `attempts_total` | counter | Start |
| `ended_total{result}` | counter | End; `answered`, `3xx`, `4xx`, `5xx`, `6xx`, `none` |
| `effective_total` | counter | End; numerator of NER |
| `in_progress` | gauge | Now |
| `media_known_total`, `one_way_total`, `no_media_total` | counter | End |
| `srd_seconds` | histogram, 8 buckets | End, answered |
| `duration_seconds` | histogram, 8 buckets | End, answered |
| `packets_expected_total`, `packets_lost_total` | counter | End |
| `jitter_seconds_sum`, `_count`; `mos_sum`, `_count` | summary | End |

The names of trunks and tenants only for whoever may see them ([R-13](../research.md#r-13-metrics-by-trunk-fr-009-fr-010-fr-025-sc-003)); otherwise those families are absent. The families of alerts with a `destination` label are absent too. Nodes are shown as today. On the listener of the API, `/metrics` answers 401 without a token.

The counts are those of the quality view (006) for the same calls. A call belongs here to the time of its end, and there to that of its start.

They are counted with or without rules. With 200 trunks and 50 nodes they take under 16 MiB (SC-010).

The trunk `none` has the calls without a trunk. It counts their attempts at the end, because a trunk can be known later than the start. Calls without a tenant are in no family of tenants.

A call with two trunks counts in both, and one with two tenants in both. For totals use `aztarn_calls_…`.

## Agents

`aztarn_agent_…{node}`: the last values that each agent reported (001 contracts/metrics.md). A node that is silent for 5 minutes loses its series. A name that this version does not know is left out.

## Alerts

`collector_alert_rules{state}`, `collector_alerts_active{severity,silenced}`, `collector_alert_evaluation_seconds`, `collector_alert_evaluations_skipped_total`, `collector_alert_bytes`, `collector_alert_deliveries_total{destination,result}`, `collector_alert_queue{destination}`, `collector_alert_dropped_total{destination}`, `collector_alert_destination_up{destination}`, `collector_metrics_series`, `collector_metrics_folded_total`.

`destination` is the name of the configuration.

## Dashboards

Each file exists in English and in Spanish: `internal/integrations/files/{en,es}/`. A download has the language of who asks, and the public address of Aztarn when it is configured.

| File | Shows |
|---|---|
| `grafana-traffic.json` | Attempts, results, calls in progress, by trunk and tenant |
| `grafana-quality.json` | One trunk: ASR, NER, SRD, one-way media, loss, jitter, MOS |
| `grafana-reception.json` | Messages received, drops, queues, storage |
| `grafana-nodes.json` | Agents: packets, drops, clock, resources |
| `zabbix-template.yaml` | [Notifications, Zabbix](./notifications.md#zabbix) |

Colors of a panel follow a threshold only where the person who imports it sets one (006 FR-034). In the panels by result, only the codes of errors are red. Panels that divide by trunk link to the search with the trunk and the times.
