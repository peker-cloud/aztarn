# Security Policy

## Reporting a vulnerability

Please do not open public issues for security problems.

Report vulnerabilities privately through GitHub's "Report a vulnerability" feature (Security tab of this repository). Include:

- affected version or commit,
- component (agent, collector, web UI, installer, images),
- steps to reproduce or a proof of concept,
- impact as you understand it.

You will receive an acknowledgement as soon as possible. Fixes are released as new signed versions with a note in the release notes.

## Supported versions

Only the latest released version receives security fixes.

## Verifying releases

Releases are built manually on a trusted machine, without CI, and are reproducible. Every binary, package and container image is signed, and checksums are published with each release.

- Release signing public key fingerprint: `TO BE PUBLISHED WITH THE FIRST RELEASE`
- Verification and reproduction steps: see the release guide in the documentation (`docs/en/development/release.md` once published).

## Security design summary

- Agents never listen on a network port; they only open an outbound mutual-TLS connection to the collector.
- The only remote instructions agents accept are bounded RTP capture and live audio forwarding, and both can be disabled locally.
- All captured content is rendered as escaped text under a strict Content Security Policy.
- Search compiles to parameterized SQL.
- Least privilege for processes, containers and database roles; append-only audit log.

The full threat model, hardening guide and firewall guide are part of the documentation.
