---
title: Prometheus and Grafana
section: 10
status: complete
---

# Prometheus and Grafana

The collector serves its metrics on `observe.listen`, in the format of Prometheus: calls by trunk, node and tenant, what each agent reports, and the state of the collector. They are counted always, with or without alert rules. Four [dashboards for Grafana](../operations/dashboards.md) come with the product.

The metrics have no numbers, Call-IDs or addresses of calls. The [metrics reference](../reference/metrics.md) lists all of them.

## Prometheus on the same host

The collector listens on `127.0.0.1:9062`. Nothing has to be configured in Aztarn:

```yaml
scrape_configs:
  - job_name: aztarn
    static_configs:
      - targets: ["127.0.0.1:9062"]
```

## Prometheus on another host

The names of trunks and tenants can be those of your customers, so from another host they need a token. Without it, the answer has everything except what is divided by trunk or tenant.

1. Create the token and let the service read it:

   ```bash
   openssl rand -hex 32 | sudo install -m 0640 -o root -g aztarn /dev/stdin /etc/aztarn/metrics.token
   ```

2. In `collector.yaml`, listen on an internal address:

   ```yaml
   observe:
     listen: 192.0.2.20:9062
     token_file: /etc/aztarn/metrics.token
   ```

   The address needs a restart of the collector; the token only a reload.

3. Allow the port only for Prometheus in the [firewall](../security/firewall.md). The connection is not encrypted: use an internal network, or a proxy with HTTPS in front.

4. In Prometheus:

   ```yaml
   scrape_configs:
     - job_name: aztarn
       authorization:
         credentials_file: /etc/prometheus/aztarn.token
       static_configs:
         - targets: ["192.0.2.20:9062"]
   ```

To check it, with and without the token:

```bash
curl -s http://192.0.2.20:9062/metrics | grep -c aztarn_trunk_
curl -s -H "Authorization: Bearer $(sudo cat /etc/aztarn/metrics.token)" http://192.0.2.20:9062/metrics | grep -c aztarn_trunk_
```

The first one prints 0.

### Who sees the names

| `observe.names` | Names of trunks, tenants and destinations of alerts |
|---|---|
| `local` (default) | For this host without a token, and for whoever has the token |
| `token` | Only with the token |
| `off` | Nobody |

> **With a proxy on the same host, use `token`.** A proxy connects from this host, so with `local` whoever reaches the proxy looks like the host itself and gets the names.

The port of the API also has `/metrics`, always with a token of its own: see the [API guide](api-guide.md).

## What a call counts

| Metric | Counted when |
|---|---|
| `…_attempts_total` | The call begins |
| `…_ended_total`, `…_effective_total`, media, loss, jitter, MOS, duration, setup time | The call ends |
| `…_in_progress` | Now |

There is a family for everything (`aztarn_calls_`), for trunks, for nodes and for tenants. For totals use the first one: a call that enters by one trunk and leaves by another counts in both.

```text
# Attempts per second of each trunk
sum by (trunk) (rate(aztarn_trunk_attempts_total[5m]))

# ASR of the last 15 minutes, in percent
100 * sum by (trunk) (increase(aztarn_trunk_ended_total{result="answered"}[15m]))
    / sum by (trunk) (increase(aztarn_trunk_ended_total[15m]))

# Packets lost, in percent
100 * sum by (trunk) (increase(aztarn_trunk_packets_lost_total[15m]))
    / sum by (trunk) (increase(aztarn_trunk_packets_expected_total[15m]))
```

### Why a value differs from Quality

[Quality](../user-guide/quality.md) puts a call in the minute in which it **began**, and these metrics in the one in which it **ended**, because a counter can only grow. Over the same calls the counts are equal. In a short window they can differ, most of all when long calls end. Three more things to know:

- The counters begin at 0 when the collector starts. `rate` and `increase` take that into account. Calls that ended while it was stopped are not here.
- `increase` is an estimate of Prometheus from its samples, so 13 calls can show as 12.8. The exact numbers are in Aztarn.
- With few calls a percentage moves a lot. Look at the attempts beside it.

## How many series

| For each | At most |
|---|---|
| Trunk with incoming and outgoing calls | 80 series; 40 if its calls go in one direction |
| Node | 40 for its calls, and about 30 of its agent |
| Tenant | 40 |
| The collector itself | About 500 |

200 trunks in both directions, 50 nodes and 20 tenants are about 20,800 series. The limit is `observe.max_series`, 25,000 by default. Above it, what is new counts under `other`, `collector_metrics_folded_total` grows, and the screen **System** says so. Nothing is lost from the totals. To raise it, add your trunks as in the table; Prometheus needs a few KB of memory for each series.

`collector_metrics_series` tells how many there are now.

## Alert rules of Prometheus

You can write rules over these metrics in Prometheus. The [alerts of Aztarn](../administration/alerts.md) differ in what they know: the minimum number of calls, the usual value of previous weeks, findings, searches, tenants, and the link to the calls behind the value. One rule is worth having in Prometheus in any case, because the collector cannot tell it:

```yaml
groups:
  - name: aztarn
    rules:
      - alert: AztarnNotRunning
        expr: up{job="aztarn"} == 0
        for: 2m
        labels: {severity: critical}
        annotations: {summary: "The collector of Aztarn does not answer"}
```
