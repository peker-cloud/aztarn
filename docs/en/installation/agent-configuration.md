---
title: Agent configuration
section: 4
status: complete
---

# Agent configuration

The agent reads one YAML file, by default `/etc/aztarn/agent.yaml`. Unknown keys are refused, so a typing error is reported instead of ignored. The full list of keys, with types, defaults and reload behavior, is generated from the code in the [configuration reference](../reference/configuration.md).

## Environment variables

Every key can be set through an environment variable: `AZTARN_AGENT_` followed by the key path in upper case, with dots replaced by underscores. The environment wins over the file. Use it for secrets, so they stay out of the file:

```bash
AZTARN_AGENT_ENROLLMENT_TOKEN=<token>
AZTARN_AGENT_HEP_DESTINATIONS_HOMER_PASSWORD=<password>
```

## Checking a file

```bash
aztarn agent --check-config --config /etc/aztarn/agent.yaml
```

The command exits with 0 when the file is valid, and with 2 otherwise, listing each error with its key path (AZ-1040 invalid, AZ-1041 out of range). `--no-system` skips the checks that look at the host, such as whether the interfaces exist.

## What to set

- **Where to send**: `collector.addresses` is an ordered failover list. The agent connects to the first that answers.
- **What to capture**: `capture.interfaces`, `capture.sip.ports`, `capture.sip.ws_ports` and `capture.rtp.port_ranges`. Ports outside these lists are filtered in the kernel and never reach the agent.
- **What to leave out**: `capture.exclude` and `capture.include` take rules with `cidr`, `port` and `vlan`:

```yaml
capture:
  exclude:
    - {cidr: 192.0.2.0/24}
    - {port: 5080}
```

- **SIP outside calls**: `sip.non_invite.mode` is `summary` (count by source, method and transport), `sample` (forward one message in `sample_every`) or `full` (forward all).
- **Timeouts**: `dialog.timeouts.*` close dialogs that receive no media, exceed a session timer, run too long or are never answered.
- **Instructions**: on-demand capture and live listening are off until `instructions.capture.enabled` or `instructions.live.enabled` is set, with their own duration, size and count caps.
- **HEP outputs**: `hep.destinations` lists optional HEP v3 destinations, each with `name`, `address`, `transport` (`udp`, `tcp` or `tls`), `node_id`, `password`, `ca_file`, `queue_bytes` and `send` (`sip`, `rtcp`).
- **Bounds**: `limits.*`, `queue.max_bytes` and the other sizes are described in [Agent limits](../operations/agent-limits.md).

## Reloading

`systemctl reload aztarn-agent` (or `SIGHUP`) reads the file again. Keys marked `SIGHUP` in the reference apply between two packet blocks, so every packet sees either the old values or the new ones. A change to the ports, ranges, rules or fragment handling rebuilds and re-attaches the kernel filter. Keys marked `restart` keep their running value; each one that changed is logged with AZ-1042 until the next restart. An invalid file changes nothing and is logged.
