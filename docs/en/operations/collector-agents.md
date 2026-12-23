---
title: "Agents: enrollment and status"
section: 8
status: complete
---

# Agents: enrollment and status

Each agent has its own certificate, issued by the collector's internal CA in exchange for a single-use token. The commands of this page talk to the running collector through its admin socket. `status` is for root and members of `admin.group`; tokens and agents are for root only.

## Enroll an agent

On the collector, create a token:

```bash
sudo aztarn collector token create --node edge-1
```

The token is printed once and is not stored: the collector keeps only a hash of its secret.

| Option | Default | Meaning |
|---|---|---|
| `--node` | Assigned at enrollment | The node ID the certificate will carry |
| `--ttl` | `agents.token_ttl` (24 h) | From 1 minute to 30 days |
| `--address` | First `agents.server_names` entry and the `agents.listen` port | The address written into the token |

On the node, use the token as described in [Install the agent](../installation/agent.md). The agent creates its key locally and checks the collector against the CA fingerprint in the token.

At most 1,000 unused tokens can exist (AZ-1112). Create a token for each agent when you need it.

## List agents

```bash
sudo aztarn collector agent list
sudo aztarn collector agent list --json
```

The list shows each node with its connection, the expiry of its certificate, whether it is revoked, and when its last data arrived.

| State | Meaning |
|---|---|
| connected | The agent has an open session |
| disconnected | Enrolled, without a session |
| revoked | Its certificate is no longer accepted |

Certificates are valid for `agents.cert_validity` (90 days) and agents renew them by themselves after two thirds of that time. An agent that was off until its certificate expired needs a new token.

## Revoke an agent

```bash
sudo aztarn collector agent revoke edge-1
```

The session closes within 60 seconds, and the agent is refused from then on (AZ-1013). To let the node return, create a new token and enroll it again.

## Two sessions with one ID

When a second session arrives with the ID of a connected node, it replaces the first and an AZ-1180 event is recorded. One event is usually the agent reconnecting before the collector noticed that the old connection was gone. Repeated events mean that two hosts use the same identity directory, for example after a virtual machine was cloned: revoke the node and enroll each host with its own token.

## Collector status

```bash
aztarn collector status
aztarn collector status --json
```

The view shows whether the collector is ready and which condition is not met, the agents, the active calls with their cap, the write queue, the storage, the API with its certificate and valid tokens, the HEP nodes and the recent events. An event states the measured value and its threshold.

| Condition | Meaning |
|---|---|
| `sink` | Storage does not accept writes |
| `write_queue` | The write queue is above `observe.ready_queue_pct` |
| `agent_listener` | The agent port is not open |
| `storage_paused` | The free space or the size of the stored data reached its limit, and writes are paused |

The same conditions are served by `/readyz` on `observe.listen`, with 503 while one of them is not met.

## Audit

Creating a token, revoking an agent and reloading the configuration are written to `state.dir/audit/`, with the user, the target and the result. Each record holds the hash of the previous one, so a changed or missing record is detected; `aztarn collector status --diag` reports the check.

An action whose record cannot be written is refused (AZ-1152). The files are never deleted by the collector: at 16 files of 16 MiB it refuses new actions until you archive the oldest files elsewhere.
