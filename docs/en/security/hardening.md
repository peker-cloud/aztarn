---
title: Hardening guide
section: 9
status: stub
---

# Hardening guide

Hardened containers, units and the privileges of the collector are written with specification 011. The agent has its own page, [Agent hardening](agent-hardening.md).

## The API

The API answers with numbers, addresses and complete SIP messages. In order of effect:

1. **Leave it on the host if you can.** `api.listen` is `127.0.0.1:9063` by default, and an SSH tunnel reaches it. If nothing uses it, `api.enabled: false` closes it.
2. **Encrypt it** when you open it: [with a certificate or behind a proxy](../installation/collector-configuration.md#open-the-api-to-the-network).
3. **Limit who reaches it** with the [firewall](firewall.md#the-api).
4. **One token per program**, with only the permissions that it needs. `calls.view` does not show raw SIP. `--node` limits the calls, and `--ttl` the time.
5. **Keep tokens out of files that others read** and out of command lines, where every user of the host sees them. The [API guide](../integrations/api-guide.md#create-a-token) shows how.
6. **Revoke** what is no longer used. `LAST USE` in the list tells you.
7. **Look at the [access record](audit-log.md#access-record)** and at `collector_api_refused_total`.

```bash
sudo aztarn collector status
sudo aztarn collector api-token list
```

The first one shows the address, whether the collector encrypts, until when the certificate is valid, and how many tokens are valid.

The limits of requests, connections, streams and searches in `api` and `search` bound what one token can take from the server. Raise them only for a program that needs it.
