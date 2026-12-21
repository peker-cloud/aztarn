# Feature Specification: Packaging, Deployment and Hardening

**Feature Branch**: `011-packaging-deployment`
**Created**: 2026-12-19
**Status**: Draft
**Input**: Everything needed to build, release, install, enroll, upgrade, back up and harden Aztarn almost plug and play: a Makefile, reproducible signed releases produced without CI, a Docker Compose deployment for the server using images, native agent packages with hardened systemd units, heplify installers for Linux and Windows, an Ansible role, and firewall guidance.

## Context

The server (collector, web and PostgreSQL) runs with Docker Compose from published images. Agents run natively on telephony hosts because they need the host network and the capture capability. The public repository has no CI (Principle XII): releases are built by the maintainer with one command on a trusted machine, reproducibly, and signed. Security hardening is part of packaging (Principle IV).

Related specifications: 001 (agent), 002 (collector), 003 (database, backups), 008 (first admin), 012 (documentation and tests).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Install the server in minutes (Priority: P1)

An operator downloads the release, runs `install-server.sh` on a Linux host with Docker, and gets a working HTTPS UI with the first admin's one-time password, PostgreSQL configured and not exposed, secrets generated, and images verified.

**Why this priority**: Adoption depends on a frictionless first install.

**Independent Test**: Run the installer on clean VMs of the supported distributions; verify the result, idempotency and the security posture (ports, users, permissions).

**Acceptance Scenarios**:

1. **Given** a clean host with Docker and the Compose plugin, **When** `install-server.sh` runs, **Then** it creates `/opt/aztarn`, generates `.env` and `aztarn.yaml` with random secrets, creates a TLS certificate (self-signed or via ACME if a domain is given), verifies image signatures, starts the stack, waits for health and prints the admin one-time password once.
2. **Given** the installer runs a second time, **When** it finds an existing installation, **Then** it does not overwrite secrets or data and offers upgrade or repair.
3. **Given** the stack is running, **When** listening ports are listed, **Then** only the web, agent and HEP ports are published, and PostgreSQL is reachable only inside the Compose network.

---

### User Story 2 - Add agents and heplify nodes (Priority: P1)

The admin generates an enrollment token in the UI and runs `install-agent.sh <collector> <token>` on each Linux node, or uses the Ansible role for many nodes. For a Windows host, they run the provided PowerShell script that installs heplify as a service, after installing Npcap themselves.

**Why this priority**: Nodes are where data comes from.

**Independent Test**: Install agents on supported distributions and heplify on Linux and Windows test hosts; verify enrollment, data flow, systemd hardening and resource limits.

**Acceptance Scenarios**:

1. **Given** a valid token, **When** `install-agent.sh` runs, **Then** it checks the kernel version, installs the binary and a hardened systemd unit with resource limits, detects interfaces and SIP ports (asking for confirmation unless non-interactive), asks whether to enable on-demand capture and live audio instructions (both off by default, spec 001 FR-023), enrolls, starts the agent and shows its status.
2. **Given** a heplify node created in the UI, **When** `install-heplify.sh` (Linux) or `install-heplify.ps1` (Windows) runs with the generated values, **Then** heplify is downloaded from its official release, its checksum verified, configured with TLS, node ID, name and key, and started as a service.
3. **Given** an inventory, **When** the Ansible role runs, **Then** agents (and heplify where marked) are installed and enrolled idempotently.

---

### User Story 3 - Release without CI (Priority: P1)

The maintainer runs `make version` to see the next version computed from the commit history, then `make release` on a trusted machine. It updates the changelog, creates the signed tag and builds reproducible binaries and multi-architecture images, packages, SBOM, checksums and signatures, pushes images, and writes release notes. Anyone can rebuild the same version and compare digests.

**Why this priority**: Principle XII; supply-chain safety without automated workflows.

**Independent Test**: Run the release in two clean environments and verify identical digests; verify signatures with the published public key.

**Acceptance Scenarios**:

1. **Given** a clean tree with Conventional Commits since the last tag, **When** `make release` runs, **Then** it fails if the tree is dirty or checks fail, otherwise produces all artifacts with signatures.
2. **Given** a published version, **When** a third party runs `make reproduce VERSION=x.y.z`, **Then** the resulting binaries and image digests match the published ones.

---

### User Story 4 - Upgrade, back up and remove safely (Priority: P2)

The operator runs `upgrade.sh 1.3.0`; the script verifies signatures, backs up configuration, pulls images, restarts, waits for migrations and health. Nightly, `aztarn backup` runs from cron. `uninstall.sh` removes everything, asking whether to keep data.

**Independent Test**: Upgrade across versions with populated data; restore from backup on a new host; uninstall with and without keeping data.

**Acceptance Scenarios**:

1. **Given** a running version, **When** an upgrade fails health checks, **Then** the script rolls back to the previous image digests and configuration.
2. **Given** a backup, **When** restored on a new host with the documented steps, **Then** the system starts with the same configuration, users and (if included) call data.

---

### User Story 5 - Harden to the maximum (Priority: P2)

An operator follows the hardening guide: firewall rules (nftables and iptables examples) with default deny, management network only for the UI, VPN or SSH tunnel access, the "maximum reduction" mode where the UI listens only on localhost, and verification commands.

**Independent Test**: Apply the guide on a test host and run the verification commands and an external port scan.

**Acceptance Scenarios**:

1. **Given** the hardening guide applied, **When** a port scan runs from outside the management network, **Then** no Aztarn port responds except the agent port from allowed agent IPs.

### Edge Cases

- Host without Docker: the installer explains how to install it (it does not install Docker silently) or offers the standalone binary mode.
- Air-gapped hosts: offline tarball with images (`docker load`), binaries and packages.
- ARM hosts: arm64 images and binaries.
- Existing PostgreSQL: installer option to use an external database with TLS and a dedicated user.
- SELinux or AppArmor enabled: documented policies or labels; installer checks and reports.

## Requirements *(mandatory)*

### Functional Requirements

**Build and release**

- **FR-001**: The Makefile MUST provide: `version`, `changelog`, `build`, `test`, `fuzz`, `bench`, `check` (format, vet, linters, vulnerability scan, translation keys, license compatibility, OpenAPI sync, documentation parity, requirement coverage), `image`, `package`, `sbom`, `assets` (raster icons from the SVG sources), `golden-add`, `release`, `reproduce`, `dev`, `docs`.
- **FR-002**: Builds MUST be reproducible (pinned toolchain version, trimmed paths, fixed build IDs and timestamps from the commit).
- **FR-003**: `release` MUST refuse a dirty tree or failing checks, and MUST produce: static binaries (linux/amd64, linux/arm64), minimal multi-arch images without an operating system layer, running as non-root, `.deb` and `.rpm` agent packages, an offline tarball, SBOM, SHA-256 checksums, signatures for all artifacts and images, and release notes.
- **FR-004**: The repository MUST NOT contain CI workflow definitions. Documentation MUST describe the manual release process and key management.

**Versioning**

- **FR-004a**: Commit messages MUST follow Conventional Commits; the `commit-msg` hook in `.githooks/` MUST reject non-conforming messages (merge and revert messages generated by git are accepted).
- **FR-004b**: `make version` MUST print the next version computed from the commits since the last `vX.Y.Z` tag: a breaking change (`!` or `BREAKING CHANGE:` footer) bumps major, `feat` bumps minor, `fix` and `perf` bump patch, other types do not trigger a release; before 1.0.0 a breaking change bumps minor. Pre-releases (`-rc.N`) MUST be supported with `make version PRE=rc`.
- **FR-004c**: `make changelog` MUST generate the `CHANGELOG.md` section for the next version from the same commits, grouped by type (Breaking changes, Features, Fixes, Performance, Documentation, Other), with links to commits.
- **FR-004d**: `make release` MUST use the computed version (never a hand-typed one unless explicitly overridden with `VERSION=`), update `CHANGELOG.md`, create a signed annotated tag `vX.Y.Z`, and embed version, commit and build date in the binary (`aztarn version`, `/api/v1/version`, the About dialog and image labels).
- **FR-004e**: The versioning tooling MUST be implemented as a small Go program in the repository (`tools/release`) or POSIX shell, without external services.
- **FR-004f**: Database schema version, agent protocol version and API version MUST be tracked separately from the product version and shown by `aztarn version --all`.

**Server deployment (Docker Compose)**

- **FR-005**: `deploy/docker-compose.yml` MUST define `aztarn` and `postgres` services using images pinned by version and digest, an internal network for the database (no published ports), named volumes, health checks, resource limits, log size limits, and hardened container settings (non-root user, read-only root filesystem with explicit writable volumes, all capabilities dropped, no-new-privileges).
- **FR-006**: A `docker-compose.build.yml` override MUST build images from source instead of pulling them; a `standalone` profile MUST run a single container with SQLite.
- **FR-007**: `.env.example` MUST list every variable with comments; `aztarn.yaml` MUST be mounted read-only.
- **FR-008**: `install-server.sh` MUST be idempotent and implement User Story 1, supporting interactive and non-interactive modes and an external database option.
- **FR-009**: `upgrade.sh`, `uninstall.sh` and the `aztarn backup` and `aztarn restore` commands MUST implement User Story 4 with rollback on failed health checks.

**Agents and heplify**

- **FR-010**: `install-agent.sh` MUST implement User Story 2 and install a systemd unit with: dedicated user, `AmbientCapabilities` and `CapabilityBoundingSet` limited to the capture capability, `NoNewPrivileges`, `ProtectSystem=strict`, `ProtectHome`, `PrivateTmp`, `MemoryDenyWriteExecute`, `SystemCallFilter=@system-service`, `RestrictAddressFamilies` (packet, inet, inet6, unix), `MemoryMax`, `CPUQuota`, `Nice`, `IOSchedulingClass=idle`, `StateDirectory=aztarn/agent` with mode 0700 (credentials written at enrollment and renewal, spec 001) and `RuntimeDirectory=aztarn` with mode 0750 (status socket, spec 001 FR-025). No other path is writable.
- **FR-011**: `install-heplify.sh` and `install-heplify.ps1` MUST download a pinned official heplify release, verify its checksum, write its configuration from the values generated by the UI, and install it as a service with resource limits; heplify MUST NOT be vendored in the repository.
- **FR-012**: An Ansible role MUST install and enroll agents and heplify idempotently from an inventory, with variables documented.
- **FR-013**: Packages (`.deb`, `.rpm`) and the offline tarball MUST install the same files and units as the script.

**Hardening and firewall**

- **FR-014**: The repository MUST include firewall examples for nftables and iptables for the collector host (default deny; web and SSH from management networks; agent port from agent IPs; HEP from HEP sources) and the note that agent hosts need no inbound rule, plus optional egress restrictions.
- **FR-015**: The collector MUST support binding the UI to localhost only ("maximum reduction" mode) and serving `/metrics` only on a separate bind address or with a token.
- **FR-016**: The repository MUST include `SECURITY.md` with private reporting instructions and the release signing public key fingerprint.
- **FR-017**: Every release artifact (archives, packages and container images) MUST include `LICENSE`, a third-party notices file generated from the dependency tree, and the SBOM. Container images MUST carry the OCI labels `org.opencontainers.image.licenses="AGPL-3.0-or-later"` and `org.opencontainers.image.source`.
- **FR-018**: `make check` MUST fail when a dependency's license is not in the accepted list of the constitution (Principle XII), when a source file lacks the SPDX header, or when `LICENSE` differs from the official AGPL-3.0 text (ignoring whitespace).

### Key Entities

- **Release** (version, artifacts, digests, signatures, SBOM), **Installation** (paths, secrets, version), **Enrollment token**, **Inventory** (Ansible).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: On a clean supported host with Docker, `install-server.sh` produces a working UI in under 5 minutes (excluding image download time).
- **SC-002**: Two independent `make reproduce` runs yield identical binary checksums and image digests.
- **SC-003**: An external port scan of a default installation shows only the documented ports; with the hardening guide applied, only the agent port from allowed sources.
- **SC-004**: Upgrades across three consecutive versions with populated data succeed; a forced failed upgrade rolls back automatically.
- **SC-005**: Container images contain no shell or package manager and run as a non-root user (verified by test).

## Testing Requirements

- Installer tests on clean VMs or containers of supported distributions (Debian, Ubuntu LTS, RHEL-compatible); idempotency and upgrade tests; backup and restore test; systemd unit hardening verification (`systemd-analyze security` score threshold); image inspection tests; reproducibility test; Ansible role test with a local inventory.

## Documentation Requirements

- Installation guides (server, agent, heplify on Linux and Windows, Ansible, offline), upgrade, backup and restore, hardening and firewall guide with verification commands, release guide for maintainers (signing keys, reproducibility), in English and Spanish.

## Assumptions

- Server hosts can run Docker Engine with the Compose plugin; supported distributions are listed in the documentation.

## Out of Scope

- Kubernetes manifests and Helm charts (may be contributed later).
- Automated CI/CD in the public repository.
