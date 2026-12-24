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

## The web interface

It uses the address, the certificate and the limits of the API. If nobody uses it, `ui.enabled: false` turns it off.

- **One token per person**, never a shared one: the [access record](audit-log.md#access-record) names the token, and revoking it signs out only that person. See [A token for a person](../administration/sso-and-tokens.md#a-token-for-a-person).
- **Sessions**: the browser keeps a cookie that scripts cannot read and that other sites cannot use. The collector keeps only its hash. Shorten `ui.session_idle` where people share computers.
- **A monitoring screen** stays signed in without a limit of time. Whoever stands in front of it sees numbers and addresses. It opens only the live panel, but give it a token of its own with `calls.view` and nothing else, limited to nodes if that is enough.
- **Addresses have what was searched**: `/search?q=from:5550100` stays in the history of the browser and in the access log of a reverse proxy. Treat that log like the access record: limit who reads it and how long it is kept, or leave the query out. In nginx, a `log_format` with `$uri` in place of `$request` does it.
- **Another site** cannot make the browser of a person change something here: such a request is refused (AZ-1401) and counted in `collector_api_refused_total{reason="site"}`. Behind a proxy, keep the `Host` header that the browser sent; otherwise older browsers are refused.
