---
title: Collector troubleshooting
section: 8
status: complete
---

# Collector troubleshooting

Start with the collector's own view, its log and its counters:

```bash
aztarn collector status
journalctl -u aztarn-collector --since "1 hour ago"
curl -s http://127.0.0.1:9062/metrics
```

Every error carries an AZ code, explained in the [error code reference](../reference/error-codes.md).

## The collector does not start

- **AZ-1140, AZ-1141**: the configuration is not valid; every key is listed.
- **AZ-1101**: `state.dir` is missing, or its mode is wider than 0700.
- **AZ-1102**: the CA or the server certificate in `state.dir` is unreadable or inconsistent. Restore the directory from a backup instead of deleting files: with a new CA, every agent has to enroll again.
- **An address in use**: another process has the port of `agents.listen`, `observe.listen` or `hep.listen`; `ss -lntup` shows it.

## An agent does not appear

`sudo aztarn collector agent list` shows whether it is enrolled and connected.

- Not listed: it never enrolled. Its token may have expired or been used; `collector_enrollments_total` counts attempts by result.
- Disconnected: look at the agent's view, as described in [Agent troubleshooting](agent-troubleshooting.md). `collector_agent_handshake_refused_total` counts refused connections by reason.
- Its log shows AZ-1020: the shards did not take its data within 5 seconds. The agent keeps the data and sends it again. Look at `collector_shard_inbox_items` and at the CPU of the collector.

## HEP does not arrive

`collector_hep_refused_total` counts refused packets by reason. No packet is logged.

| Reason | What to check |
|---|---|
| Nothing is counted | The packets do not reach the port: address, firewall, and that `hep.sources` has an entry, since no port opens without one |
| `hep_unknown_source` | The sender's address is in no `addresses`; look for address translation on the path |
| `hep_wrong_key` | The key differs, or the sender does not send one |
| `hep_v2_needs_no_key` | The sender uses HEP v2 and the source has a key: change the sender to version 3 |
| `hep_unknown_node_id` | The capture ID is not in `node_ids` |
| `hep_unsupported_type` | The payload is neither SIP nor RTCP; logs and other types are not used |
| `hep_queue_full` | Packets arrive faster than they are processed |
| `hep_malformed`, `hep_rtcp_malformed`, `hep_stream_malformed` | The packet or the stream could not be decoded |

## Messages in an unexpected order

The collector orders by the rules of SIP first and by corrected time second; see [Ordering](../overview/collector.md#ordering). Look at the corrections of the nodes in the call:

- **Not corrected**: a HEP node without enough messages in common with an agent. Its messages are ordered against other nodes by its own clock. Synchronize that clock, or capture the same traffic with an agent.
- **Estimated with a low confidence**: few common messages, only one direction, or variable transit.
- **Order conflict**: the rules contradict each other, for example when two calls reuse a Call-ID and its tags. `collector_drops_total{reason="order_conflicts"}` counts them.

## Messages are missing

1. **A part of the path was not captured.** Compare the nodes listed in the call with the nodes on its path.
2. **The call is partial.** Its start came before the capture, or its INVITE was dropped.
3. **The agent dropped them.** `collector_agent_drops_total` sums what agents report; `aztarn agent status` shows it for one node.
4. **The collector dropped them.** `collector_drops_total` has the reason; see [Collector limits](collector-limits.md). A call over its limits shows how many messages of each method were not kept.
5. **They arrived late.** Messages after `assembly.late_window` are counted as `late_dropped`. An agent that was disconnected sends its queue when it returns: a longer window accepts more of it.

## The same message appears twice

- On **one** node it is a retransmission and is marked as such.
- On **two** nodes, the copies are not joined when their corrected times are more than `assembly.dedup_window` apart, which points to a node without correction, or when a proxy changed the message. A forwarded message has another Via branch and is a hop of its own.

If one host is captured twice, by an agent and by HEP, it counts as two nodes and its messages show two observations.

## Offsets and clock events

- **AZ-1170**: the measured or estimated offset of a node is above `clock.offset_threshold`. The times are corrected; the event says that the node's clock differs from the collector's. If every node shows a similar offset, look at the clock of the collector.
- **AZ-1171**: the offset changed by more than `clock.step_threshold` at once, for example when a time service corrected the clock.

`collector_node_clock_offset_seconds` has the current offset of each node.

## Not ready

`/readyz` and the status name the condition:

- `sink`: storage does not accept writes (AZ-1160). Calls are still assembled and live events still arrive; closed calls wait in the write queue.
- `write_queue`: the queue is above `observe.ready_queue_pct`. When it is full, the oldest records are dropped (AZ-1161).
- `agent_listener`: the agent port is not open.
- `storage_paused`: the free space of `storage.disk.path` is below `storage.disk.min_free_pct`, or the stored data reached `storage.disk.max_bytes` (AZ-1210). Closed calls wait in the write queue and live events still arrive. Free space, or shorten a retention and reload: writes resume within a minute. With `storage.disk.early_drop`, the oldest days are dropped instead, down to `storage.disk.early_drop_min_days`, each with an event (AZ-1214). The reason `not_measured` means that no limit can be measured: check that the collector can see the path.

## Findings and trunks

- **AZ-1510**: `definitions.json` cannot be read. The collector works with the default rules and without trunks, leaves the file as it is and refuses changes (AZ-1507). Restore the file from a backup and restart, or begin again with `aztarn collector definitions reset`.
- **AZ-1511**: a minute had more combinations of node, trunk and destination than `limits.quality_keys`. The rest is counted under `other`, and the totals are complete.
- **AZ-1512**: a rule failed on a call. The call is stored with its other findings, and that rule appears as not evaluated.
- **AZ-1513**: the write queue is filling, so calls are stored without evaluating the rules. Open one of them and use **Evaluate again** once the storage is up to date.
- **A call has no trunk**: its address is in no network of a trunk that is enabled. [Trunks](../administration/trunks.md) lists the addresses with many calls and no trunk. Calls that ended before the trunk existed keep what they had.
- **A rule is never evaluated**: open **Not evaluated** in the diagnostics of a call. It says what was missing, for example media that no node captured.

## Legs that are not linked

Open one of the calls. **What each method observed** says why each method made no link; [the reasons](../concepts/correlation.md#when-there-is-no-link) explain what to do.

- **AZ-1610**: a platform refused the account, or its certificate is not valid. Correct `correlation.platforms` or `manager.conf` and reload.
- **AZ-1611**: a platform does not answer. The collector tries again by itself, and the other methods go on.
- **AZ-1612**: a platform sends events without Call-IDs. Add `channelvars = CHANNEL(pjsip,call-id)` to its `manager.conf`: see [Asterisk](../integrations/correlation-sources.md#on-the-side-of-asterisk).
- **AZ-1613**: calls without a relation have the same value in a header. It is not used, and its links were withdrawn. The [settings](../administration/correlation-settings.md#header-values-that-are-not-used) show the value.
- **AZ-1614**: `correlation.max_bytes` was reached and the oldest legs were forgotten. If it returns, raise it.

If legs that do not belong together are linked, reject the link, and look at what it is based on: it is usually a header.

## Collecting a diagnostic bundle

```bash
aztarn collector status --diag > collector-diag.json
```

The bundle holds the status, the effective configuration, the nodes, the metrics, the last 200 events, the verification of the audit files, and build and runtime information. HEP keys appear as `<redacted>`; tokens, private keys and passwords are never in it, nor the names of people and their groups. It does contain node names and the addresses of your configuration: read it before you share it.
