<p align="center">
  <img src="assets/brand/aztarn-icon.svg" alt="Aztarn" width="112">
</p>

<h1 align="center">Aztarn</h1>

<p align="center">SIP call monitoring, live and historical.</p>

<p align="center"><a href="README.es.md">Leer en español</a></p>

---

Aztarn is an open-source tool for monitoring SIP calls. It shows calls in progress and stored calls with their call flow in the exact order things happened, counts RTP packets in each direction while the call is still running, keeps RTCP quality reports, finds any call in milliseconds, raises alerts and exports evidence that any carrier can open in Wireshark.

> **Status:** in development, without a release yet.
>
> | | |
> | --- | --- |
> | **Works today** | Capture agent (001), collector with HEP input (002), storage with retention, S3 archive, backup and standalone mode (003), search and API (004), web UI in English and Spanish: live panel, search, call flow, raw SIP, deep search, nodes and call comparison (005), quality metrics, media path analysis, findings with configurable rules, trunks, and quality and concurrent calls over time (006), leg correlation: the legs of a call through a PBX or an SBC as one, by headers, transfers, Asterisk, other programs, media and similarity (007), accounts with a second factor, roles, limits by tenant, trunk and node, sign-in with OIDC and LDAP, and the audit of who did and saw what (008), alerts about the calls and about Aztarn itself, with a preview, silences and history, sent to Alertmanager, Zabbix and signed webhooks, and metrics by trunk, node and tenant for Prometheus with four Grafana dashboards (009) |
> | **Specified, not built** | Exports, on-demand capture and listening (010), packages and installers (011), investigation workspace (013), registrations and signaling security (014) |
>
> Until 011, Aztarn is built from source. Some performance targets are still to be confirmed on the reference hardware, and the web UI has not been tested in Safari. The highlights below describe the complete product. Code, plans and tasks follow the Spec Kit workflow described in [docs/speckit/README.md](docs/speckit/README.md).

## Highlights

- **Exact call flows**: causal ordering with per-node clock correction, so a 200 OK never appears above its INVITE, and every correction is visible.
- **Live RTP per direction**: one-way media is evident at a glance, also with SRTP.
- **Media path analysis**: network measurements at each observation point compared with RTCP and RTCP-XR endpoint reports, per leg and direction.
- **Diagnostics under your control**: standard metrics (RFC 6076, ITU-T E.411, G.107), versioned analysis rules with configurable thresholds and severities, a conservative default profile, optional suggestions, and no automatic actions.
- **Legs joined end to end**: deterministic identifiers, Asterisk AMI, external sources, RTP fingerprints, and an optional, clearly labeled similarity method for B2BUAs that drop headers.
- **Fast, bounded search**: one row per call, time-bounded queries, background deep search inside raw SIP.
- **Tiny footprint**: agents filter in the kernel, never copy audio, send counters instead of packets, and never open a port.
- **Fits your stack**: HEP input (heplify, Asterisk, Kamailio, rtpengine), Prometheus metrics, Grafana dashboards, Alertmanager, Zabbix and webhooks.
- **Evidence for carriers**: pcapng exports and evidence packages with an ASCII call flow and a metrics report; bounded on-demand RTP capture and live listening under permissions and audit.
- **Secure by design**: outbound-only agents with mutual TLS, fine-grained roles and data scopes, append-only audit log, hardened containers and units, reproducible signed releases.
- **English and Spanish** from day one.

## Architecture at a glance

```mermaid
flowchart LR
  subgraph Nodes
    A1[Agent on SBC / Asterisk / media server]
    H1[heplify / Asterisk res_hep / Kamailio siptrace]
  end
  subgraph Server [Server - Docker Compose]
    C[Collector + Web UI + API]
    P[(PostgreSQL)]
  end
  A1 -- outbound mTLS, counters every second --> C
  H1 -- HEP v2/v3 --> C
  C --> P
  C -. optional .-> S3[(S3 archive)]
  C --> AM[Alertmanager / Zabbix / webhooks]
  PR[Prometheus / Grafana] -- scrape /metrics --> C
  U[Browser] -- HTTPS, SSE --> C
```

One static Go binary provides three modes: `agent`, `collector` and `standalone`.

## Repository map

| Path | Content |
| --- | --- |
| `docs/speckit/constitution.md` | Principles, constraints, budgets and quality gates |
| `docs/speckit/decisions.md` | Key technical decisions and their rationale |
| `docs/speckit/terminology.md` | Normative terminology (English and Spanish) |
| `docs/speckit/README.md` | How to bootstrap and run the Spec Kit workflow |
| `specs/` | Feature specifications and implementation order |
| `docs/design/ui-reference.md` | Visual language of the web UI |
| `assets/brand/` | Icon, mark and favicon |
| `.githooks/` | Git hooks that block personal email addresses and enforce Conventional Commits (enable with `git config core.hooksPath .githooks`) |

## Security

See [SECURITY.md](SECURITY.md) to report vulnerabilities privately.

## License

Copyright (C) 2026 Benjamín Peker and Aztarn contributors.

Aztarn is free software, licensed under the [GNU Affero General Public License, version 3 or later](LICENSE) (`AGPL-3.0-or-later`).

You may run it for any purpose, study it, change it and share it, inside a company too. If you distribute it, or change it and let people use your version over a network, you must offer them the source code of that version under the same license. The interface's Source code link does this when `server.source_url` points to your code.

## About

Aztarn is made by Benjamín Peker — [peker.cloud](https://peker.cloud).
