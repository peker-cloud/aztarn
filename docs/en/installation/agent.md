---
title: Agent
section: 4
status: complete
---

# Agent

The agent is the `aztarn` binary started as `aztarn agent run`. It needs Linux 3.2 or later and the `CAP_NET_RAW` capability; it needs no other privilege and opens no listening port on the network.

## Requirements

- Linux kernel 3.2 or later (`TPACKET_V3`). On older kernels the agent refuses to start with AZ-1001; send HEP from that node instead.
- Outbound TCP from the node to the collector port.
- The interfaces that carry SIP and RTP. On a mirror port, set `capture.promiscuous: true`.

## Install the binary and the service user

```bash
sudo install -m 0755 aztarn /usr/local/bin/aztarn
sudo useradd --system --no-create-home --shell /usr/sbin/nologin aztarn
sudo install -d -m 0750 -o root -g aztarn /etc/aztarn
sudo install -d -m 0700 -o aztarn -g aztarn /var/lib/aztarn/agent
```

## Configure

Write `/etc/aztarn/agent.yaml` with at least the collector and the interfaces:

```yaml
collector:
  addresses: ["collector.example.com:4433"]
capture:
  interfaces: [eth0]
  sip:
    ports: [5060]
  rtp:
    port_ranges: ["10000-20000"]
```

Check it before starting:

```bash
aztarn agent --check-config --config /etc/aztarn/agent.yaml
```

Every key is described in [Agent configuration](agent-configuration.md) and in the [configuration reference](../reference/configuration.md).

## Enroll

The collector administrator issues a one-time enrollment token. The agent generates its key on the node, sends a certificate request with the token, and checks the collector's certificate against the CA fingerprint carried in the token. The key never leaves the node.

Either enroll once by hand:

```bash
sudo -u aztarn aztarn agent enroll --collector collector.example.com:4433 --token "$TOKEN" --config /etc/aztarn/agent.yaml
```

or give the token to the service through its environment, and the first `aztarn agent run` enrolls before it starts capturing:

```bash
AZTARN_AGENT_ENROLLMENT_TOKEN=<token>
```

Enrollment writes `agent.key`, `agent.crt` and `ca.crt` to `identity.dir` (default `/var/lib/aztarn/agent`) with mode 0600. The command prints the node ID. Token errors are reported with AZ-1010 (expired), AZ-1011 (already used), AZ-1012 (unknown) and AZ-1014 (the collector's CA does not match the token).

## Run as a service

A systemd unit gives the agent `CAP_NET_RAW` as the `aztarn` user and caps its resources:

```ini
[Unit]
Description=Aztarn capture agent
After=network-online.target
Wants=network-online.target

[Service]
User=aztarn
Group=aztarn
EnvironmentFile=-/etc/aztarn/agent.env
ExecStart=/usr/local/bin/aztarn agent run --config /etc/aztarn/agent.yaml
ExecReload=/bin/kill -HUP $MAINPID
AmbientCapabilities=CAP_NET_RAW
CapabilityBoundingSet=CAP_NET_RAW
NoNewPrivileges=true
RuntimeDirectory=aztarn
MemoryMax=64M
CPUQuota=50%
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now aztarn-agent
aztarn agent status
```

`aztarn agent status` shows the enrollment state, the collector connection and the capture per interface; see [Agent status](../operations/agent-status.md).
