# Feature Specification: Capture Agent

**Feature Branch**: `001-capture-agent`
**Created**: 2026-12-19
**Status**: Implementing
**Input**: A capture agent for Linux telephony nodes that sees SIP, follows the RTP flows announced in SDP, counts and measures them per direction, parses RTCP, and sends compact batches to the collector over an outbound-only encrypted connection, with a near-zero footprint on the host.

## Context

The agent is the `agent` mode of the single `aztarn` binary. It runs on Asterisk servers, SBCs (Kamailio with rtpengine), media servers and any Linux host that carries SIP and RTP. It is the only component that touches production hosts, so it is governed above all by Constitution Principles II (Edge Processing and Minimal Footprint), III (Bounded Everything) and IV (Secure by Design).

The agent is its own packet capturer. It does not wrap tcpdump or libpcap: it uses the same kernel mechanism directly and, instead of writing capture files, it understands what it sees and sends summaries.

Related specifications: 002 (collector ingest), 007 (leg correlation inputs), 010 (on-demand capture and live audio), 011 (installation and enrollment).

## Clarifications

### Session 2026-12-21

- Q: When an agent is configured with more than one collector, should it send every batch to all of them, or send to one and switch to another only when it can't reach the first? → A: Failover. Ordered list, one active connection at a time; on failure the next collector is tried with backoff; one shared queue.
- Q: By default, how much memory should the queue of unsent batches be allowed to use? → A: 8 MB by default, configurable, limited by bytes.
- Q: During a flood of 10,000 SIP requests per second, what measurable limit should show that the telephony processes on the host were not affected? → A: With the agent running, test calls' SIP response time (INVITE to 100/180) at p95 stays within 5% of the same flood with the agent stopped, and the agent's CPU stays at or below 2% of one core.
- Q: For calls that never get a BYE, what default timeouts should the agent use to close them? → A: No media in either direction for 5 min after answer; Session-Expires plus 32 s when a session timer was negotiated; absolute maximum 24 h; unanswered INVITE dialogs closed 3 min after the last message.
- Q: By default, how many active dialogs and followed media flows should the agent track at most? → A: 5,000 active dialogs and 20,000 followed flows, both configurable.

### Session 2026-12-23

- Q: A dialog closed at the first final response, so the messages that follow it (the ACK of a rejection, the 487 after a CANCEL, the 200 for a BYE on the other side of a proxy) did not reach the collector. Should the agent keep a finished dialog for longer? → A: Yes. Complete information comes first: the agent keeps recognizing the dialog for a short, bounded time and forwards those messages with the call.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - See every call on a node with almost no cost (Priority: P1)

An operator installs the agent on an Asterisk server that carries 100 concurrent calls. From then on, every SIP dialog on that host appears in the collector with its messages in order, and each RTP stream shows packets per direction updating every second, while the host's CPU and memory usage stay practically unchanged.

**Why this priority**: This is the core value of the product. Without it there is no live view, no one-way media visibility and no quality metrics.

**Independent Test**: Replay a golden capture with known calls and known RTP counts through a test interface on a node running the agent with a stub collector; verify every SIP message and every per-direction RTP counter received matches the expected values, and measure the agent's CPU and memory against the budget.

**Acceptance Scenarios**:

1. **Given** an agent configured with the host's interfaces and default SIP ports, **When** a call is established with SDP on both sides, **Then** the collector receives every SIP message of the dialog with capture timestamps and RTP counters for both directions are included in the next batch after the first RTP packet and reach the collector within the time set by SC-006 (1.5 seconds at p95).
2. **Given** a call where one side stops sending RTP, **When** the next reporting interval passes, **Then** the counters for that direction stop increasing while the other direction keeps increasing, so one-way media is visible.
3. **Given** SRTP media, **When** RTP flows, **Then** packets, sequence gaps and jitter are still counted from the unencrypted RTP header.
4. **Given** 100 concurrent calls (about 10,000 RTP packets per second), **When** the agent runs for one hour, **Then** its average CPU usage stays below 1% of one core and its resident memory below 30 MB.

---

### User Story 2 - Connect securely without opening anything on the host (Priority: P1)

An operator enrolls a new agent with a one-time token. The agent obtains its own certificate and from then on keeps a single outbound mutual-TLS connection to the collector. A port scan of the host shows no new listening socket.

**Why this priority**: Agents run on production hosts; any inbound surface is unacceptable (Principle IV).

**Independent Test**: Enroll an agent against a test collector, verify the certificate is issued and stored with restrictive permissions, run `ss -lntup` and a port scan, and verify no socket belongs to the agent.

**Acceptance Scenarios**:

1. **Given** a valid one-time enrollment token, **When** the agent starts for the first time, **Then** it generates a key pair locally, obtains a certificate from the collector, stores both with mode 0600, and the token becomes invalid.
2. **Given** an expired or already used token, **When** the agent tries to enroll, **Then** enrollment fails with a clear error code and the agent does not retry in a loop faster than the configured backoff.
3. **Given** a running agent, **When** the host's listening sockets are listed, **Then** none belongs to the agent.
4. **Given** a revoked agent certificate, **When** the agent reconnects, **Then** the collector rejects it and the agent logs a clear error and stays idle with exponential backoff.

---

### User Story 3 - Survive collector outages without hurting the host (Priority: P1)

The collector restarts for an upgrade. The agent keeps capturing, holds a bounded amount of pending data in memory, reconnects when the collector is back and sends what it kept. If the outage is long, it drops the oldest data and reports how much it dropped.

**Why this priority**: Principle II: monitoring data is expendable, the host is not.

**Independent Test**: Stop the stub collector for a period shorter and then longer than the queue capacity; verify data is delivered after reconnection in the first case and dropped with an accurate drop counter in the second, with memory never exceeding the configured cap.

**Acceptance Scenarios**:

1. **Given** a collector outage shorter than the queue capacity, **When** the collector returns, **Then** all queued batches are delivered in order.
2. **Given** an outage longer than the queue capacity, **When** the queue is full, **Then** the oldest batches are dropped, a drop counter increases, memory stays under the cap, and the drop count is reported to the collector after reconnection.
3. **Given** any outage, **When** it happens, **Then** the agent writes nothing to disk.

---

### User Story 4 - Check the agent's health locally (Priority: P2)

An operator logged into the node runs `aztarn agent status` and sees the agent version, connection state, packets per second, active dialogs and flows, drops, queue usage, clock status and resource usage.

**Why this priority**: Operators need local troubleshooting without any network interface on the agent.

**Independent Test**: Run the status command as root, as a member of the service group, and as an unprivileged user; verify the first two get the status and the third is denied.

**Acceptance Scenarios**:

1. **Given** a running agent, **When** a user in the service group runs `aztarn agent status`, **Then** the status is printed in human-readable form, and with `--json` in machine-readable form.
2. **Given** a user outside the service group, **When** they run the command, **Then** access to the Unix socket is denied.

---

### User Story 5 - Feed Homer during a migration (Priority: P3)

During a migration, an operator configures the agent to also send SIP and RTCP as HEP v3 to an existing Homer server, in addition to the Aztarn collector.

**Why this priority**: Eases migration; not required for core value.

**Independent Test**: Configure a second HEP destination to a HEP test receiver; verify SIP and RTCP arrive with correct HEP chunks while the primary collector still receives the native protocol.

**Acceptance Scenarios**:

1. **Given** an additional HEP destination with a node ID and password, **When** SIP and RTCP are captured, **Then** they are sent as HEP v3 to that destination without affecting the primary connection.
2. **Given** the HEP destination is down, **When** sending fails, **Then** HEP output drops data with its own counter and the primary connection is unaffected.

### Edge Cases

- SIP over TCP split across segments, several messages in one segment, TLS traffic that cannot be decrypted (ignored and counted), SIP over WebSocket frames.
- SDP that changes on re-INVITE (new ports, hold with `sendonly`/`inactive`, codec change): flows must be updated, not duplicated.
- SDP with private IP that differs from the real source (NAT): flows must still be matched by observed addresses and the mismatch reported.
- RTP arriving before the SDP that announces it (early media, reordering): short grace buffer of flow candidates with a bound.
- Sequence number wraparound, SSRC change mid-call, out-of-order and duplicated packets, RTP with header extensions and CSRC lists, RTP/RTCP multiplexed on one port (`a=rtcp-mux`).
- Calls that never receive BYE: closed by configurable timeouts, with these defaults: no RTP or RTCP in either direction for 5 minutes after answer; Session-Expires plus 32 seconds without a refresh when a session timer was negotiated (RFC 4028); an absolute maximum of 24 hours; unanswered INVITE dialogs 3 minutes after their last message. The agent records which timeout closed the dialog.
- Messages that follow the end of a call: the ACK of a final error response, the 487 that follows the 200 for a CANCEL, the 200 for a BYE seen on both sides of a proxy, and retransmissions when an ACK or a 200 is lost. They belong to the call and are forwarded with it, not counted as traffic outside dialogs.
- A 2xx that arrives shortly after another branch of the same INVITE was rejected, or after the 200 for a CANCEL: the call is answered and its media is followed.
- SIP floods and scanners (for example thousands of OPTIONS or INVITE per second from one source): limits hold, non-INVITE traffic is aggregated, active dialog cap is enforced with drop counters.
- Interface down or renamed, capture socket errors: retry with backoff and report in status.
- Kernel older than 3.2: the agent refuses to start with an explanatory message recommending HEP or heplify for that node.
- Clock jumps (NTP step) on the host: detected via clock status and reported; timestamps keep kernel capture time.

## Requirements *(mandatory)*

### Functional Requirements

**Capture**

- **FR-001**: The agent MUST capture packets using a kernel packet socket with a shared memory ring, reading packets in blocks rather than one system call per packet.
- **FR-002**: The agent MUST attach a kernel filter that only accepts SIP on the configured ports (UDP and TCP) and UDP in the configured RTP/RTCP port ranges, and that limits the captured length per type: full SIP, RTP truncated to the end of the RTP header (including CSRC and extensions up to a configured maximum), full RTCP. Truncation MUST NOT apply to the packets the agent needs whole: the first N packets of a new flow used for the payload fingerprint (FR-012) and packets of a call covered by an active on-demand RTP capture or live audio forward (FR-022).
- **FR-003**: The agent MUST use the kernel capture timestamp of each packet as its time of observation.
- **FR-004**: The agent MUST NOT enable promiscuous mode unless explicitly configured (for mirror ports).
- **FR-005**: Interfaces, SIP ports, RTP port ranges, extra include and exclude rules (by address range, port and VLAN) and RTP truncation length MUST be configurable. Automatic detection of interfaces and listening SIP ports is offered by the installer (spec 011).

**SIP and SDP**

- **FR-006**: The agent MUST parse SIP over UDP, TCP (with stream reassembly), WebSocket, and TLS traffic that the SBC duplicates in clear text, with a maximum message size and a maximum reassembly buffer per stream.
- **FR-007**: The agent MUST extract at least: method or status code, Call-ID, From and To URIs and tags, CSeq, Via branch, Contact, User-Agent, Reason, and any configured custom headers, and MUST forward the raw message unchanged.
- **FR-008**: The agent MUST parse SDP offers and answers and maintain, per dialog, the expected media flows (address, port, payload types, direction attributes, rtcp-mux), updating them on re-INVITE and UPDATE.
- **FR-009**: Only INVITE dialogs create tracked calls. Other methods (OPTIONS, REGISTER, SUBSCRIBE, NOTIFY, MESSAGE and others) MUST be summarized as per-source and per-method counters by default, with an option to forward full messages or a sample.
- **FR-032**: After a dialog ends by BYE, CANCEL or a final error response, the agent MUST keep recognizing it for a short bounded time and forward the messages that still belong to it. This MUST NOT delay the close record or the release of the media flows, MUST NOT take a place that a new dialog needs, and MUST be bounded in number.
- **FR-010**: The agent MUST enforce a maximum number of active dialogs (default 5,000) and followed flows (default 20,000), both configurable, evicting the oldest inactive entries first and counting evictions.

**RTP and RTCP**

- **FR-011**: For each followed RTP stream and direction, the agent MUST maintain: packets, bytes, first and last packet time, SSRC (and SSRC changes), payload type, highest sequence number with wraparound, expected versus received packets (loss), duplicates, out-of-order count, maximum burst loss, interarrival jitter as defined by RFC 3550, and silence periods longer than a configured threshold.
- **FR-012**: For the first N packets (configurable, default 20) of each new RTP flow, the agent MUST compute a payload fingerprint for leg correlation (spec 007), without retaining payloads afterwards. Since 007 (FR-011) it MUST also do so, within the same kind of limits, for flows in progress when a new flow starts through the same host.
- **FR-013**: The agent MUST parse RTCP SR, RR, SDES (CNAME only), BYE and XR VoIP metrics blocks and forward the parsed values with the raw report.
- **FR-014**: RTP and RTCP processing MUST NOT allocate memory per packet in steady state.

**Clock**

- **FR-015**: The agent MUST report the host clock status provided by the kernel (synchronization state, estimated error, offset where available) at connection time and every minute.
- **FR-016**: The agent MUST measure its clock offset relative to the collector with a four-timestamp exchange at connection time and at a configurable interval, and include the result with its data.

**Transport and identity**

- **FR-017**: The agent MUST connect to collectors only through outbound TCP connections with mutual TLS, using a certificate obtained through one-time-token enrollment and renewed over the same connection before it expires. Writing the key and certificate files at enrollment and renewal are the agent's only disk writes outside on-demand capture. When several collector addresses are configured, they form an ordered failover list: the agent keeps exactly one active connection, and when it fails it tries the next address in order with backoff (FR-020). All addresses share one queue (FR-019) and one set of drop counters, and the agent's status reports which collector is active.
- **FR-018**: The agent MUST send data in batches at a configurable interval (default 1 second) or when a batch reaches a size limit, encoded compactly and compressed.
- **FR-019**: The agent MUST keep a bounded in-memory queue for unsent batches, limited by total encoded size (default 8 MiB, configurable; about 45 seconds of data at 100 concurrent calls), drop the oldest batches when full, and report drop counts.
- **FR-020**: The agent MUST reconnect with exponential backoff and jitter, and MUST support the collector's protocol version and the previous one.
- **FR-021**: The agent MAY send SIP and RTCP as HEP v3 to additional destinations, each with its own node ID, password, transport (UDP, TCP or TLS), queue and drop counters.

**Commands from the collector**

- **FR-022**: The agent MUST accept only these typed instructions over its own connection: start and stop an on-demand RTP capture rule, and start and stop a live audio forward for one call. Each instruction MUST carry a maximum duration and size, which the agent enforces independently of the collector. Storing, rotating and retrieving captured RTP on the agent's disk is specified in 010 (FR-008, FR-009); this feature delivers the instruction handling, matching and limits.
- **FR-023**: Both instruction types MUST be disableable in the agent's local configuration and are disabled by default; the installer asks whether to enable each one. When disabled, the agent rejects them and reports the rejection.
- **FR-024**: The agent MUST NOT listen on any network socket, execute commands, read arbitrary files, apply configuration received from the network or update itself.

**Local operation**

- **FR-025**: The agent MUST expose a Unix domain socket readable only by root and the service group, used by `aztarn agent status` (human-readable and `--json`) and by `aztarn agent status --diag`, which produces the agent's diagnostic bundle without secrets (Constitution Principle XIII).
- **FR-026**: The agent MUST read configuration from a YAML file with environment variable overrides, validate it with `--check-config`, and reload safe parameters on `SIGHUP`.
- **FR-027**: After opening capture sockets the agent MUST drop every capability except the one needed to keep capturing, and run as a dedicated system user.
- **FR-028**: The agent MUST respect hard limits for memory (runtime soft limit plus system limit) and CPU parallelism, configurable, with conservative defaults.
- **FR-029**: The agent MUST send its own metrics to the collector every minute: packets per second by type, drops by reason, queue usage, active dialogs and flows, evictions, parse errors, CPU and memory usage, clock status.
- **FR-030**: The agent MUST log in structured form, rate limited, never per packet or per message.
- **FR-031**: On kernels older than 3.2 the agent MUST refuse to start with error code and guidance.

### Key Entities

- **Agent identity**: node ID, display name, certificate, enrollment state, allowed instruction types.
- **Dialog**: Call-ID, tags, state, timestamps, expected media flows.
- **Media flow**: 5-tuple, direction, SDP origin, counters, fingerprint, SSRC history.
- **Batch**: sequence number, agent ID, time window, SIP messages, cumulative flow counter snapshots (the collector derives deltas), RTCP reports, non-INVITE summaries, self metrics.
- **Drop record**: reason, count, time window.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With 100 concurrent calls (about 10,000 RTP packets/s) the agent uses below 1% of one CPU core on average and below 30 MB resident memory on the reference hardware.
- **SC-002**: 100% of golden captures produce the expected SIP message sequence and per-direction RTP counters (exact packet counts, loss within 0.1 percentage points, jitter within 1 ms of the reference calculation).
- **SC-003**: A port scan and socket listing show zero listening sockets owned by the agent.
- **SC-004**: During a 10-minute collector outage the agent's memory never exceeds its configured cap and it writes zero bytes to disk.
- **SC-005**: Under a synthetic flood of 10,000 SIP requests per second from a single source, the agent uses at most 2% of one CPU core, and the p95 time from INVITE to its first provisional response (100 or 180) for test calls placed during the flood stays within 5% of the same measurement taken during the same flood with the agent stopped.
- **SC-006**: Live counters reach the collector within 1.5 seconds of capture at p95.

## Testing Requirements

- Golden captures covering: basic call, cancelled call, busy, re-INVITE with hold, codec change, early media, SRTP, TLS duplicated in clear, SIP over TCP split and coalesced, WebSocket SIP, rtcp-mux, NAT mismatch, one-way media, packet loss bursts, sequence wraparound, SSRC change, calls without BYE.
- Fuzz targets for SIP, SDP, RTP header, RTCP, HEP encoder and the TCP/WebSocket reassembly.
- Benchmarks for the packet path (ns per packet, zero allocations) and an end-to-end resource benchmark replaying captures at configurable rates.
- Integration test with a real enrollment against a test collector and a socket-listing check.

## Documentation Requirements

- How the agent works (pipeline from kernel to collector), in user-facing terms.
- Installation, enrollment, configuration reference, limits and their effects, troubleshooting (no data, drops, clock warnings, kernel too old), hardening notes and the `status` command, in English and Spanish.

## Assumptions

- Media passes through the hosts where agents run (no direct media between endpoints) in the reference design; with direct media, endpoints or their edges need an agent or HEP.
- Hosts keep their clocks synchronized with NTP or chrony; the agent reports but does not correct the host clock.

## Out of Scope

- eBPF in-kernel counting (capture tier 2), deferred under Constitution Principle XI.
- Windows capture. Windows nodes are covered by observing their traffic from Linux neighbors or by heplify (spec 011).
- Decrypting TLS signaling. Only clear-text duplicates are parsed.
