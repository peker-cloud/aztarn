# Quickstart: Validate Alerts and Integrations

Every section states what must be true afterwards. Contracts: [contracts/](./contracts/). Run on Linux from the repository root.

## 1. Without a collector

```bash
make test SUITES=unit RUN='Alert|Silence|Destination|Series|Dashboard|Schedule'
```

Expected: each rule type starts, recovers, waits for calls and survives a restart with a simulated clock; each query of the dashboards names metrics that exist.

## 2. A new installation (SC-010, SC-011)

Start a standalone collector without `alerts` in its configuration. Expected: `/alerts` says that nothing is evaluated; the engine takes no memory; `ss -tnp` shows no connection to another host. Open the setup, leave out one rule, confirm. Expected: under 1 minute, and the audit names each rule.

## 3. One-way media on a trunk (SC-001, SC-007)

Enable the first template with a window of 1 minute, duration 1 minute and 10 calls, and a webhook to `go run ./tools/alerts-lab`, which writes what arrives. Replay calls on four trunks, with one-way media on one.

| Look at | Must be true |
|---|---|
| `/alerts` | One alert, on that trunk, with value, threshold and number of calls |
| The receiver | One notification, signature verified, no numbers |
| The link | A search with as many calls as the first number of "6 of 125 calls" |
| After replaying correct calls | One end, "recovered", with the same alert ID |
| `/alerts/history` | Start, end, highest value, two deliveries |

## 4. Restart and silent destination (SC-004, SC-005)

Stop the receiver, start and end alerts, restart the collector, start the receiver. Expected: it gets what fires now and the end of what it knew, no change twice with another identifier, and the other destinations had no delay.

## 5. Blind spots

Stop an agent, stop the database, fill the disk limit, with the group of rules enabled. Expected: an alert for each, delivered also without the database, and its end. Restart the collector: no node is reported as silent.

## 6. Silences and schedule

Silence the trunk for 5 minutes during a degradation. Expected: nothing is sent; at the end of the silence the start is, with its real time. Give the rule a schedule that ends now: the alert ends as "outside its schedule".

## 7. Two customers (SC-009)

`make test SUITES=security`. By hand: with a destination reserved for tenant A, a rule on everything is refused (AZ-1804); a person of A sees only their alerts and their number.

## 8. Metrics (SC-003)

```bash
curl -s http://127.0.0.1:9062/metrics | grep aztarn_trunk_ | head
curl -s -H 'X-Forwarded-For: 192.0.2.1' http://127.0.0.1:9062/metrics | grep -c aztarn_trunk_   # 0
```

With 200 trunks and 50 nodes: under 25,000 series, under 1 second.

## 9. The real tools

`go test -tags alertslab ./tools/alerts-lab -run NAME`, with `Alertmanager`, `Zabbix60`, `Zabbix80` and `Prometheus` (with Grafana), one at a time. Expected: alerts start and end in each one; the template is imported in both versions of Zabbix; each panel has data. Each one removes its containers.

## 10. Load (SC-002, SC-008)

```bash
make bench PROFILE=alerts
make test SUITES=integration RUN='AlertWeek'
```

Expected: an evaluation of 100 rules × 200 trunks under 50 ms, no drops at the sustained load, and seven simulated days without an alert.
