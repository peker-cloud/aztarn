---
title: Agent troubleshooting
section: 8
status: complete
---

# Agent troubleshooting

Start with the agent's own view: it shows the connection, the capture per interface, the tables and the drops.

```bash
aztarn agent status
```

The agent's log is in the journal, one JSON object per line, and every error carries an AZ code. The [error code reference](../reference/error-codes.md) explains each code and what to check.

```bash
journalctl -u aztarn-agent --since "1 hour ago"
```

## No data at the collector

Check in this order:

1. **The agent is running and enrolled.** `aztarn agent status` exits with 5 (AZ-1050) when the agent is not running. `Enrollment: rejected` means the collector refused the certificate (AZ-1013): the node was removed or its certificate revoked; enroll it again with a new token.
2. **The connection.** `Connection` shows `connected` with the collector address. `backoff` or `connecting` with a last error code points to the network path or to TLS: check that the node reaches `collector.addresses` and that `collector.server_name` matches the collector certificate. `idle` with AZ-1021 means the agent and the collector share no protocol version; the offered versions are listed.
3. **The capture.** Each interface shows `up` and its packet rates. `down` with AZ-1002 means the interface does not exist or is down; the agent retries. Rates of zero with traffic present usually mean the ports do not match: compare `capture.sip.ports` and `capture.rtp.port_ranges` with the traffic, for example with `tcpdump -ni eth0 port 5060` on the node.
4. **The filters.** `capture.exclude` and `capture.include` rules apply in the kernel; a rule that is too wide removes the traffic before the agent sees it.

## Drops

`aztarn agent status` lists drops by reason. Each reason has a bound and a key in [Agent limits](agent-limits.md).

- **Kernel ring drops** (`kernel_drops_total`): the agent did not read the ring fast enough. Look at the agent's CPU in the status view; raise `capture.ring.blocks` or `capture.ring.block_bytes`, or `limits.max_procs` on a node with very high packet rates.
- **Queue full**: the collector was unreachable or slow for longer than the queue holds. The status view shows the age of the oldest queued batch. Raise `queue.max_bytes` to hold longer outages.
- **Table full** and **evicted**: more simultaneous dialogs or flows than the limits. Raise `limits.dialogs` or `limits.flows` (restart needed).
- **Message too large**: SIP messages above `sip.max_message_bytes`.

## Clock warnings

- **AZ-1060, host clock not synchronized**: the kernel reports that the clock is not disciplined. Timestamps from this node can drift from other nodes. Check the time service on the node (`timedatectl`, `chronyc tracking`). The collector still measures the offset to the node and uses it to order events.
- **AZ-1061, host clock step**: the host clock jumped, for example after the time service corrected a large offset. The step and its size are reported to the collector. Repeated steps usually mean two time services are adjusting the same clock.

The status view shows the synchronization state, the estimated error, the offset to the collector and the last step.

## Kernel too old

**AZ-1001** means the kernel is older than 3.2, which lacks the packet ring the agent needs. The agent exits with code 3. Send HEP from that node with heplify or the PBX's own HEP support instead.

## Collecting a diagnostic bundle

```bash
aztarn agent status --diag > agent-diag.json
```

The bundle holds the status, the effective configuration with secrets removed, the version, the kernel, the process capabilities and the last 100 log lines. It never contains the enrollment token, HEP passwords or key material.
