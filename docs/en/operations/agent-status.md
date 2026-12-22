---
title: Agent status
section: 8
status: complete
---

# Agent status

`aztarn agent status` asks the running agent for its state over a local socket. It works without the collector and without network access, which makes it the first thing to run on a node.

```bash
aztarn agent status
aztarn agent status --json
aztarn agent status --diag > agent-diag.json
```

## Who can read it

The socket is `status.socket` (default `/run/aztarn/agent.sock`), with mode 0660 and the group `status.group` (default `aztarn`). Only root and members of that group can connect. The agent also checks the connecting process with `SO_PEERCRED`, so a socket with a wrong mode still refuses other users. To let an operator read the status without root:

```bash
sudo usermod -aG aztarn alice
```

## What it shows

- **Identity**: version, node ID, boot ID, uptime and enrollment state (`enrolled`, `unenrolled` or `rejected`).
- **Connection**: state (`connected`, `connecting`, `backoff` or `idle`), the collector address in use and its position in the failover list, the protocol version, since when the connection is up, and the last error code.
- **Capture**: per interface, its state, whether it is in promiscuous mode, the SIP, RTP and RTCP packet rates, and kernel ring drops.
- **Tables**: dialogs, flows, candidates, full-length entries and TCP streams, each as used and cap.
- **Queue**: bytes and batches waiting or not yet acknowledged, the cap, and the age of the oldest batch.
- **Drops**: by reason.
- **Clock**: synchronization state, estimated error, offset to the collector and the last step.
- **Instructions**: whether capture and live listening are enabled, and how many are active.
- **HEP outputs**: per destination, its state with sent, dropped and error counts.
- **Resources**: the agent's CPU as a percentage of one core, its resident memory and the heap soft limit.

A value the agent does not know yet, such as the clock offset before the first probe, is shown as unknown, never as zero.

## JSON

`--json` prints the same state as one JSON object, for scripts and monitoring. The field names are stable and never translated. Example, shortened:

```json
{"v": 1, "enrollment": "enrolled", "connection": {"state": "connected", "collector": "collector.example.com:4433"}, "queue": {"bytes": 0, "max_bytes": 8388608, "batches": 0}}
```

## Exit codes

| Code | Meaning |
|---|---|
| 0 | The state was printed |
| 5 | The agent is not running or the socket is missing (AZ-1050) |
| 6 | Permission denied on the socket (AZ-1051) |
