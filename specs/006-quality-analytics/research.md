# Research: Quality Metrics, Call Diagnostics and Analytics

Decisions for [plan.md](./plan.md). Each one names the requirements it serves.

## R-01. The agent does not change (FR-039, SC-011)

- **Decision**: Everything is derived in the collector from what agents already send: cumulative counters of each stream about once per second, every RTCP report, all SIP, and the drops of the agent. No change of the protocol and no new agent version.
- **What this costs**: Early media is told apart with the precision of one batch (1 s by default), because the split is the last snapshot before the answer. The mean jitter is the mean of the values per step, and the maximum is the largest value seen in a snapshot. Both are documented where they are shown.
- **Rejected**: Counting per phase in the agent. More exact, but the agent is at its memory limit (001 T110), and a second is enough to read a call.

## R-02. Time series (FR-004, FR-024)

- **Decision**: While a call is active, each stream of each node keeps one point per step: packets, bytes, lost and jitter of that step, as differences between snapshots. The step is 5 s and there are at most 240 points. When a stream reaches 240, neighbors are joined and its step doubles, so a call of 24 h has 135 points of 640 s or more, and never a cut series.
- **Memory**: a point takes 16 bytes. A stream at its limit takes 3.8 KiB, and a call seen by two nodes 15 KiB. 5,000 calls that all last over 20 minutes take 75 MiB; with the mean of the benchmark (100 s) they take 6 MiB. All series together have a limit (`analysis.series_max_bytes`, 96 MiB); above it, new streams have no series, which is counted and shown as "not kept", and the series that exist join neighbors in place of growing.
- **Stored** in the detail block as columns of differences (`StreamSeries`), which zstd reduces well. Expected about 0.4 KB for the call of the benchmark; measured with the profile `storage-size`.
- **A snapshot that jumps** (batches lost, a reconnection): the difference is placed in the step where it arrived, and the step is marked as covering a gap.
- **Rejected**: Points for each second (five times as much for a chart that is not readable at that detail). Truncating long calls.

## R-03. One analysis for close, re-evaluation and golden cases (FR-014, FR-018, Principle VI)

- **Decision**: `internal/analysis` receives the summary and the `CallDetail` of a call, the same ones that are stored, and nothing else. The closer calls it before encoding; re-evaluation decodes a stored block and calls the same function; the golden stage does the same. What a rule needs and the block did not have is added to the block: the snapshot at the answer, the series, the coverage of R-04 and the drops of each node during the call.
- The package knows nothing of the collector, the database or HTML. A rule is one file with its test: ID, version, parameters with limits, what it needs, `Evaluate`. A panic in a rule is caught, counted, and reported as `not_evaluated: failed`.
- **SDP** is parsed again from the stored messages, with the parser of 001, to know hold, codecs and addresses over time.
- **Budget**: 1 ms per call on average (SC-004). Most of the work is SDP, two to four messages per call.
- **Under pressure** (write queue above its threshold, as deep search measures it) rules are skipped with the reason `pressure`. Metrics are always computed, because they are part of the row and the statistics are made of them. The class of the media (`media_class`) is a metric, so the share of one-way media does not depend on the load.
- **Rejected**: Analyzing `assembly.Call` directly. Faster, but a second implementation would be needed for stored calls, and the two could disagree.

## R-04. Knowing that something absent could have been seen (FR-025, SC-006, SC-014)

The agent sends nothing for a stream that was announced and never arrived. An absence can mean: the media did not flow, it went by another way, the capture sees one direction only, or the RTP ports are outside the configured ranges. Only the first is a finding.

- **Decision**: A node **covers** the media between two addresses when it can be shown that it sees both directions between them:
  - `rtp`: the node counted RTP from each address to the other, in this call or in the last 24 h;
  - `sip`: in this same call, the node saw SIP sent by one of the two addresses and SIP sent to it.
- `media.one-way` accepts either, on a node that counted RTP in the other direction. That node demonstrably counts RTP in this call, so ports and capture work.
- `media.none` needs `rtp`. `sip` is not enough: with no packet at all, a wrong port range would look the same.
- Coverage belongs to the **pair** and not to one address. A phone that usually talks through the server and today sends its media directly to another phone is covered with the server, and not with the other phone: that call gives no finding.
- Consequence, documented: `media.one-way` works from the first call. `media.none` works for a pair of addresses after its first call with media.
- What remains: SIP that passes through a node in both directions while one direction of the RTP goes by another route. With basis `sip` the finding has a confidence of 0.7, with `rtp` 0.9, and the basis is shown. The numbers are our choice, and documented as such.
- Both rules look only at the intervals in which the addresses in force (SDP) were covered, neither side was on hold, and the node reported no drop of RTP or of batches. If the longest interval is shorter than the minimum duration, the result is `not_evaluated` with the reason that shortened it.
- **Reasons** (fixed list): `short`, `not_answered`, `no_media_point`, `not_covered`, `one_direction_observed`, `node_dropped`, `partial_call`, `on_hold`, `not_voice`, `no_rtcp`, `codec_without_reference`, `no_sdp`, `pressure`, `overflow`, `failed`, `disabled`.
- **Drops of a node** that can hide media, on the collector's clock: `batches_lost` (a jump in the sequence of batches), `agent_restarted` (between two starts), `table_full` (streams that the agent had no room for), `kernel` (packets that the kernel dropped, between two reports of the agent), and `not_received` (the node was behind when the call was closed). Packets that were not RTP, SIP fragments and candidates that expired are not drops of media.
- **Table of coverage** in memory: node, pair of addresses without ports, and last time in each direction; at most 65,536 entries, the oldest leaves first. It is not kept over a restart: the first calls fill it again.
- **Silence suppression**: when comfort noise or VAD was negotiated (payload type 13, or G.729 or G.723.1 without `annexb=no` or `annexa=no`), the minimum duration is `min_duration_vad`, 30 s.
- **On hold**: a section without `sendrecv` on both sides, with port 0 or with address 0.0.0.0, unless another kind of media took its place. A re-INVITE that keeps the addresses does not divide an interval. When a server between the ends has one description on each side, each side is looked at apart.
- **A call without its end** is `partial_call` and not `short`: it is not known how long it was.
- **Address mismatch**: the agent compares with the last description of the Call-ID. A server between the ends announces its own address on each side with the same Call-ID, so the rule ignores an address that any description of the call announced.
- **Rejected**: Asking the agent for its addresses and port ranges (R-01; also wrong behind a mirror port). Treating silence as absence when the node simply has no data: this is what produces false findings.

## R-05. MOS (FR-003, SC-002)

- **Decision**: The formula of ITU-T G.107 (06/2015) with its default values, which give R = 93.2:
  - `Ie-eff = Ie + (95 − Ie) × Ppl / (Ppl / BurstR + Bpl)` (equation 7-29);
  - `Idd = 0` up to 100 ms, and equation 7-28 above it, with sT = 1 and mT = 100 ms (class "default");
  - R to MOS with Annex B.
- **Codecs**: only those of Table I.4 of G.113 (09/2024): G.711 (Ie 0, Bpl 25.1, supposing loss concealment), G.729A (11, 19.0), G.723.1 (15, 16.1), GSM-EFR (5, 10.0). RTP does not tell G.729 from G.729A, so both use that row. G.722, Opus and AMR-WB belong to other scales (G.107.1 and G.107.2): "not estimated", until someone needs them.
- **BurstR** is supposed to be 1 (random loss), as G.113 recommends for codecs with Bpl under 16, and because the agent sends the longest burst and not their mean.
- **Delay**: half of the median round-trip time of RTCP, plus the packet time and 40 ms for the jitter buffer. A node between the ends measures the round trip to each end apart, and the whole path is the sum of both halves (`measured`); with the reports of one end only, its half is used and the answer says that it is `partial`. Without RTCP, 0 ms of network delay is supposed and the answer says so (`assumed`).
- Loss is that of the network at the point nearest to the receiver. Reported values (RTCP-XR) are preferred and shown as reported. The value of the row is the lowest of both directions.
- **Rejected**: A second model for wideband now (Principle XI). Applying the values of G.711 to unknown codecs: it would invent data.

## R-06. First segment with observed degradation (FR-007)

- **Decision**: For each direction, points are ordered by the path of the packets: node A is before B when the destination address of the stream at A is the source address at B, or, for the same pair of addresses, when the first packets of the fingerprint were seen earlier at A by more than the uncertainty of the clocks (5 ms, on nodes that measure their own offset). If the order is not total, there is no segment, with the reason.
- The segment is the one before the first point whose loss crosses the threshold and is larger than that of the point before by at least half of the threshold; or the one after the last point, when only the report of the receiving endpoint crosses it. The first segment can also be before the first point: what the sender's own network did. Jitter works the same way, with its mean over the call. A point with fewer than 50 packets is not compared. A segment compares measurements and is no finding: it can exist when the rule had too few packets.
- The text is "First observed after node X", with both values and the threshold.

## R-07. Findings while the call is in progress (FR-026, SC-013)

- **Decision**: The shard that owns a call looks at it when its minimum duration has passed since the answer, and then every 2 s while it lasts. The state is small: last snapshot with packets by direction, addresses in force and whether they are covered. It uses the same function that decides the intervals of R-04, over the present state instead of the block, and a test compares both on every golden case.
- **Two steps.** The usual call has media in both directions between each pair of addresses: comparing the last packet of its flows is enough, and nothing else is done. This is looked at from 3 s after the answer, so a call whose media never stopped is not evaluated in full while it lasts, nor after its end. Otherwise the rules themselves run over the present state, with the messages read once and kept until another one arrives. A call whose situation did not change for longer than the longest minimum is looked at in full every 30 s only.
- **Up to when**: the present is the last moment of which every agent of the call told its clock, and not the one of the collector. An agent that is disconnected or late sends its counters afterwards, and its silence says nothing of the media.
- After the end of the conversation the call is looked at for 4 s more, so that its findings have their final times, and then no more.
- The result travels in the live row (`provisional`: rule, severity, direction, since, until, threshold), so filters, panels and API have it without another way.
- With the default minimum of 10 s, the finding shows at 10 to 12 s, plus the latency of the panel.
- At 5,000 calls this is 2,500 looks per second. The budget is 3 % of a core.
- It is the first work to stop: at half of the threshold that stops deep searches.

## R-08. Definitions: one file with versions (FR-009, FR-010, FR-027, FR-034, decision D20)

- **Decision**: `definitions.json` in the state directory, written like the tokens (temporary file, sync, rename, mode 0600), with a version that grows by one on each change. Trunks, destinations, numbers, rules, profiles, metric thresholds and assistance limits are its sections. `suppressions.json` is apart, because it changes more often and expires by itself.
- **Not the database**: calls are given a trunk and evaluated while the database is down, and the state directory is already in the backup.
- **A change** sends the version that it read. If another came first: AZ-1502 with what changed. It is validated whole, the audit record is written (values before and after), then the file, and then the compiled form is swapped in memory. Calls that close later use it: under a second.
- **Only differences are stored.** A value that nobody changed is absent and follows the default of the version in use; "return to default" deletes it. This is also what decides color: a threshold has color when it is in the file. "Confirm" writes the present values into it. The values changed in a cloned profile count as set.
- **Order in which overrides win**, from less to more: rule default, profile, global change, tenant (added by 008: that of the incoming trunk, then the other one), node, incoming trunk, outgoing trunk. For each parameter, not for the whole rule. The effective value always comes with its origin.
- **Unreadable file**: it is left as it is, the defaults apply, event AZ-1510, notice on the screens, and changes are refused until someone restores or resets it with a command. Never a silent reset.
- **Rejected**: Tables in the database. History inside the file: the audit has it.

## R-09. Trunks (FR-022, FR-031, FR-032)

- **Decision**: A trunk has a stable name, up to 64 matches (network, ports, optionally nodes and a header with an exact value or prefix) and a priority. Networks are compiled to a search by prefix; headers are looked at only for the candidates that are left.
- **Incoming**: following the INVITE from its first hop, the first source address that matches. **Outgoing**: the destination of the hop to the branch that answered, or to the last branch tried, that matches. Hops between own servers match nothing and do not disturb.
- The highest number is the highest priority. With equal priority, the longest prefix wins, then the name, so that the result never depends on the order of the file.
- The trunk is decided when the call starts (incoming) and at each new branch and answer (outgoing), so live calls have it.
- **Preview**: the last 1,000 stored calls of the range that is asked for, and the live ones, are assigned with the new definitions, without writing. It gives calls per trunk, overlaps and samples. Header matches need the detail, so the preview reads at most 200 blocks and says so. For the other calls it takes the first sender and the last receiver of the row: a call that tried several destinations can get another outgoing trunk when it is new. The samples are numbers of calls, so they need `calls.view` too and leave an access record; without it the preview has only counts.
- **Candidates**: the 20 addresses with most calls without a trunk in the last 24 h, from the counts by source that 002 already has, and from the rows of the last hour for destinations.

## R-10. Numbers (FR-023, FR-030)

- **Decision**: Ordered rules, general or of a trunk; those of the incoming trunk go first, then those of the outgoing one, then the general ones, and the first that matches applies. A rule has: prefix, minimum and maximum length, digits to remove, digits to add, and side (caller, callee or both). They work on the digits form of 003. No regular expressions: they cannot be checked at a glance and cost more.
- The result replaces `caller_digits` and `callee_digits` (and the reversed forms) of new calls. `caller` and `callee` stay as captured.
- **Search** (004 R-04): an exact number is looked for as typed and also as the general rules would write it, so `to:1144448888` finds `541144448888`, and old calls are still found. Values with `*` are looked for as typed.
- **Destination groups**: name and prefixes over the normalized called number; the longest wins; at most 200.

## R-11. Statistics: one table by minute, one by quarter of an hour (FR-019, FR-020, FR-028, FR-029, SC-007, SC-009)

- **Decision**: One kind of row, for these **scopes**: total, node, trunk, node with trunk, destination, node with destination. Each scope has its own rows, so a view reads the scope it needs and adds only over time:
  - a call adds once to each of its trunks, and once if both are the same, so the sum of the trunks can be higher than the total;
  - a call without any trunk adds to the trunk with empty name;
  - the node is the one that observed the call first (the rule of 004 R-11). A person limited to nodes gets the scopes with node.
- **Trunk crossed with destination is not kept**: it would multiply the rows. The search answers it for stored calls.
- **Two resolutions**: per minute, kept 30 days, and per quarter of an hour, kept 13 months. Quarters are aligned with every time zone in use. The map of 12 hours and 50 trunks reads 2,400 rows, and 30 days of one trunk 2,880; for a person limited to ten nodes, ten times as many. The counts of 002 keep their minutes and their retention.
- **Size**: with 50 trunks, 10 nodes and 20 destination groups there are at most 781 rows per minute, whatever the number of calls, and those of the differences. At about 200 bytes with its index, 225 MB per day, and 26 MB for the quarters. The calls of that day (50 per second, 2,457 bytes measured by 003) take 10.6 GB: 2.4 %, against a limit of 5 %. To be measured (SC-009).
- **Row**: counters and distributions (R-12) in one compact block, versioned, added in Go. As columns they would take three times as much, and the database never filters by them.
- **Writing** is as in 002 R-14: insert only, and what arrives late is a row of difference. Both resolutions are kept in memory; a minute and a quarter are written 10 s after they end. A view has every value once at any moment: until the storage commits a row, also while it is not available, the row is read from memory, and not from both.
- **Differences are written with each quarter.** A call counts in the minute in which it started and is known when it ends, so most calls arrive after their minute was written. Writing their differences every minute would give up to 13,000 rows per minute at the load below, five times the limit of SC-009; every 15 minutes they are about 1,500 more. Meanwhile they are in memory, and every answer adds them. A stop without warning loses the differences of at most 15 minutes, in both resolutions; the calls themselves are stored, and `recompute` adds them. The differences and the quarters of one moment are one record, stored together or not at all.
- **Evicted and dropped calls** are not stored, so they are not counted here: a cell has the same number of calls as its search. The counts of 002 have them.
- **After a stop without warning**, up to 15 minutes of a quarter would be missing although its minutes are stored. At each start, the quarters of the last 24 h are compared with their minutes and the difference is written, before anything new is. It gives the same result however often it runs.
- **Limit**: 5,000 combinations per minute (`limits.quality_keys`); the rest goes to `other`, counted. The total never does.
- **Denominators** are counters of their own: calls answered, calls where both directions could be observed, calls with loss known, with MOS known. The class of the media (`both`, `one_way`, `no_media`, or absent when it could not be observed) uses the default parameters of the rules, whether they are enabled or not.
- **Recomputing** (`aztarn collector statistics recompute`): for each complete day whose calls exist, sums the rows of the calls and writes the differences. Running it twice writes nothing the second time. It uses the trunks and the destination group stored with each call. A call whose start was not plausible, stored under an earlier day than its own, is left as it is. Minutes that are no longer stored are not written again, only the quarters. It works in portions and waits while the write queue is over its threshold. It does not touch concurrency.
- **Not archived**: 13 months in the database is what 003 promises for statistics; the archive keeps the calls.
- **Rejected**: Rows by pair of trunks (up to one per call at 50 calls per second). Only minutes: 30 days of one trunk would read 43,200 rows. TimescaleDB (D3).

## R-12. Distributions and percentiles (FR-029, SC-003)

- **Decision**: Ranges that grow by 20 %, the same for every installation, so that they can always be added: setup time from 10 ms to 100 s (51 ranges), jitter from 0.1 ms to 1 s (51), loss with one range for zero and from 0.01 % to 100 % (52). MOS in steps of 0.1 (41). A percentile is the geometric middle of its range: at most 9.6 % away from the exact one, and 0.05 for MOS.
- Stored as pairs of position and count in a few bytes, versioned, added in Go and not in the database, so both engines give the same result.
- **Rejected**: t-digest and HDR libraries (a dependency for what 60 lines do, and results that depend on the order of adding).

## R-13. Definitions of the metrics (FR-006, FR-028)

One table in the documentation; the code reads the same one.

| Metric | Value |
|---|---|
| Attempts | Calls with an initial INVITE. Challenges (401, 407) and observations of several nodes do not add attempts |
| ASR | Answered / attempts |
| NER | (Answered + 480 + 486 + 600 + 603 + unanswered or cancelled after 180 or 183 + 408 after 180 or 183) / attempts |
| SER | Answered / (attempts − ended with 3xx) (RFC 6076 section 4.6) |
| SEER | (Answered + 480 + 486 + 600 + 603) / (attempts − ended with 3xx) (section 4.7) |
| Ineffective attempts | 408, 500, 503, 504 / attempts (section 4.8) |
| ACD | Total duration / answered |
| SRD | INVITE to the first response other than 100. Successful and failed calls are kept apart, as section 4.3 requires; the views show successful ones |
| One-way media, no media | Calls of that class / answered calls where it could be observed |
| Loss | Packets lost / expected, of all calls with known loss |
| Jitter, MOS | Percentile 95 and median over calls |

- The setup time of 003 ends at 180, 183 or 200, and stays as it is: a 181 or 182 is not taken. The difference with the RFC is documented.
- RFC 6076 measures at the originating side; Aztarn measures where it captures, and says so.
- The mapping of NER to SIP is ours: E.425 does not name SIP codes. It is written in the glossary.

## R-14. Default thresholds and their sources (FR-010, FR-042)

| Value | Default | Source |
|---|---|---|
| Loss | 3 %; strict 1 % | ITU-T G.1010 (11/2001) table I.1: under 3 % for conversational voice; 1 % for high quality audio |
| MOS | 3.6; strict 4.0 | ITU-T G.107 (06/2015) table B.1: R 70 and 80 |
| Setup time (SRD) | 8 s, second level 11 s; strict 5 s | ITU-T E.671 (03/2000), post-selection delay: 95 % national 8 s, international 11 s; mean national 5 s |
| Jitter | 30 ms; strict 20 ms | No standard gives one. G.1010 asks for under 1 ms *after* the jitter buffer. 30 ms is common practice: buffers of 40 to 60 ms absorb it |
| One-way media, no media | 10 s; strict 5 s | Our choice: longer than the starts, transfers and re-INVITEs that are normal |
| Clock | 50 ms | 002 FR-010 |
| NER | 90 %, second level 80 % | Common practice, no standard |
| Share of one-way media or no media | 1 %, second level 3 % | Our choice; 009 uses 3 % for its example alert |
| Fewest calls for a comparison | 20 per cell | Under it, one call moves a percentage by more than 5 points |
| ASR, ACD, calls | none | Clarified on 2026-12-27 |

The documentation says which are standards and which are practice. The table by rule and profile is in [contracts/rules.md](./contracts/rules.md).

## R-15. Storing findings, and the pending list (FR-011, FR-015, FR-036)

- **Decision**: The row of the call keeps the findings (`findings`, JSON up to 8 KiB), because rows live 30 days and details 15. Also: rule names (`finding_rules`, all), highest severity of those not suppressed (`finding_severity`), and which definitions evaluated it (`analysis_ref`: profile and version). `analysis_ref` absent means "not analyzed", different from "without findings". The result of every rule, with its reason, goes in the detail.
- **Acknowledgements**: table `calls.finding_ack`, partitioned by the day of the call, insert only; the latest row of a call and rule counts. The partition is dropped when the calls of that day are, so that retention never deletes rows (Principle V). It is a type of day of its own because a frozen day of calls no longer changes. They are recorded in the access record and not in the audit of administration, so that many of them never block an administrative change (004 FR-030).
- **Pending** = a finding that is not suppressed and whose latest row is not an acknowledgement. The list is a search with one more condition, so filters, pages and limits of time are those of 004.
- **Index**: `(start_at, call_uuid)` over the rows with a severity only. Calls without findings cost nothing.
- **Search**: `trunk:` either side, `trunk.in:` and `trunk.out:` one side; `media:` with `both`, `one_way`, `no_media`; `destination:` and `node.first:`, so that every cell of the map has a search with exactly its calls (`node:` finds the calls that a node observed, also those counted under another one). `none` is not a value of `media`, because in this language it means that the value is absent; `mos`, `finding` and `severity` become measured. Names of trunks are compared exactly, which can use the index (004 R-06 left this open).

## R-16. Concurrency (FR-019, User Story 6)

- **Decision**: Counters of calls in progress that go up and down with each call, for every scope of R-11 except destinations. They are fields of the same rows: maximum, sum for the mean, seconds observed, and the same for calls with provisional findings.
- The maximum is exact, because it is taken when the counter goes up, and not from samples.
- **The row of the total is always written**, also with 0. Its presence tells "no calls" from "no data" in every view, and a minute with fewer than 60 seconds observed is marked.
- **The line of calls with findings** counts, while they last, the calls with a provisional finding: it is what can be known at that moment. The number of calls with any stored finding is in the counts of the minute in which they started.
- **Maxima cannot be added**: those of two nodes may be at different moments. A person limited to one node gets the exact value; limited to several, the mean is exact and the maximum is shown as "at most".
- A call seen by several nodes counts under the one that observed it first, as in the counts.

## R-17. Comparison with previous weeks (FR-021)

- **Decision**: The same local time on the same weekday, in the zone of the person, 1 to 4 weeks before. It is computed with local dates and not by subtracting 168 hours. A time that does not exist on the day of the change is not compared; one that happens twice uses the first.
- The base of a rate adds numerators and denominators of the weeks, so a week with few calls weighs little. Percentiles add the distributions. The answer carries how many weeks had data.
- 30-minute cells are two quarters. Steps: 15 min, 30 min, 1 h, 1 day; 1 min within the last 30 days. When nobody chooses, the trend takes 1 min up to 1 h and 15 min up to 6 h, because a trunk with few calls would only show noise by minute; concurrency takes 1 min up to 6 h; the map and the others 30 min up to 2 days, 1 h up to 14 days and 1 day beyond; the API accepts any step that gives at most 1,500.

## R-18. Screens (FR-012, FR-033 to FR-035)

- **Decision**: New entries: Quality (map, trend, concurrency), Findings, Trunks, Analysis rules. They use the builder, tables, form protection and page table of 005. The map is a table: rows are trunks, cells have the value as text, and work without script.
- **Colors**: a cell is plain until its threshold is in the definitions, then it takes the colors of the reference. With a default threshold, a crossed one has a neutral mark (outline and sign ▲) and the same text.
- **Assistance level** is a preference (005 FR-028): `off`, `metrics`, `findings`, `suggestions`; the server limits it to the maximum of the definitions.
- **Suggestions** are texts in the catalogs, by rule and version, in both languages. The key of the rule is the only link.
- **Stop for a review of the look** after the diagnostics panel and the quality map, with real screenshots.
- **Live panel**: the strip by trunk reads quarters once per minute, shared by all panels. Without trunks it is by node.

## R-19. Permissions of a token (FR-043)

- **Decision**: `aztarn collector api-token set-permissions ID --permission …` gives the whole new list, not differences, so that the command says what results. It raises the generation of the *rights* of the token, not of its secret: sessions stay, and streams and deep searches whose permission is gone end by the same way as a revocation.
- New permissions: `rules.manage`, `findings.acknowledge`. Trunks, destinations and numbers need `settings.manage`. What applies to the whole installation is refused to tokens limited to nodes, except acknowledging.

## R-20. Tests, benchmarks and what this machine can prove

- **Golden**: stages `measurements` and `findings` for the three profiles, over every case. New cases: direct media, one direction observed, signaling only, fax (T.38), silence suppression, G.729, node that drops, no media, ACK timeout, negotiation failure, repeated challenges, two trunks through a proxy, retry to a second carrier. Each needs the review of a person (012).
- **Reference**: loss and jitter computed from the packets of each case; the E-model against the examples and Table B.1 of G.107.
- **Statistics**: a random set of calls compared with a direct sum, in both engines, with restarts, late calls and clock changes.
- **Benchmarks**: `analysis` (time per call, SC-004), `quality` (views, SC-007, and size, SC-009), `collector-sustain` with trunks and rules on (SC-008, SC-013), agent before and after (SC-011).
- **Open here**: reference hardware; Safari; SC-012, which needs a person who has never used Aztarn.

## R-21. Dependencies and size

- **Decision**: No new module. `internal/analysis` and `internal/quality` must not be reached from the agent; the test of its imports covers it. What the agent pays at its start stays as measured in 005 R-17: rules, tables and expressions are made at their first use.
