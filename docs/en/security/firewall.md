---
title: Firewall guide
section: 9
status: stub
---

# Firewall guide

The agent opens no port. The collector opens these, and the rest of this page is about them:

| Port | Who needs it | Protected by |
|---|---|---|
| TCP 9060 | Agents | TLS 1.3 with a certificate of the internal authority |
| TCP 9062 | Your monitoring, from the same host by default | Nothing: do not open it to others |
| TCP 9063 | Programs that use the API, from the same host by default | A token, and encryption outside the host |
| HEP, closed by default | The declared sources | Their address and, if configured, a key |

More examples, with iptables and for containers, arrive with specification 011.

## The API

A firewall is the second barrier of the API; its [certificate or proxy](../installation/collector-configuration.md#open-the-api-to-the-network) and the token are the first. With a proxy on the same host, open the port of the proxy and not 9063.

This file for nftables lets agents reach 9060 and a network of clients reach 9063. Everybody else gets no answer from the ports of Aztarn, and other ports stay as they were. The rules are for IPv4: over IPv6 these ports are closed to all.

```text
table inet aztarn {
    set agents {
        type ipv4_addr
        flags interval
        elements = { 192.0.2.0/24 }
    }
    set api_clients {
        type ipv4_addr
        flags interval
        elements = { 198.51.100.0/24 }
    }
    chain input {
        type filter hook input priority 0; policy accept;
        iifname "lo" accept
        tcp dport 9060 ip saddr @agents accept
        tcp dport 9063 ip saddr @api_clients accept
        tcp dport { 9060, 9062, 9063 } drop
    }
}
```

Save it as `/etc/nftables.d/aztarn.nft`, check it and load it:

```bash
sudo nft -c -f /etc/nftables.d/aztarn.nft
sudo nft -f /etc/nftables.d/aztarn.nft
sudo nft list table inet aztarn
```

Loading the file again adds its rules once more: run `sudo nft delete table inet aztarn` first. A port that another table drops stays closed.

## Check it

On the collector, `ss` shows which addresses listen. From a client that is allowed, `curl` gets the version; from any other host it ends after 5 seconds without an answer:

```bash
sudo ss -lntp | grep aztarn
curl -m 5 https://collector.example.com:9063/api/v1/version
```
