---
title: What Aztarn is
section: 1
status: complete
---

# What Aztarn is

Aztarn is a free, open-source tool for monitoring SIP calls, live and historical. It shows each call flow in the order things happened, counts RTP packets in each direction while the call is still running, keeps RTCP quality reports, finds any stored call within a time range, raises alerts and exports evidence that opens in any capture viewer.

## How it is built

- **Agents** run on the telephony hosts. They filter in the kernel, never copy audio, send counters instead of packets, and never open a port: they only connect out to the collector with mutual TLS.
- **The collector** receives agents and HEP sources (heplify, Asterisk, Kamailio, rtpengine), assembles calls with clock correction and causal ordering, and stores one row per call plus a compressed detail block.
- **The web interface and the API** search, show and export calls, with roles, data scopes and an append-only audit log.

Everything is one static Go binary, in English and Spanish.

## Principles

- It measures, shows evidence and may suggest; the operator decides. Nothing acts automatically unless an operator configures it.
- Everything is bounded: queues, searches, exports and disk use have limits and counters.
- Resource budgets are requirements, checked by benchmarks on every release.

See [Architecture](architecture.md) and [From the wire to the screen](data-flow.md) for the details, and the [Glossary](../glossary/index.md) for the terms.

## Author and license

Benjamín Peker — https://peker.cloud

Aztarn is free software under the GNU Affero General Public License, version 3 or later. See [Licensing](../development/licensing.md).
