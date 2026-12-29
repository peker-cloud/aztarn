---
title: Grafana dashboards
section: 8
status: complete
---

# Grafana dashboards

Four dashboards come with Aztarn, in English and in Spanish. They read the metrics from Prometheus, so first [let Prometheus collect them](../integrations/prometheus-grafana.md). They need Grafana 10 or newer, no plugins, and nothing to be changed by hand.

## Import them

1. Get the files in **Alerts**, **Destinations**, under **Files for Grafana and Zabbix**. Or with a command, on any host that has the binary:

   ```bash
   aztarn collector integration-file
   aztarn collector integration-file grafana-traffic.json --url https://aztarn.example.com > grafana-traffic.json
   ```

   Without a name it lists them. `--url` is the address of Aztarn that people open. The files of the web interface have it already when `alerts.public_url` is configured.

2. In Grafana, open **Dashboards**, **New**, **Import**, and choose the file.
3. At the top of the dashboard choose the data source, if you have more than one Prometheus.

At the top there are also the trunk, tenant or node; the **Window** over which each point is calculated (15 minutes at first); and the **Address of Aztarn**, for the links.

## From a point to its calls

In a panel that is divided by trunk, select a point and then **Calls in Aztarn**. The search opens with that trunk and the time range of the dashboard. Whoever opens it signs in, and sees only the calls that they may see.

## What they show

| Dashboard | For |
|---|---|
| Traffic | How many calls there are and how they end: everything, and by trunk, tenant and node |
| Quality of a trunk | One or several trunks: results, setup time, duration and media |
| Reception | Whether the collector takes, keeps and stores what arrives, and what it uses |
| Nodes | What each agent captures and uses |

### Traffic and quality

| Panel | What it measures |
|---|---|
| Calls in progress | Calls in progress at that moment |
| Attempts in the window | Calls that began in the window |
| Attempts that ended, by result | `answered`, the class of the SIP code, or `none`: ended without a final response |
| ASR | Answered of all the attempts that ended |
| NER | Attempts that reached the person called: also busy, unanswered and rejected |
| SRD | Time from the INVITE to the first response other than 100, of answered calls. `p50` is the median; one of ten calls took longer than `p90` |
| ACD | Mean duration of the answered calls |
| One-way media, Without media | Of the answered calls whose media could be observed in both directions |
| Packet loss | Lost of the expected RTP packets, of all the calls together |
| Jitter, average; Estimated MOS, average | Mean over the calls that ended |

[How quality is measured](../concepts/quality.md) has the exact definitions, and [Why a value differs from Quality](../integrations/prometheus-grafana.md#why-a-value-differs-from-quality) what is different here.

### Reception

| Panel | What to look for |
|---|---|
| Messages received | By kind, and from agents or HEP |
| Dropped, by reason | It is empty while nothing is dropped. [Collector limits](collector-limits.md) explains each reason |
| Agents connected, Calls followed | A step down is a node or a source that stopped |
| Waiting to be written | It grows while the storage is slow or does not answer. The limit is `writeq.max_bytes` |
| Time to write | How long the storage takes for a batch |
| Free space of the storage, Stored, by type | How long the disk lasts: see [Capacity](capacity.md#disk) |
| Writes paused by the disk | 1 while nothing new is stored because of the disk limit |
| CPU, Memory | Of the collector, without the database server |
| Active alerts, not silenced | By severity |

### Nodes

| Panel | What to look for |
|---|---|
| Packets captured | By type, for each node |
| Dropped, by reason | Packets that the agent or the kernel did not keep |
| Dialogs followed, Media flows followed | What the agent has in memory |
| CPU, Memory | The load on the host of the PBX |
| Waiting to be sent to the collector | It grows while the collector cannot be reached |
| Offset of the clock | Against the collector. [Clocks and ordering](../concepts/clocks-and-ordering.md) explains why it matters |

A node that says nothing for 5 minutes disappears from these panels, so that its last values are not taken for present ones.

## Colors

The panels have no thresholds, so no value looks different from another. Only the results with an error code (4xx, 5xx, 6xx) are red, as on the pages of Aztarn. To color a panel by a value that matters to you, edit it in Grafana and set its thresholds.

To keep your changes after an upgrade, save the dashboard with another name: importing a file again replaces the one with the same identifier.
