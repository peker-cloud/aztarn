---
title: Agent hardening
section: 9
status: complete
---

# Agent hardening

The agent runs on nodes that carry production voice traffic, so it is built to need little and accept nothing from the network.

## No inbound surface

- The agent opens no listening port on the network. Its only connection is outbound, to the collector, with TLS 1.3 and mutual certificates.
- The status socket is a Unix socket on the node, readable only by root and the members of `status.group`.
- The collector can send only a closed set of instructions: start or stop an on-demand capture or live listening for a call, within the caps the operator configured on the node. Both are off by default. There is no message to run a program, read a file, change the configuration or replace the binary.

## Least privilege

At start the agent:

1. checks the kernel version;
2. opens the packet sockets and the status socket;
3. switches to the `run.user` user when started as root;
4. keeps only `CAP_NET_RAW`, clears the inheritable and ambient capability sets, removes every other capability from the bounding set, and sets `no_new_privs`.

`CAP_NET_RAW` stays so a socket can be opened again when an interface is removed and created again. The log line `privileges` at start records the user and the capability state, and `aztarn agent status --diag` shows the capability sets of the running process.

## Systemd settings

The unit in [Installation](../installation/agent.md#run-as-a-service) runs the agent as `aztarn` with `CAP_NET_RAW` only. These settings can be added to restrict it further:

```ini
[Service]
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/aztarn/agent
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_PACKET AF_NETLINK
SystemCallArchitectures=native
LockPersonality=true
MemoryDenyWriteExecute=true
```

`/var/lib/aztarn/agent` is written only at enrollment and certificate renewal.

## Files and secrets

- `identity.dir` holds the private key, which is generated on the node and never leaves it. The directory is 0700 and the files 0600; the agent refuses files with wider permissions (AZ-1015).
- The enrollment token is single use. Pass it through `AZTARN_AGENT_ENROLLMENT_TOKEN`, and HEP passwords through their environment variables, so they stay out of the configuration file.
- The diagnostic bundle and the status never contain the token, HEP passwords or key material.

## Resource caps

The agent bounds its own memory (`limits.memory_soft`, every table and queue has a cap) and uses one CPU by default (`limits.max_procs`). The unit's `MemoryMax` and `CPUQuota` add a hard cap from the system, so the agent can never take resources from the voice services on the node.
