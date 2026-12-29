---
title: Alerts and destinations
section: 7
status: complete
---

# Alerts and destinations

An alert compares a measurement with a threshold that you set, and says so in the web interface and in the tools that you already use: Alertmanager, Zabbix or any program that takes a webhook. It reports what was measured, over how many calls, and a link to them. It does not name a cause, and it changes nothing.

After the installation no rule is enabled and nothing is sent anywhere.

![The active alerts, with what each one measured against its threshold](../images/alerts.png)

## Begin with the alerts about Aztarn

These rules look at the collector and its nodes: a node that sends no data, a disk that fills up, data that was dropped. Their thresholds do not depend on your traffic, so they are enabled together.

1. Open **Alerts** and select **Choose the rules about Aztarn**.
2. Each rule shows its threshold. All are chosen: clear the ones that you do not want.
3. Choose the destinations, or none. Without one, the alerts show only on these pages.
4. Select **Enable the chosen rules**.

![The rules about Aztarn, before they are enabled](../images/alerts-setup.png)

They are rules like any other afterwards. Change or disable them in **Alert rules**.

You need `alerts.manage` for this, which the administrator role has, and an account without limits.

## An example about calls

You want to know when more than 3 % of the calls of a trunk have media in only one direction.

1. Open **Alerts**, **Alert rules**, and under **About calls** choose the template of one-way media, or **New rule**.
2. **When it alerts**: a warning at 3 %, and critical at 10 %.
3. **Window**: 5 minutes. The value covers the calls that ended in the last 5 minutes.
4. **For**: 5 minutes. The value has to stay above the threshold that long.
5. **One alert**: for each trunk. Each trunk has a value and an alert of its own.
6. **Calls at least**: 50. With fewer calls in the window the value is not compared.
7. Select **Preview**. It lists the alerts that this rule would have had in the last days. Nothing is saved or sent.
8. Choose the destinations, and save.

![The form of a rule, with its preview](../images/alert-rule.png)

The alert then reads:

```text
One-way media 4.8% (threshold 3%) on trunk carrier-a, 6 of 125 calls in 5 min
```

**6** is a link to those six calls. Whoever may see them reads the numbers there; the alert has none.

The values of the templates are a starting point, not a recommendation. A trunk to a call center and one to mobile phones have different usual values: preview the rule with your own calls first.

## What a rule can measure

| Measurement | Example | Basis |
|---|---|---|
| A metric: ASR, NER, SER, SEER, ACD, MOS, ineffective attempts, one-way media, calls without media, packet loss, setup time, jitter | NER below 90 % by trunk | Calls that ended |
| Attempts | More than 500 attempts in 5 minutes from one trunk | Attempts that began |
| Calls in progress | More than 28 simultaneous calls on a trunk of 30 channels | Now |
| SIP codes, as a number or a percentage | More than 10 % of `5xx` by trunk | Calls that ended |
| Findings, of one rule of the analysis or of any | More than 5 calls with a finding of severity warning | Calls that ended |
| Media of calls in progress | More than 10 calls in progress with one-way media | Now |
| Change against the window before | Attempts 50 % below those of the 15 minutes before | That of the value |
| Change against previous weeks | ASR 30 % below that of the same hour of the last four weeks | That of the value |
| Attempts above the usual to a destination group | Three times the usual attempts to a group, and at least 50 | Attempts that began |
| No calls where there usually are | None in 15 minutes, where previous weeks had 20 | Attempts that began |

And about Aztarn itself:

| Measurement | Alerts while |
|---|---|
| Node without data | An agent or HEP source sent nothing for 5 minutes. Leave out those that are often quiet |
| Clock offset of a node | It is above 100 ms |
| Packets dropped by an agent, data dropped by the collector | Something was dropped in the window |
| Write queue | It is above 80 % |
| Storage without writes, writes paused by the disk limit | They are |
| Free disk space | It is below 15 % |
| Maintenance of the storage, days not archived | The last maintenance failed or is overdue; a day could not be archived |
| Certificate of the API | It ends in less than 14 days, or cannot be used |
| Connection to a platform, login provider, destination of alerts | One of them does not answer |
| Record of the audit altered | One was found altered |

What you do not use, such as an archive, shows as "Does not apply here".

### The basis of a value

A rule about results or media counts a call **when it ends**. [Quality](../user-guide/quality.md) counts it in the minute in which it **began**. The formulas are the same, but the same five minutes can show different values. In the last minutes, only the calls that ended quickly have ended, and those are mostly the ones without an answer; counting by the end avoids an alert each time that this happens. Each screen says which basis it uses.

### When it is not compared

The page of the rules says why a rule has no result now:

| State | Meaning |
|---|---|
| Collecting data | The rule, or the collector, began less than one window ago |
| Too few calls to compare | Fewer than **Calls at least**. One failed call of two is 50 %, and says little |
| Outside its schedule | It says when it is evaluated again |
| Not evaluated | A trunk or node of the rule does not exist, there are not enough previous weeks, the storage does not answer, or the memory limit was reached |

An empty list of alerts therefore also says how many rules were evaluated and how many were not.

![The rules with their present values and states](../images/alert-rules.png)

## Thresholds and times

- A value equal to the threshold does not cross it.
- With two thresholds, the alert begins with one severity and can go up or down.
- **For** is how long the value has to stay on that side before the alert begins, and **Ends after** how long it has to be back before it ends. Both are 5 minutes unless you change them. They keep a value that moves around the threshold from starting an alert each minute.
- With a window of 5 minutes and 5 minutes of **For**, an alert begins 5 to 10 minutes after the change. Shorten both to know earlier, at the cost of more alerts that end by themselves.
- Averages, percentages and percentiles need a minimum number of calls. Without one, ASR and NER move a lot at night. A **number** of calls has no minimum.

## Only for some calls

**Only for** limits a rule to trunks, nodes, tenants or destination groups. Or give it a **search**, with the same words as in [Search](../user-guide/search.md):

```text
to:0800* node:edge-a
```

The rule keeps the text: changing a saved search does not change it. The search is evaluated on each call when it ends, so it works with measurements of calls that ended, and not with previous weeks.

## Schedule

A rule without a schedule is always evaluated. With one, only in those hours: for example Monday to Friday from 08:00 to 20:00 in `America/Montevideo`. If the end is before the beginning, it goes on to the next day. An alert that is active when the schedule ends, ends with that reason.

For the drop of calls at night, a schedule is usually simpler than a lower threshold.

## Preview

The preview computes the rule over the last 7 days, or up to 30, and lists the alerts that it would have had. It uses the minimum number of calls, both durations and the schedule, and does not know about silences.

It is an approximation. The stored statistics count calls by their start, and beyond one day the preview goes in steps of 15 minutes. Three kinds of rules have none, because the statistics do not have what they look at: those with a search, those about calls in progress, and those about Aztarn itself.

## Silences

A silence stops the notifications for some time. The alerts still show, apart, and stay in the history. Use one for planned work.

![A silence for a trunk during planned work](../images/alerts-silences.png)

1. Select **Silence…** on an alert, or **Silences**, **New silence**.
2. Choose what it covers: rules, trunks, nodes, tenants, severities. An alert has to match **all** the lists where something is chosen.
3. Choose 1, 2, 4 or 8 hours, or write until when. **Start later** plans it.
4. Write the reason. It is required, and everybody who sees the silence reads it.

A silence lasts at most 30 days and always ends by itself. **End now** ends it before. If the alert is still active when the silence ends, it is notified then. If it ended meanwhile, nobody is told of an alert that they did not know.

You need `alerts.silence`, which the operator, listener and administrator roles have. Somebody with [limits](tenants.md#what-a-limit-does) can silence only alerts about their own tenants, trunks and nodes. Who made a silence, who ended it and why is in the [audit](../security/audit-log.md).

## Reminders

A destination gets the beginning of an alert, a change of its severity and its end. With **Remind every (hours)**, a webhook also gets a reminder while the alert goes on. Alertmanager and Zabbix repeat by themselves: configure it there. A silenced alert has no reminders.

## History

**Alert history** has the alerts that ended, with their first, highest and last value, the reason why they ended, the silences that covered them, and what each destination answered. It is kept for 90 days (`storage.retention.alerts`) and at most 256 MiB (`alerts.history_max_bytes`). An alert that ended and that a destination does not know of yet also shows there.

| It ended because | |
|---|---|
| The value came back within the threshold | |
| There were too few calls to measure | For at least 30 minutes, or two windows if that is longer |
| Its rule was changed, disabled or deleted | What it measures, its thresholds or its limits changed |
| What it was about was removed | The trunk, node or tenant does not exist any more |
| The schedule of its rule ended | |
| A backup was restored | |

A restart of the collector repeats no notification and ends no alert. The rules about calls wait for one whole window and say from when they evaluate.

## Destinations

The address and the secret of a destination are in the configuration of the collector; the rules that use it are chosen in the web interface. [Alertmanager, Zabbix and webhooks](../integrations/alerting.md) explains each kind.

```yaml
alerts:
  public_url: https://aztarn.example.com
  destinations:
    - name: chat
      kind: webhook
      url: https://hooks.example.com/aztarn
      secret_file: /etc/aztarn/webhook.secret
```

```bash
sudo systemctl reload aztarn-collector
sudo aztarn collector alerts test chat
```

`public_url` is the address that people open: the links of the notifications begin with it. Without it they have no link.

**Destinations** shows whether each one answers, its last error, what waits in its queue, and the rules that use it. **Send a test** sends a message marked as a test.

- A destination that does not answer delays neither the others nor the reception of calls. After three failed attempts its queue is emptied and it is tried again, at most every 5 minutes. When it answers it gets the **present** state, not each change that it missed.
- With the rule **Destination of alerts**, the others are told that one does not answer.
- A rule that uses a destination that the configuration no longer has goes on, and the page says so.

### Reserved for some tenants

With `tenants`, a destination gets only alerts about those customers:

```yaml
    - name: acme
      kind: webhook
      url: https://hooks.example.net/acme
      secret_file: /etc/aztarn/acme.secret
      tenants: [acme]
```

A rule can use it only when it is limited to those tenants, or to trunks of theirs. Any other is refused when it is saved (AZ-1804), and so is one with a search, because a search cannot tell whose calls it will find. If the trunk moves to another customer later, the destination gets nothing more about it. See [Tenants](tenants.md#alerts-of-each-tenant).

## Know when Aztarn stops

The collector cannot tell that it is not running. Another tool has to notice that something stopped arriving. Choose one:

| With | How |
|---|---|
| Any destination | `running_signal: true` sends "Aztarn is running" each minute. Alert in that tool when it is missing for 5 minutes |
| Zabbix | The template has a trigger for 5 minutes without data, disabled at first: enable it |
| Prometheus | A rule on `up == 0` for the job that reads the metrics |
| An uptime check | `GET /healthz` on `observe.listen`, from the same host |

[Monitoring Aztarn itself](../operations/monitoring.md#know-that-it-runs) has the examples.

## With commands and the API

```bash
sudo aztarn collector alerts list
sudo aztarn collector alerts list --json
sudo aztarn collector alerts test chat
```

Everything on these pages is also in the [API](../reference/api.md), under `/api/v1/alerts`. `aztarn collector status` shows the rules by state, the active alerts and the destinations.

## Limits

There can be 500 rules, 50 of them with a search; 100 active alerts of one rule, and 2,000 in all. Above that, one alert says how many are missing. [Collector limits](../operations/collector-limits.md) has the whole list and [Capacity](../operations/capacity.md#alerts-and-metrics) what they use.
