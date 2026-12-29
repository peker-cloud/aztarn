---
title: Nodes and enrollment
section: 7
status: complete
---

# Nodes and enrollment

A node is an agent or a HEP source that sends data to the collector. The screen **Nodes** lists them, adds them and revokes them. The screen **System** shows the state of the collector. The commands on the server do the same: see [Agents: enrollment and status](../operations/collector-agents.md).

## Who can do it

| Action | Permission |
|---|---|
| See the nodes | `calls.view`. With a [limit](tenants.md#what-a-limit-does) by nodes, only those |
| Add an agent, prepare a HEP source, revoke | `nodes.manage`, without a limit to nodes |
| See the state of the system and its notices | `settings.manage`, without a limit to nodes |

What a person cannot do is not offered, and the collector refuses it when asked directly. A monitoring screen has none of these pages.

## The list

![Two agents and a HEP source in the list of nodes](../images/nodes.png)

| Column | Meaning |
|---|---|
| Input | Agent or HEP, and how the node is authenticated: a certificate, a key, or nothing |
| State | An agent is connected, disconnected or revoked. A HEP source is receiving, or idle after five minutes without a packet |
| Last data | When the last data arrived |
| Clock offset | How far the clock of the node is, and whether the agent measured it or the collector estimated it. See [Clock correction](../overview/collector.md#clock-correction) |
| Dropped by the node | What the agent dropped since it started, by reason, with the names of its [metrics](../reference/metrics.md) |
| Certificate valid until | Agents renew it by themselves |

## Add an agent

1. [Install the package](../installation/agent.md) on the server of the agent.
2. In **Nodes**, open **Add an agent**. The name of the node is optional: with one, only that name can use the token.
3. Check the address of the collector. It is the first of `agents.server_names`, and the server of the agent must reach it.
4. Choose how long the token is valid, and create it.
5. Run the command of the page on the server of the agent:

```bash
sudo aztarn agent enroll --collector collector.example.com:9060 --token TOKEN
```

The token is shown this once, and one agent can use it once. If you lose it, create another one: the first one expires by itself. The audit has the ID of the token and who created it, not the token.

## Prepare a HEP source

HEP sources are in the configuration of the collector, so the page creates nothing. **Prepare a HEP source** writes what to do, in order:

![The steps for a HEP source, with its key](../images/hep-source.png)

1. The command that stores the key on the collector.
2. The lines for `collector.yaml`, and whether they need a reload or a restart.
3. The command of heplify for the source, or the values for another program.

Your browser makes the key. It is not sent to the collector and is not in the address of the page, so it is shown only while the page is open. Reloading makes another key: copy both commands from the same page. Without JavaScript the page has `KEY` where you write one.

[HEP sources](../installation/hep-sources.md) explains each value, the transports and the sources without a key.

## Revoke an agent

**Revoke** asks first, with the name of the node. Then its session ends, its certificate is refused, and the audit records who did it. What the node sent stays stored. To connect it again, enroll it with a new token.

To end a HEP source, remove its entry from `hep.sources` and reload the collector.

## The state of the system

**System** shows the collector, its storage and the latest 200 events: what was measured, next to its threshold and with its [code](../reference/error-codes.md). Events are kept in memory since the collector started; the log has them all.

![The state of the collector and its latest events](../images/system.png)

These notices appear on every screen of a person with `settings.manage`, with a link to the detail:

| Notice | While |
|---|---|
| Writes to the storage are paused | A limit of `storage.disk` is reached |
| The storage does not accept writes | The last write failed; the calls that end wait in the write queue |
| End of the certificate of the API | From 14 days before |
| The new certificate files cannot be used | The earlier certificate stays in use |
| Data was dropped, or deleted before its time | 24 hours after the last event |

[Collector troubleshooting](../operations/collector-troubleshooting.md) has the steps for each.
