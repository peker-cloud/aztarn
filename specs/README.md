# Specifications

Each directory holds one feature specification in Spec Kit format. All of them are governed by the constitution in `docs/speckit/constitution.md` (copied to `.specify/memory/constitution.md` when Spec Kit is initialized).

## Index

| ID | Feature | Summary |
| --- | --- | --- |
| 001 | [Capture agent](001-capture-agent/spec.md) | Linux agent: kernel-filtered capture, SIP/SDP parsing, per-direction RTP counters, RTCP, outbound-only mutual TLS, bounded queues |
| 002 | [Collector ingest](002-collector-ingest/spec.md) | Agent protocol and HEP intake, call assembly in memory, causal ordering, clock correction, deduplication, live events, write once at close |
| 003 | [Storage, retention and archive](003-storage-retention-archive/spec.md) | Call row plus compressed detail, daily partitions, insert-only batches, retention by drop, SQLite standalone, optional S3 Parquet archive |
| 004 | [Search and API](004-search-api/spec.md) | Bounded search language, deep search jobs, saved searches, versioned REST API with OpenAPI |
| 005 | [Web UI](005-web-ui/spec.md) | Live panel, call detail ladder, search, quality, nodes, alerts, administration, About; English and Spanish |
| 006 | [Quality metrics, call diagnostics and analytics](006-quality-analytics/spec.md) | Standard media and session metrics, media path analysis per leg, configurable analysis rules and findings, per-minute aggregates, trunks and number normalization |
| 007 | [Leg correlation](007-leg-correlation/spec.md) | Deterministic and probable joins across B2BUAs, media fingerprints, external sources, user feedback |
| 008 | [Users, access control and audit](008-users-access-audit/spec.md) | Local and SSO accounts, TOTP, roles from fine permissions, data scopes and tenants, API tokens, append-only audit |
| 009 | [Alerts and integrations](009-alerts-integrations/spec.md) | In-memory rule engine, Alertmanager, Zabbix, signed webhooks, Prometheus metrics, Grafana dashboards |
| 010 | [Export, on-demand capture and audio](010-export-capture-audio/spec.md) | pcapng and evidence packages, bounded RTP capture rules, playback and live listening |
| 011 | [Packaging, deployment and hardening](011-packaging-deployment/spec.md) | Makefile, reproducible signed releases without CI, Docker Compose server, agent packages, heplify installers, Ansible, firewall |
| 012 | [Test strategy and documentation set](012-quality-docs-testing/spec.md) | Golden captures, anonymizer and replayer, fuzzing, benchmarks, security tests, complete documentation in English and Spanish |
| 013 | [Investigation workspace](013-investigation-workspace/spec.md) | Cases with preserved time windows, pinned calls, notes, timeline, period comparison, expiring share links, case export |
| 014 | [Registrations, trunk reachability and signaling security](014-registration-signaling-security/spec.md) | Registration state and history, OPTIONS reachability, scanner and brute-force observations, opt-in suspicious-source list for external firewalls |

## Recommended implementation order

The numbering groups features by domain. The order below builds an installable, testable product as early as possible:

1. **012** (foundation part): repository layout, test harness, golden corpus format, `anonymize` and `replay` tools, documentation skeleton and checks.
2. **001** Capture agent.
3. **002** Collector ingest.
4. **003** Storage, retention and archive (archive can land at the end of this feature).
5. **011** (first pass): Makefile, automatic versioning and changelog, images, Docker Compose, installers, enrollment, hardened units. From here every feature is installable.
6. **004** Search and API, with basic API tokens (decision D18).
7. **005** Web UI, signing in with those tokens (decision D19).
8. **006** Quality metrics, call diagnostics and analytics.
9. **007** Leg correlation.
10. **008** Users, access control and audit, extending the tokens and sessions. Needed before one installation serves several customers.
11. **009** Alerts and integrations.
12. **010** Export, on-demand capture and audio.
13. **014** Registrations, trunk reachability and signaling security.
14. **013** Investigation workspace.
15. **011** and **012** (completion): release process, reproducibility, full documentation review, final benchmarks.

Every feature includes its own tests, documentation (English and Spanish) and translations, as required by the constitution.

## Deferred options

These are intentionally not specified as features. They may only become specifications when the constitution's conditions are met (Principle XI):

- **Capture tier 2 (eBPF)**: in-kernel RTP counting, only if tier 1 benchmarks miss the agent budgets.
- **ClickHouse storage backend**: only if a measured deployment exceeds PostgreSQL (tens of millions of calls per day with long-range raw analysis).
- **Windows-native capture agent**: only if observing Windows hosts from Linux neighbors and heplify prove insufficient.
- **SAML and SCIM**: through the existing SSO interface when needed.
