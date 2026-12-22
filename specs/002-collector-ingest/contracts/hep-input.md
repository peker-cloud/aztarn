# Contract: HEP Input

## Listeners

| Key | Default | Notes |
|---|---|---|
| `hep.listen.udp` | empty (closed) | No default bind address; set an internal address, for example `192.0.2.5:9064` |
| `hep.listen.tcp` | empty (closed) | HEP v3 only |
| `hep.listen.tls` | empty (closed) | HEP v3 only; TLS 1.2 or later; server certificate from `hep.tls.cert_file` and `hep.tls.key_file`, or the internal CA server certificate when unset; no client certificate |

A listener opens only when its address is set and `hep.sources` has at least one entry. `--check-config` reports a listener without sources as AZ-1140.

## Sources

```yaml
hep:
  sources:
    - name: edge-proxy            # [a-z0-9-], unique
      addresses: [192.0.2.10/32]  # required, at least one CIDR
      node_ids: [2001]            # optional; allowed HEP capture IDs
      key_env: AZTARN_HEP_KEY_EDGE_PROXY   # or key_file; one of key_env, key_file, no_key
    - name: core-proxy
      addresses: [192.0.2.20/32]
      key_file: /etc/aztarn/hep-core-proxy.key  # mode 0600; read again on SIGHUP
    - name: old-pbx
      addresses: [198.51.100.0/28]
      no_key: true                # shown as unauthenticated in node status
```

Exactly one of `key_env`, `key_file` or `no_key: true` is required. A key from `key_env` is read at start, because the environment of a running process does not change; rotating it needs a restart. A key from `key_file` is read again on `SIGHUP`, so it can be rotated without a restart. An unset variable or unreadable file is AZ-1140 with the key path. Overlapping CIDRs across sources are AZ-1140.

## Packet checks (in order)

| # | Check | On failure (counter `collector_hep_refused_total{reason}`) |
|---|---|---|
| 1 | Size ≤ 64 KiB and decodes (`internal/hep`) | `hep_too_large`, `hep_malformed` |
| 2 | Source address in a source's CIDRs | `hep_unknown_source` |
| 3 | Version 2 only for `no_key` sources | `hep_v2_needs_no_key` |
| 4 | For keyed sources: auth key chunk equal to the key (constant time) | `hep_wrong_key` |
| 5 | Capture ID in `node_ids` when set | `hep_unknown_node_id` |
| 6 | Capture timestamp present and non-zero | `missing_timestamp` |
| 7 | Payload type 1 (SIP) or 5 (RTCP) | `hep_unsupported_type` |
| 8 | UDP only: queue not full | `hep_queue_full` |

Nothing is logged per packet. The node status shows its last refusal reason and time for refusals after check 5, when the packet has shown its source with the key (or comes from a `no_key` source). Refusals at checks 1 to 5 are only counted, so packets without the key cannot create node entries.

Keys are compared as SHA-256 hashes in constant time, so the comparison does not reveal the key length either.

## Payloads

- **SIP (type 1)**: parsed with `internal/sip` and `internal/sdp` into the same input item as agent SIP. The node is `<source>/<capture id>`. A payload that does not parse as SIP or has no Call-ID is `hep_malformed`; a Call-ID over 1,024 bytes is `call_id_too_long`.
- **RTCP (type 5)**: binary RTCP (first byte version 2) is parsed with `internal/rtcp`. A JSON object is decoded with a strict decoder into the same report:
  - at most 16 KiB;
  - known fields only: `sender_information`, `report_blocks[]` with `source_ssrc`, `fraction_lost`, `packets_lost`, `highest_seq_no`, `ia_jitter`, `lsr`, `dlsr`, plus `ssrc`, `type`, `report_count`;
  - unknown fields ignored;
  - wrong types → `hep_rtcp_malformed`.

  The report joins its call by the HEP correlation ID chunk when it holds a Call-ID, otherwise by flow key.

## TCP and TLS framing

Each packet starts with `HEP3` and a 16-bit big-endian total length (≤ 64 KiB). A wrong magic or length closes the connection (`hep_stream_malformed`). Idle connections close after 5 minutes. At most 256 concurrent HEP connections; one more is closed at once (`hep_connection_limit`). A connection from an address outside every source's CIDRs is closed at accept (`hep_unknown_source`, counted once).

A full shard inbox makes a stream wait, which slows its sender; UDP packets that do not fit the queue are dropped (`hep_queue_full`). On stop, the listeners close and packets already queued are still routed.

## Node clock

A HEP node has no measured offset. Its offset is estimated in the shards from messages also seen on an agent node (research R-10); node status copies the estimate every second.
