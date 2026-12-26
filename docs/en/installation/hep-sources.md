---
title: HEP sources
section: 4
status: complete
---

# HEP sources

Nodes that cannot run the agent can send HEP to the collector: heplify, the HEP module of a PBX, or the trace module of a SIP proxy. The collector accepts HEP v3, and HEP v2 from sources without a key.

## Allow a source

The screen **Nodes**, with **Prepare a HEP source**, writes the lines and commands of this page with your values, and makes the key: see [Nodes and enrollment](../administration/nodes.md#prepare-a-hep-source).

Only listed sources are accepted. Everything else is refused and counted.

```yaml
hep:
  listen:
    udp: 192.0.2.5:9064
    tls: 192.0.2.5:9065
  sources:
    - name: edge-proxy
      addresses: [192.0.2.10/32]
      node_ids: [2001]
      key_file: /etc/aztarn/hep-edge-proxy.key
    - name: old-pbx
      addresses: [198.51.100.0/28]
      no_key: true
```

| Key | Meaning |
|---|---|
| `name` | Lower-case letters, digits and hyphens, unique. The node appears as `edge-proxy/2001`: the source and the HEP capture ID |
| `addresses` | CIDRs the packets come from. They must not overlap between sources |
| `node_ids` | Optional: the capture IDs this source may use |
| `key_file`, `key_env`, `no_key` | Exactly one of them |

Create a key and give the same value to the sender:

```bash
openssl rand -hex 24 | sudo install -m 0600 -o aztarn -g aztarn /dev/stdin /etc/aztarn/hep-edge-proxy.key
sudo systemctl reload aztarn-collector
```

The listen addresses need a restart; the sources and their keys apply on reload.

### Sources without a key

`no_key: true` accepts every packet from those addresses and is the only way to accept HEP v2. Its nodes are shown as unauthenticated. UDP source addresses can be forged, so use it only on a network where no one else can send to the collector.

### Transport

The key travels in every HEP packet. Over UDP and TCP it is readable on the network: use `hep.listen.tls` when the path is not trusted. TLS uses `hep.tls.cert_file` and `hep.tls.key_file`, or the certificate of the internal CA when they are not set. HEP v2 works over UDP only.

## heplify

```bash
heplify -i eth0 -m SIPRTCP -hs 192.0.2.5:9064 -hi 2001 -hp "$HEP_KEY"
```

`-hs` is the collector, `-hi` the capture ID and `-hp` the key. `-nt tcp` or `-nt tls` changes the transport. Option names can differ between versions; `heplify -h` lists them.

Over TLS heplify checks the certificate of the collector. With the internal CA, the source must trust `/var/lib/aztarn/collector/ca.crt` of the collector: add it to the certificates that its system trusts, and use in `-hs` one of the names of `agents.server_names`. `-skipverify` encrypts without checking who answers.

## PBX HEP modules

Look for these settings in the module's documentation:

| Setting, by its usual names | Value |
|---|---|
| Capture server or address | `192.0.2.5:9064` |
| Capture ID, node ID or agent ID | One of `node_ids`, a different one per PBX |
| Capture password, auth key | The key |
| HEP version | 3 |
| Correlation ID | The SIP Call-ID, so RTCP reports find their call |

When the module offers a channel name or another identifier as the correlation ID, choose the Call-ID. Without it, RTCP reports join their call by media address.

## SIP proxy trace modules

A trace module duplicates each message the proxy receives and sends. Set the HEP destination, version 3, the capture ID and the key, and enable the trace for requests, replies and the messages the proxy generates itself. If the module cannot send a key, declare the proxy as a `no_key` source.

## Clocks

HEP carries the sender's time and no way to measure its clock. The collector estimates the offset when an agent sees some of the same messages; see [Clock correction](../overview/collector.md#clock-correction). Without a common agent, keep the sender's clock synchronized: its times are used as they arrive.

## Check that it arrives

```bash
aztarn collector status
curl -s http://127.0.0.1:9062/metrics | grep collector_hep_refused_total
```

The status lists each HEP node as receiving, or as idle after five minutes without a packet. The reasons of refused packets are explained in [Collector troubleshooting](../operations/collector-troubleshooting.md#hep-does-not-arrive).
