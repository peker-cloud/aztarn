# Research: Capture Agent

**Feature**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md) | **Date**: 2026-12-21

Each entry records a decision, why it was taken and what else was considered. Entries are referenced from the plan as R-NN.

---

## R-01. Capture mechanism (FR-001, FR-003)

- **Decision**: One `AF_PACKET` socket per configured interface, `SOCK_RAW`, bound to the interface index, with a `TPACKET_V3` receive ring mapped into the process (`PACKET_RX_RING` + `mmap`). Defaults: 4 blocks of 1 MiB, block retire timeout 8 ms, frame size left to the kernel (TPACKET_V3 packs variable-size frames inside a block). The reader waits with `poll(2)` (100 ms timeout so shutdown and reload are noticed), walks every frame in a retired block, then hands the whole block back to the kernel by resetting its status word. The observation time of each packet is the frame's `tp_sec`/`tp_nsec` kernel timestamp. Kernel drops and freezes come from `PACKET_STATISTICS` (`tp_drops`, `tp_freeze_q_cnt`), read once per second.
- **Rationale**: TPACKET_V3 exists since Linux 3.2 (the constitution's minimum), needs no libpcap and no CGO, and delivers packets in blocks, so the cost is a few system calls per block instead of one per packet. Ring memory is fixed at start, so it cannot grow. 4 MiB holds several hundred milliseconds of traffic at the reference rate (about 1 MB/s after truncation), which absorbs scheduling hiccups without exceeding the 30 MB budget.
- **Alternatives considered**: `TPACKET_V2` (one fixed-size slot per packet, wastes ring memory when most frames are 60-byte RTP headers); `recvmmsg` on a packet socket (copies every packet); libpcap through CGO (forbidden by Principle VII); `AF_XDP` and eBPF (kernel 4.18+/5.8+; tier 2 is deferred by Principle XI).

## R-02. Kernel filter and per-type capture length (FR-002, FR-005)

- **Decision**: A classic BPF program generated at start (and regenerated on change, see R-03) by a pure Go compiler in `internal/capture/filter`, assembled with `golang.org/x/net/bpf` and attached with `SO_ATTACH_FILTER`. The program returns the number of bytes to keep (`RET A` or `RET #k`), or 0 to drop:
  - **Link layer**: Ethernet with zero, one (`0x8100`) or two (`0x88a8` + `0x8100`) VLAN tags present in the data, plus tags moved to metadata by offload (offsets unchanged). Interfaces without a link header (`ARPHRD_NONE`, tun) get a variant with the network header at offset 0. Loopback uses the Ethernet variant (Linux loopback carries a zeroed Ethernet header).
  - **Network layer**: IPv4 with any header length; IPv6 with the fixed header only. IPv4 packets that are fragments (MF set or offset not zero) and IPv6 packets whose next header is Fragment (44) are kept whole when `capture.fragments` is on (default), because their ports cannot be checked in the kernel; they are reassembled in user space (R-07). IPv6 packets with other extension headers before UDP/TCP are not captured (documented limitation; they are rare for SIP and RTP).
  - **SIP**: UDP or TCP with source or destination port in `capture.sip.ports` (default 5060), or TCP in `capture.sip.ws_ports` (WebSocket, default empty): full length.
  - **Media**: UDP with source or destination port in `capture.rtp.port_ranges` (default 10000-20000). The first payload byte decides: STUN (0-3) and DTLS (20-63) are dropped; a second byte of 192-223 means RTCP (rtcp-mux or the odd port) and is kept whole; anything else with RTP version 2 is RTP and keeps `link + IP + UDP + 12 + 4·CC + (X ? 4 + 4·ext_len : 0)` bytes, capped at `capture.rtp.max_header_bytes` (default 72: the 12-byte header plus 60 bytes for CSRC and extensions). Packets in the full-length set (R-03) are kept whole.
  - **Extra filters**: structured include and exclude rules in YAML (`capture.exclude: [{cidr, port, vlan}]`, `capture.include` likewise), compiled into the same program. Not tcpdump expressions.
- **Rationale**: Principle II requires kernel filtering and RTP truncated to its headers. Computing the RTP header length in the filter keeps CSRC and extension headers (needed in some SBC setups) while leaving the payload in the kernel. A generator written in Go is unit-testable on any OS with a BPF interpreter (`x/net/bpf.VM`), so the filter logic is tested without root and fuzzed against random packets.
- **Alternatives considered**: tcpdump expression syntax for extra filters (needs libpcap's compiler; there is no maintained pure Go equivalent, and FR-005 does not require that syntax); a fixed snap length for all packets (keeps RTP payload or cuts SIP); filtering only in user space (copies every packet, breaks Principle II).

## R-03. RTP payload for fingerprints, on-demand capture and live audio (FR-002, FR-012, FR-022)

- **Decision**: The filter carries a **full-length set**: a bounded list of (IP address, UDP port) media endpoints whose RTP is returned whole instead of truncated. It is compiled as two balanced binary search trees over the 16-bit port (source and destination), each leaf comparing the address, so the cost per packet is about 2 × log2(n) comparisons plus one address check, never a linear scan. Default capacity is 512 endpoints (about 2,600 instructions, under the kernel's 4,096 limit), of which at most 128 are used for fingerprints. Entries:
  - **Fingerprint entries** are added when an SDP offer or answer announces a media endpoint, so they are usually in place before the first RTP packet. An entry is removed after N packets with payload have been hashed (default 20), or 3 s after it was added, whichever comes first.
  - **Capture and live audio entries** are added when an accepted instruction (R-14) matches a call and are removed when the instruction ends.
  - Changes are coalesced and the program is re-attached at most every 50 ms. `SO_ATTACH_FILTER` replaces the program atomically; packets already in the ring keep the length they had.
  - When the set is full, new fingerprint entries are skipped (`fingerprint_skipped{reason="table_full"}`), and new capture or live audio entries are refused with a reported reason.
- **Fingerprint**: For each new flow, the agent hashes the payload of the first N packets that have one with 64-bit FNV-1a (standard library `hash/fnv`, stable across agents and releases) and sends the list together with the RTP sequence number and timestamp of the first hashed packet. Hashing reads the bytes in place in the ring block; the payload is never copied, stored or forwarded. Missing the first packets (entry added late) shifts the list but does not prevent matching, because 007 matches sub-sequences.
- **Rationale**: Spec 007 (method 6) needs payload hashes, and FR-022 needs full packets for capture and listening. The kernel cannot hash, so the bytes must reach user space; the full-length set limits this to the media endpoints that need it, for as long as they need it. All other RTP stays truncated in the kernel.
- **Constitution note**: Constitution 1.0.1 (Principle II) defines this as one of two bounded exceptions to truncation, selected in the kernel filter and limited in count and time; the other is capture and live listening.
- **Alternatives considered**: A second packet socket with its own filter for full-length packets (two rings, double memory, same filter-update problem); capturing a fixed payload prefix of every RTP packet (payload of all calls reaches user space, a wider deviation); dropping fingerprints (removes a correlation method required by 007).

## R-04. Concurrency and the zero-allocation packet path (FR-014, SC-001)

- **Decision**: One reader goroutine per interface, locked to its OS thread, does only `poll` and hands retired block descriptors through a small fixed channel to a **single pipeline goroutine** that owns all state (dialogs, flows, candidates, TCP streams, summaries). The pipeline parses, updates counters and releases the block. Separate goroutines: sender (R-10), HEP outputs (R-15), status server (R-17), clock (R-11). They talk to the pipeline only through bounded channels and snapshots taken at each batch tick. Default `GOMAXPROCS=1` (configurable through `limits.max_procs`).
  - Flows and dialogs live in slabs (slices of fixed-size structs grown in chunks of 1,024 up to the configured cap) with free lists; maps go from fixed-size keys (`[16]byte` address + port, Call-ID hash) to slab indices, so lookups never allocate.
  - SIP messages are parsed in place over the ring bytes; only messages that will be forwarded are copied, once, into a batch arena (a reusable byte buffer reset per batch).
  - Benchmarks assert `testing.AllocsPerRun == 0` for the RTP, RTCP and SIP-index paths.
- **Rationale**: One owner means no locks on the hot path and deterministic behavior in golden tests (the same capture always gives the same result). Go maps with value-type keys and slab indices avoid garbage on every packet, which keeps garbage collection rare and the CPU budget reachable (D1).
- **Alternatives considered**: One pipeline per interface with shared state behind locks (locks on every packet, non-deterministic ordering across interfaces); `sync.Pool` per packet (still allocates under pressure, harder to bound).

## R-05. SIP parsing and forwarding (FR-006, FR-007, FR-009)

- **Decision**: `internal/sip` (shared with the collector in 002) is a strict, zero-copy parser: start line, header index (offsets into the message, compact forms normalized, folded headers joined), body located by `Content-Length` (required on streams, optional on UDP). Limits: `sip.max_message_bytes` (default 65,535), 128 headers, 8 KiB per header. Extracted fields: method or status code, Call-ID, From/To URI and tag, CSeq number and method, top Via branch, Contact, User-Agent, Reason, `Session-Expires`, and up to 16 configured custom headers. Raw bytes are forwarded unchanged (Principle I).
  - **Tracked calls**: an INVITE outside a known dialog creates a dialog. Every message with a tracked Call-ID (responses, ACK, CANCEL, BYE, re-INVITE, UPDATE, PRACK, INFO, REFER, in-dialog NOTIFY) is forwarded whole.
  - **Non-INVITE traffic** outside dialogs: by default counted per (source IP, method or response class, transport) in a table of up to 4,096 rows per batch window; rows beyond that go to an `other` row and increase `non_invite_overflow`. `sip.non_invite.mode: full` forwards every message; `sample` forwards 1 in `sample_every` (default 100) per method.
  - Parse failures are counted by reason (`sip_parse_errors{reason}`). The message is still forwarded raw when a lenient scan finds a tracked Call-ID; otherwise it is only counted.
- **Rationale**: Parsing at the edge lets the collector index without re-parsing, and keeping the raw bytes preserves trace fidelity. Summarizing non-INVITE traffic is what keeps scanners and OPTIONS keepalives from flooding the batches (SC-005).
- **Alternatives considered**: Forwarding everything and parsing at the collector (network and collector cost grow with scanner traffic); a third-party SIP stack (heavy, allocation-prone, larger attack surface).

## R-06. SDP and expected media (FR-008)

- **Decision**: `internal/sdp` parses session- and media-level `c=`, `m=`, `a=rtpmap`, `a=sendrecv|sendonly|recvonly|inactive`, `a=rtcp`, `a=rtcp-mux`, `a=ssrc` and the presence of `a=crypto`/`a=fingerprint` (to mark SRTP/DTLS-SRTP), with limits of 16 media sections and 64 attributes per section. Each offer/answer exchange yields, per media section, the endpoint (address, port) announced by each side. Re-INVITE and UPDATE replace the expected endpoints of the matching media section index; a port of 0 closes it. Flows already observed keep their counters and get the new direction attribute; they are never duplicated.
  - **NAT**: a packet that does not match an announced endpoint but arrives at a local announced port from an address other than the announced remote one is matched by the local side (the port this host owns) and flagged `sdp_address_mismatch` with both addresses, as the terminology defines.
  - **Clock rates for jitter**: from `a=rtpmap`, falling back to the static payload type table of RFC 3551. When no rate is known, jitter is reported as unknown, not as zero (Principle I).
- **Rationale**: Following only announced flows is Principle II; matching by the locally owned port handles the common NAT case on SBCs and media servers.
- **Alternatives considered**: Following every UDP flow in the RTP range (counts unrelated traffic and needs much larger tables).

## R-07. TCP, WebSocket and fragment reassembly (FR-006)

- **Decision**: `internal/stream` reassembles TCP per 4-tuple in order using sequence numbers, with a bounded out-of-order hold (8 segments). Limits: 1,024 concurrent streams (`sip.tcp.max_streams`), 64 KiB buffer per stream (`sip.tcp.max_buffer_bytes`), idle timeout 5 minutes. It splits SIP messages by `Content-Length`; several messages in one segment and one message across segments are both handled. Segments on SIP ports that start with a TLS record header (content type 20-23, version 3.x) are not parsed: they are counted as `sip_parse_errors{reason="tls_record"}` and dropped (edge case: TLS that cannot be decrypted). On a gap that cannot be filled, the stream resynchronizes on the next SIP start line and counts `tcp_resync`. WebSocket (RFC 6455) frames on `ws_ports` are unmasked and their payloads are passed to the SIP parser; the HTTP upgrade is recognized and skipped. IPv4 and IPv6 fragments are reassembled with `internal/netpkt` (from 012) with a table of 256 datagrams and a 2 s timeout. Every limit has a drop counter.
- **Rationale**: These are the edge cases listed in the spec, and the bounds come from Principle III. Resynchronizing on a start line recovers from capture loss without holding memory.
- **Alternatives considered**: gopacket's tcpassembly (012 decided against gopacket; it allocates per packet).

## R-08. RTP and RTCP measurements (FR-011, FR-013)

- **Decision**: `internal/rtp` keeps, per flow and direction, the fields listed in FR-011. Sequence tracking follows RFC 3550 Appendix A.1 (extended sequence numbers, `MAX_DROPOUT` 3000, `MAX_MISORDER` 100, probation of 2 packets), which also handles wraparound and SSRC restarts. Loss = expected − received, never negative (duplicates are counted apart). Burst loss is the longest run of missing sequence numbers. Jitter follows RFC 3550 section 6.4.1 using the kernel timestamps and the clock rate from R-06. An SSRC change starts a new SSRC segment under the same flow, keeps the previous totals and adds an entry to the SSRC history (up to 8 per flow). Silence periods are gaps between consecutive packets longer than `rtp.silence_threshold` (default 1 s), kept as count, total and longest, plus the last 16 periods with start and length. SRTP flows are measured the same way from the clear RTP header.
  - `internal/rtcp` parses compound packets: SR, RR (report blocks), SDES CNAME only, BYE, and XR VoIP Metrics (RFC 3611 block type 7). Each report is forwarded with its parsed values and its raw bytes (up to 1,500 bytes; SRTCP packets are forwarded raw and marked encrypted).
- **Rationale**: Using the RFC algorithms is required by SC-002 (loss within 0.1 points, jitter within 1 ms of the reference calculation) and by the terminology. The golden reference uses an independent implementation of the same appendix written in the test.
- **Alternatives considered**: Computing jitter at the collector from per-packet times (would require sending per-packet data and break the network budget).

## R-09. Dialog lifecycle, timeouts and table bounds (FR-010, edge cases)

- **Decision**: Dialog states: `early` (INVITE seen), `confirmed` (2xx seen), `terminating` (BYE or CANCEL seen), `closed`. A dialog closes when the BYE or CANCEL transaction gets its final response (or 32 s after the request without one), on a final non-2xx response to the initial INVITE, or by timeout, with the defaults from the clarification session: no RTP or RTCP in either direction for 5 min after answer; `Session-Expires` + 32 s without a refresh when a session timer was negotiated; absolute maximum 24 h; unanswered dialogs 3 min after their last message. The close reason is sent with the dialog's final record. Timers are checked once per second over a timer wheel (no per-dialog goroutines or timers). Caps: 5,000 dialogs, 20,000 flows. On a full table, the oldest entry with no packets in the last 30 s is evicted; if none is idle, the new entry is refused. These increase `evictions{table}` or `drops{reason="table_full"}`.
  - **Flow candidates**: RTP in the configured ranges that matches no expected flow (early media, RTP before SDP) is held as a candidate with counters only, up to 1,024 candidates, for 2 s. A matching SDP promotes the candidate with its counters; otherwise it expires and is counted.
- **Rationale**: Applies the timeouts and caps agreed in clarification, and sets the bound for the candidate buffer that the spec left open.
- **Alternatives considered**: Per-dialog `time.Timer` (allocation and goroutine churn at 50 calls/s).

## R-10. Transport, failover and queue (FR-017 to FR-020, SC-004, SC-006)

- **Decision**:
  - **Connection**: TLS 1.3 only, ALPN `aztarn-agent/1`, client certificate from enrollment, server certificate verified against the collector CA saved at enrollment. Framing and messages are in [contracts/agent-protocol.md](./contracts/agent-protocol.md).
  - **Failover**: `collector.addresses` is an ordered list. The agent connects to the first that answers; on failure it walks the list in order, with exponential backoff (base 1 s, factor 2, cap 60 s, ±20 % jitter) once the whole list has failed. While connected to a non-first address it probes the first one every 5 minutes and moves back at a batch boundary. Status shows the active address.
  - **Batches**: built by the pipeline every `batch.interval` (default 1 s) or when the open batch reaches `batch.max_bytes` (default 256 KiB uncompressed), encoded as Protobuf and compressed with zstd (fastest level, reused encoder), with a sequence number per agent boot.
  - **Queue**: one in-memory queue of encoded batches limited by total encoded size, default 8 MiB (`queue.max_bytes`). Batches stay in the queue until the collector acknowledges them (at-least-once; the collector deduplicates by sequence number, 002 FR-004). When full, the oldest batch is dropped and its contents are added to `drops{reason="queue_full"}`, which travel in the next batch's drop records.
  - **Versions**: the agent offers the protocol versions it implements (current and previous, FR-020); the collector chooses one in `HelloAck`.
- **Rationale**: Failover with one shared queue is the clarified behavior. Holding batches until acknowledgment makes short outages lossless (User Story 3) without disk. At 100 calls the encoded stream is about 150-200 KB/s before compression; after zstd it must stay within the 4 KiB/s per call budget set in 012 (measured by `make bench`).
- **Alternatives considered**: gRPC (large dependency tree, HTTP/2 framing not needed for one bidirectional stream; the constitution fixes length-prefixed Protobuf); QUIC (UDP, more firewall friction).

## R-11. Clock status and offset (FR-015, FR-016)

- **Decision**: Host clock status from `adjtimex(2)` with `modes = 0` (`unix.Adjtimex`): synchronization state (`STA_UNSYNC`, return value `TIME_ERROR`), estimated error, maximum error, offset and status bits; read at connection and every 60 s. Offset to the collector: NTP-style four-timestamp probes (agent send t1, collector receive t2, collector send t3, agent receive t4) inside the protocol, 8 probes at connection and every `clock.offset_interval` (default 5 minutes, settling the item left open in clarification), keeping the probe with the lowest round trip: offset = ((t2 − t1) + (t3 − t4)) / 2, sent with round trip and sample count. Clock steps are detected by comparing `CLOCK_REALTIME` and `CLOCK_MONOTONIC` deltas each second; a difference above 50 ms is reported as a step with its size. Packet timestamps are never adjusted by the agent (Principle I; correction happens at the collector, 002 FR-009).
- **Rationale**: Uses only kernel data and the existing connection; no NTP client and no new port.
- **Alternatives considered**: Reading chrony or ntpd control sockets (daemon-specific, more privileges).

## R-12. Enrollment and identity (FR-017, User Story 2)

- **Decision**: The token printed by the collector (011) is a base64url string carrying the token ID, a 256-bit secret, the collector CA's SHA-256 SPKI pin and the enrollment address. `aztarn agent enroll` (or the first `run` when `enrollment.token` is set) generates an ECDSA P-256 key locally, builds a CSR, opens TLS with ALPN `aztarn-enroll/1` to the same collector port, verifies the server chain against the pinned CA, and sends `EnrollRequest{token_id, secret, csr, hostname, agent_version}`. On success it writes `agent.key`, `agent.crt` and `ca.crt` to `/var/lib/aztarn/agent/` with mode 0600 (directory 0700, owned by the service user) using write-to-temp, fsync and rename, and drops the token from memory. Errors map to stable codes (expired, used, unknown, CA mismatch). Token errors retry no faster than once per minute with the connection backoff, because they will not fix themselves. Renewal: at two thirds of the certificate lifetime, over the mutual-TLS connection, with a new key pair (`RenewRequest`). A revoked or unknown certificate (TLS alert `certificate_revoked` or `bad_certificate`, or `Reject{code}`) leaves the agent idle, logging AZ-1013 at most once per backoff step (User Story 2, scenario 4).
- **Rationale**: The key never leaves the host, the token is single use, and the CA pin protects the first connection against interception. These are the agent's only disk writes outside 010 captures. Constitution 1.0.1 allows them (Principle III and the agent budget). They happen at enrollment and renewal only, outside the steady-state window measured by the `agent.disk_writes` budget.
- **Alternatives considered**: Collector-generated keys (the private key travels over the network); trust on first use without a pin (the first connection can be intercepted).

## R-13. Privileges and limits (FR-024, FR-027, FR-028, FR-031)

- **Decision**: The unit from 011 starts the agent as user `aztarn` with `AmbientCapabilities=CAP_NET_RAW`. At start the agent checks the kernel version (`uname`; below 3.2 it refuses with AZ-1001 and a pointer to HEP or heplify), opens all packet sockets and the status socket, then reduces its capability sets to `CAP_NET_RAW` only (permitted and effective; inheritable and ambient cleared; bounding set reduced with `PR_CAPBSET_DROP`) and sets `PR_SET_NO_NEW_PRIVS`. `CAP_NET_RAW` is kept so a socket can be re-opened after an interface is removed and recreated. If started as root (manual runs), it switches to the configured user after opening sockets, keeping only `CAP_NET_RAW` through `PR_SET_KEEPCAPS`. Memory: `debug.SetMemoryLimit(limits.memory_soft)` (default 20 MiB) plus the unit's `MemoryMax` (default 64 MiB in 011). CPU: `GOMAXPROCS` from `limits.max_procs` (default 1) and the unit's `CPUQuota`.
  - The agent has no code path to execute programs, open paths received from the network, apply remote configuration or replace its binary: the protocol has no message types for these (closed set, R-14), and a test checks the message registry against the allowed list.
- **Rationale**: Least privilege (Principle IV) and hard limits (Principles II and III).
- **Alternatives considered**: Running as root with seccomp only (more privilege than needed).

## R-14. Instructions from the collector (FR-022, FR-023)

- **Decision**: Exactly four instruction messages: `StartCapture`, `StopCapture`, `StartLiveForward`, `StopLiveForward`. Each start carries an ID, a target (a call by Call-ID, or match criteria for capture rules: numbers already normalized by the collector, media endpoints), `max_duration` and `max_bytes`. The agent checks them against its local maximums (`instructions.capture.max_duration` default 1 h, `max_bytes` default 100 MiB; `instructions.live.max_duration` default 30 min, `max_bytes` default 50 MiB) and uses the smaller value. Enforcement uses the agent's monotonic clock and its own byte counters, independent of the collector; when the connection drops, live forwards stop immediately and captures stop at their own limits. `instructions.capture.enabled` and `instructions.live.enabled` (default false, so the conservative default of Principles IX and XIV holds; the installer asks whether to enable each one) reject with `InstructionResult{status=refused, code=AZ-1031}` when false.
  - Live forward sends full RTP packets of the call (from the full-length set, R-03) in `MediaChunk` messages on the same connection, outside the batch queue, with its own 1 MiB buffer that drops on overflow.
  - On-demand capture hands full packets to a `CaptureSink` interface. 001 delivers enforcement, matching and an in-memory sink used in tests; the quota-limited disk writer, rotation and retrieval belong to 010 (FR-008, FR-009).
- **Rationale**: The closed set of Principle IV, with limits enforced locally (010: agents stop capturing even if the collector is unreachable).
- **Alternatives considered**: A generic command message with a type string (open-ended, harder to audit).

## R-15. HEP v3 output (FR-021)

- **Decision**: Uses the encoder in `internal/hep` (012). Each destination (`hep.destinations[]`) has its own goroutine, node ID, password (chunk 0x000e), transport (UDP, TCP or TLS with optional CA), queue (default 1 MiB, drop oldest) and counters. Sent: SIP messages (protocol type 1) and RTCP reports (protocol type 5, raw) with capture timestamps and addresses, plus the correlation ID chunk (0x0011) set to the Call-ID for RTCP when known. Failures never block the pipeline: the pipeline offers packets to each destination's queue without waiting.
- **Rationale**: Isolation between outputs is required by User Story 5, scenario 2.

## R-16. Configuration (FR-005, FR-026)

- **Decision**: YAML file `/etc/aztarn/agent.yaml`, parsed with `go.yaml.in/yaml/v3` with unknown keys rejected. Every key can be overridden by `AZTARN_AGENT_<PATH>` (upper case, dots to underscores). Struct tags `yaml`, `default`, `reload:"sighup|restart"` and `doc` feed the generated configuration reference (012 R-13). `aztarn agent --check-config` validates, prints errors with key paths and exits non-zero. On `SIGHUP`, keys marked `sighup` apply atomically (the pipeline receives the new values between blocks; keys that affect the filter rebuild and re-attach it); keys marked `restart` that changed are logged with AZ-1042 and ignored until restart. Full key list: [contracts/configuration.md](./contracts/configuration.md).
- **Rationale**: Principle IX.
- **Detection**: Automatic detection of interfaces and listening SIP ports (FR-005) belongs to the 011 installer, which reads the host's interfaces and listening sockets and writes `capture.interfaces` and `capture.sip.ports`. The agent has no detection mode.

## R-17. Local status socket and CLI (FR-025, User Story 4)

- **Decision**: Unix stream socket `/run/aztarn/agent.sock` (directory from the unit's `RuntimeDirectory`, mode 0750), socket mode 0660, group `aztarn`. The server also checks `SO_PEERCRED`: UID 0 or a member of the service group, otherwise it closes the connection. One request per connection, newline-delimited JSON, 1 s timeout, at most 4 concurrent connections. `aztarn agent status` prints a translated human view (catalog keys, en/es) or JSON with `--json`. Schema: [contracts/cli.md](./contracts/cli.md).
- **Rationale**: Local troubleshooting without any network listener (Principle IV); the credential check guards against a misconfigured directory mode.

## R-18. Self metrics and logging (FR-029, FR-030)

- **Decision**: Counters and gauges are kept in a fixed registry (`internal/agent/metrics`) and sent every 60 s in an `AgentMetrics` message inside the batch. Names, types and labels are in [contracts/metrics.md](./contracts/metrics.md) and generate the metrics reference. CPU from `getrusage(RUSAGE_SELF)`, memory from `/proc/self/statm`. Logs use `log/slog` with a JSON handler to standard error (journald). A rate-limiting handler allows each message key at most 10 times per minute and then logs one summary with the suppressed count. No log call exists on the per-packet or per-message path; a `make check` rule rejects `slog` calls in `internal/agent/pipeline`, `internal/rtp`, `internal/rtcp` and `internal/sip`.

## R-19. Dependencies and licenses (Principle XII)

| Module | Use | License |
|---|---|---|
| `golang.org/x/sys` | AF_PACKET, mmap, poll, adjtimex, prctl, capset, SO_PEERCRED | BSD-3-Clause |
| `golang.org/x/net/bpf` | cBPF assembler and test VM | BSD-3-Clause |
| `google.golang.org/protobuf` | agent protocol messages | BSD-3-Clause |
| `github.com/klauspost/compress/zstd` | batch compression (pure Go, also used by 003) | BSD-3-Clause |
| `go.yaml.in/yaml/v3` | configuration (already chosen in 012) | MIT / Apache-2.0 |

Developer tools only, pinned in `tools/devtools/go.mod`: `github.com/bufbuild/buf` (Apache-2.0) and `google.golang.org/protobuf/cmd/protoc-gen-go` (BSD-3-Clause) to generate Go code from `internal/proto/agent/v1/agent.proto`; the generated code is committed. No runtime outside Go.

## R-20. Testing approach (Testing Requirements, Principle VI)

- **Golden stages** registered by this feature (012 data model): `sip` (ordered SIP messages with timestamps and extracted fields), `counters` (per-flow, per-direction counters at dialog close), `rtcp` (parsed reports), `dialogs` (close reasons, NAT mismatch flags, SSRC history). The stages run the pipeline over the capture through a `PacketSource` that reads pcapng (no kernel needed), with the fake clock.
- **Golden cases** listed in the spec's Testing Requirements are added through `make golden-add`, built with the synthetic generator (012) where no field capture exists; one-way media, burst loss, wraparound and SSRC change are generated deterministically.
- **Filter tests**: the generated cBPF programs run in `x/net/bpf.VM` against every packet of the golden corpus and against crafted packets (VLAN, QinQ, IPv6, fragments, rtcp-mux, STUN, DTLS, CSRC, extensions); the expected snap length comes from an independent Go reference function.
- **Fuzz targets**: `FuzzSIP`, `FuzzSDP`, `FuzzRTPHeader`, `FuzzRTCP`, `FuzzTCPReassembly`, `FuzzWebSocket`, `FuzzHEPEncodeDecode` (round trip), `FuzzFilterVsReference` (filter VM against the reference function), `FuzzProtocolFrame` (collector-to-agent messages are untrusted input), `FuzzStatusRequest`, `FuzzToken` (enrollment token decoder).
- **Integration** (suite `integration`, network namespace per 012 R-05): real AF_PACKET capture of `aztarn replay --iface` traffic; enrollment against a test collector stub with a test PKI; listening socket check through `/proc/net/{tcp,tcp6,udp,udp6,raw,packet}` matched against the agent's socket inodes (SC-003); outage tests with the stub stopped for less and more than the queue capacity (User Story 3); HEP output to a HEP decoder stub; status socket permission checks with three users.
- **Benchmarks**: `BenchmarkRTPPath`, `BenchmarkRTCPPath`, `BenchmarkSIPIndex`, `BenchmarkFilterVM` (ns per packet, `AllocsPerRun == 0`); the system profile in `bench/profiles/reference.yaml` (012) measures `agent.cpu`, `agent.rss`, `agent.disk_writes` and `agent.net_per_call`; a flood profile at 10,000 SIP requests per second from one source measures SC-005 against a SIP responder in the namespace, once with the agent running and once without.
