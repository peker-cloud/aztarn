# Research: Leg Correlation

Decisions behind [plan.md](./plan.md). Measured values come from the development machine (WSL, 2026-12-28) unless stated.

## R-01. One correlation step, beside reception (FR-001, FR-009, FR-021)

- **Decision**: `internal/correlation` has the methods and the groups, without storage, network or HTML. The collector feeds it through the `Correlator` interface that 002 left ready (R-13 there), with one goroutine and one bounded queue (`correlation.queue`, 65,536 summaries). A full queue drops the summary, counts it, and its leg says `pressure`. A shard never waits.
- The summary grows: header values, `Replaces`, trunk of origin, first and last addresses, times of answer and end, and per flow its addresses, codec, encryption and node. Only what changed is sent after the first one.
- What needs both legs is evaluated when the evidence arrives, so a link exists while the calls go on.
- **Rejected**: A periodic query over stored calls (late, and reads what was in memory a moment before). Correlating inside the shards (legs of one call live in different shards).

## R-02. Headers (FR-002, FR-012 to FR-014)

- **Decision**: Read from the initial INVITE that the collector already keeps, so the agents and HEP sources need nothing. The value is compared exactly after removing surrounding space, at most 256 characters.
- **Session-ID** (RFC 7989) has two identifiers. Two legs match when any identifier that is not nil is equal.
- **The Call-ID of the other leg as the value**: a PBX that adds `X-CID` to the call that it makes usually writes there the Call-ID of the one that it received, which has no such header. Every leg counts as having its own Call-ID in each configured header (not in `Session-ID`), and is entered as the first one with that value only when another leg names it. So nothing is kept for the calls that nobody names.
- **A leg links to the earliest leg with its value**, so N legs have N − 1 links.
- **Constant values** are detected in two ways, because a small installation never reaches a high count:
  1. more than 64 legs have had it in 24 hours (the limit of a group);
  2. it returns in a new leg when every leg that had it ended more than 5 seconds before. Those seconds only cover messages that arrive late.

  The second rule also covers equipment with a call every few minutes, where the legs would otherwise form a chain. Its cost: a call that a PBX makes with the same identifier after the first one ended is not joined by it.
- **What it does**: the value is set aside until 24 hours pass without seeing it, the links it made are withdrawn, and the administrator sees header, trunk and reason. The value itself is shown only on that page.
- **Finding those links**: every link of a value goes to its first leg, so each value keeps that leg and its day, and its links are read from memory or, when it left, with one indexed read of the storage. After a restart the values seen are forgotten: links from before it are not withdrawn.
- **Rejected**: Reading headers in the agent (its setting would be needed on every node). A list of suspicious values such as `0` (it never ends).

## R-03. Replaces (FR-002)

- **Decision**: `Replaces` (RFC 3891) in an INVITE names the Call-ID and tags of another dialog. When that dialog is known, the link is deterministic and marked as a transfer. A blind transfer (REFER) creates no such reference: the headers, the platform or the media join it, and it is marked only when the REFER was observed: in one of the two legs, or in a leg already linked to one of them, at most 32 seconds before the new leg began (B transfers A to C: the REFER is in the leg of B, and the link is between A and C).

## R-04. Fingerprints: what counts as equal (FR-015)

- **Decision**: Two streams match when all of this is true:
  - **Host**: the address that receives one is the address that sends the other, or both belong to the same host. A host with several addresses is known when an agent runs on it (it reports its own addresses), or when an administrator lists them.
  - **Moment**: the equal payloads were seen within 5 seconds, with the clock offsets applied.
  - **Amount**: at least 8 different payloads are equal, in the same order, and they are at least 60 % of those that both lists could share.
- **Confidence** is the share of equal payloads in the stretch both lists cover, at most 99 %: identical audio is strong evidence, not an identifier.
- **Silence**: a payload equal to the one before it in the same stream does not count, in the agent and in the collector. The agent goes on until it has 20 different ones or 3 seconds have passed, so a caller who begins in silence still gets a fingerprint.
- **Shared recordings**: when the same payloads match more than one pair, FR-005 applies: without a clear best one, none is linked, and the legs say `ambiguous`.
- **Not evaluated**: `encrypted`, `transcoded` (no codec in common), `no_media`, `silence`, `no_common_node`, `clock`, `limit`, `ambiguous`.
- **A clear best one, on both sides**: the margin of FR-005 is judged for each stream of the pair. A leg that is already joined to the best one by an identifier does not compete with it: it is the same call. A link by media alone that a later stream makes doubtful is withdrawn.
- **`delay_ms`** is given only when both lists begin with the same audio. Otherwise the moment of the first equal payload is not known.
- **Memory**: hashes wait 10 seconds in an index, because both sides of a match are of the same moment. The window of FR-030 is for identifiers and similarity.
- **Rejected**: Keeping the hashes for the 5 minutes of FR-030 (over 60 MiB at the sustained load, and nothing to gain). Comparing decoded audio (codecs, processor, and payloads kept).

## R-05. Streams in progress (FR-011, FR-029, decision D22)

- **Decision**: When a stream starts through a host, the agent opens a **window** in which it hashes the streams in progress on the other side of that host. A window belongs to its new stream: it lasts 1 second, and up to 3 while the new stream has no complete fingerprint, for someone who answers in silence. Windows that are open together share the streams they look at.
- **At most 64 streams** at a time in all the windows, half of the 128 places that fingerprints have today, so the kernel filter does not grow and new streams keep their part. When there are more, they take turns: the ones not looked at for longest go first. The new stream then says how many were left out, and its leg has the reason `limit` if nothing matched.
- **Skipped**: streams of the same call, encrypted ones, those without packets in the last 2 seconds, and those that began with the new one (less than 100 ms before), whose own fingerprint is enough.
- **Last in turn**: streams whose other half is known and alive, by an earlier window or by the fingerprints of both. They take only the places that nobody else needs and do not count as left out, because during a transfer the old half can still be alive when the new leg starts. After it ends, they are looked at as any other. Then those that go through a host that is not this node, such as a carrier.
- **The agent compares first.** Only streams with at least 4 payloads equal to those of a new stream are sent. A caller who waits 10 minutes in a busy queue would otherwise send hundreds of useless lists. The decision (R-04) stays in the collector.
- **A fingerprint that comes before its call**: a call that is answered at once arrives in one batch with the fingerprints of its streams, and nobody has announced their addresses yet. The collector tries them again after each batch of that agent for 2 seconds, up to 1,024 of them, and counts as `unmatched_flow` only those that are still without a call.
- **Not stored**: these lists are used and forgotten. The evidence keeps the counts.
- **Measured**: hashing a payload of 160 bytes takes 0.14 µs. Building and attaching the filter takes 0.42 ms with 128 endpoints, 0.08 ms with 16 and 1.7 ms with 512, and at worst 4.5 ms.
- **Calculated from it**: a window costs about 3,200 hashes (0.45 ms) and two changes of the filter (0.84 ms), so 1.3 ms. At 100 calls and one new call every 2 seconds that is 0.07 % of a core. With windows open all the time, 64 streams are 3,200 hashes a second. Looking for the candidates takes 0.85 ms with 20,000 streams, the most an agent can have, and is done at most every 150 ms then (every 50 ms with few): 0.6 % of a core at that size, and 0.02 % with 400 streams. The budget is 1 %. The kernel's own work for whole packets is not in this number: `make bench` measures it all, and it decides (FR-029).
- **Limit of the method**: one node must see both legs. When the waiting caller is only seen by one node and the new leg only by another, nobody opens the window on the first; the leg says `no_common_node`. Legs that start together are compared across nodes, as before.
- **Rejected**: An instruction from the collector to look at a stream (the set of instructions is closed, Principle IV). Hashing every stream all the time (whole packets of every call in user space, against Principle II).

## R-06. Asterisk (FR-008)

- **Question**: does a read-only account give the Call-ID of each channel? No official page confirms it.
- **Tested** with Asterisk 16.30.1 and 22.12.0 in temporary containers without network, with a call through the PBX with two Call-IDs:
  - with `channelvars = CHANNEL(pjsip,call-id)` in the `[general]` section, events carry `ChanVariable: CHANNEL(pjsip,call-id)=…`;
  - `Newchannel` has it empty; `DialBegin`, `Newstate` and `BridgeEnter` have it;
  - both legs had the same `Linkedid`, before the answer (`DialBegin`);
  - the login takes `Events: call`, and nothing else is sent;
  - `read = call` with an empty `write` is enough, and any action is refused with "Permission denied".
- **Decision**: Read only `DialBegin`, `Newstate`, `BridgeEnter`, `BridgeLeave` and `Hangup`. A link needs two Call-IDs with the same `Linkedid`, or in the same bridge at the same time. The method is `platform`.
- **Older channel driver** (`chan_sip`, removed in version 21): its variable is `SIPCALLID`. The reader accepts both. **Tested** with Asterisk 16.30.1 (`tools/asterisk-lab`): it behaves as the other one, and is empty in `Newchannel` as well.
- **Connection**: by the collector, with TLS unless `insecure: true` is written. It waits 1 s to 60 s between attempts. After connecting, only channels with new events are known, because listing the existing ones needs write permission. A line has at most 1,024 bytes, an event 64 KiB, and a platform 50,000 channels.
- **Event filters** are documented for the side of the PBX (`eventfilter` in its account). Their syntax changed between versions, so they are advice and not a requirement.
- **Rejected**: `Getvar` for each channel (needs write permission). CEL or CDR files (late, and need access to the disk or database).

## R-07. Pairs from other platforms (FR-017, decision D23)

- **Decision**: `POST /api/v1/correlation/pairs`, up to 500 pairs, with the permission `correlation.send`, which needs no other. The answer says which pairs were accepted or refused and why, but **not** whether a Call-ID exists: who may only send must learn nothing about calls.
- Pairs of calls in memory are linked at once. For a Call-ID that is not there, the storage is searched without waiting, by its index, 20 pairs per second, at most 24 hours back (`correlation.pairs_max_age`), and only while the write queue is under its threshold. What is not found waits 5 minutes, from the search on, for a leg that starts later, and is then counted as unmatched. At most 10,000 pairs wait; beyond that, 429.

## R-08. Links in storage (FR-004, FR-006, FR-009, FR-019)

- **Decision**: Table `leg_link`, insert only, by the day of the leg, with the retention of `call`. Each link has two rows, one on the day of each leg, so any leg finds its links, and days are dropped whole as always. The latest row of a pair counts.
- Rows are written when their leg has been stored. Links of calls in progress are in memory only, like the calls.
- **The group is not stored.** It is what the links reach from any leg: at most 64 legs, read level by level through an index. Its identifier is the first leg. Any other leg leads to the same group, so identifiers keep working when groups join or divide. For a person who may not see that leg, it is the first one that they may see (R-15).
- `calls.call.correlation_group` stays empty. Filling it would need rewriting rows when a group grows (Principle V).
- **Rejected**: Updating the row of the call. A table of groups (joining two would rewrite both).

## R-09. How sure a leg is (FR-004, Principle I)

- **Decision**: A leg of a group is `deterministic` only when some path of deterministic links leads to it from the leg that is open. Otherwise it is `probable`, with the lowest confidence of the best path. The list says it for each leg, so a chain never hides a weak link.

## R-10. Similarity (FR-003, FR-005)

- **Decision**: Only pairs through the same host are candidates: the destination of one leg is the source of the other. Legs are indexed by host and moment, and only those that answered or ended within 3 seconds of the leg are compared, 1,024 at most. With more, the leg is not evaluated, with `limit`: a best candidate among a part of them would mean nothing. The labeled set, at several rates of calls through one host, set the number: with 256, legs were left out from 22 calls per second and 75 % of the pairs were found at 44; with 1,024, 83 % at 44 and at 84 calls per second. The media of a candidate is compared only when it could make a difference. Each signal gives 0 to 1. The score is the weighted mean of the signals that were observed, and needs at least 60 % of the total weight to exist.

| Signal | Weight | 1 when | 0 when |
|---|---|---|---|
| Numbers equal after normalization | 25 | both | none |
| Start of one after the other | 15 | ≤ 0.5 s | ≥ 5 s |
| Ringing (first 180 or 183) at the same moment | 10 | ≤ 0.3 s | ≥ 3 s |
| Answer at the same moment | 15 | ≤ 0.3 s | ≥ 3 s |
| End at the same moment | 20 | ≤ 0.3 s | ≥ 3 s |
| Media ports of the host in one range and close | 5 | ≤ 10 apart | ≥ 1,000 |
| Silences at the same moments | 10 | all | none |

- Threshold 75 %, margin 10 points. Evaluated at the answer and at the close. After a queue the start says nothing against a pair: beyond 5 s it counts as not observed when the first leg was already answered. Ringing and answer count as not observed whenever the first leg was answered before the second one began, also after a short menu.
- With one number known in both legs, only that one is compared. Pauses are compared in the time that both sides have, and a side without any says nothing: its equipment can fill them.
- A leg that is as good as the one of a link, within the margin, takes the link back. A pair that a person rejected is not a candidate.
- Measured on the labeled set (five seeds, 10,000 pairs at 10 calls per second through one server): 1 false link of 8,337 (0.01 %), and 83.4 % of the pairs found. The table did not need to change. The set is synthetic, and real traffic can give other figures.
- **Rejected**: A trained model (nobody could read why it linked a pair).

## R-11. Recalibration (FR-007)

- **Decision**: From the reviewed links, whose rows keep the partial scores, so no call is read again. It needs 50 confirmed and 50 rejected. 70 % propose the weights and 30 % measure them, divided by a hash of the pair, so it gives the same result each time. The search goes over a fixed grid: weights in steps of 5 up to 40, one after the other from those in use until none changes, and every threshold from 50 to 99. It looks for the most confirmed links with the fewest rejected ones, and a rejected link counts as much as four confirmed ones. The proposal is shown with precision and share found, before and after, and is applied as any change of the definitions.
- At most the last 5,000 links of each kind are read. The margin does not change: what the other candidates had is not kept.
- **History**: the definitions keep the last 10 values of similarity that were in use (`previous`), written by the collector itself with each change, so that anybody can return to them without reading the audit.

## R-12. Settings (FR-023, decision D23)

- **Decision**: A section `correlation` in the definitions of 006: same file, versions, `If-Match`, audit, backup and commands, with the permission `correlation.manage`. An earlier version of Aztarn does not know the section and uses its defaults, as 006 R-08 says for a file that it cannot read; the upgrade page says it.

## R-13. The whole call (FR-024, SC-007)

- **Decision**: `internal/ladder` merges the hops of several details. Inside a leg the causal order does not change; between legs the order is by corrected time, with the time of a hop never before that of the hop above it in its own leg. The page says "Order between legs: by time" and the largest offset in use.
- 200 messages per page and the details of at most 16 legs at once. In a larger group the person chooses which legs are in the flow; it opens with the leg that was asked for and those linked to it.
- **Media**: the table of 006 for each leg, one below the other, in the order of the route: a leg goes after the one whose host it leaves. Without a known order, by start, and it says so. There is no "first segment" across legs: that is for the person to conclude.
- **Raw SIP**: per leg, with the record of 005.

## R-14. Lists, live and search (FR-025)

- **Decision**: The rows of a page are read first, and then the links of all of them together, at most 4 levels; a group that is still open then shows "4+". The cost does not depend on the range.
- `group:UUID` is resolved to its legs, at most 64, and then searched as call identifiers inside the range. `group:none` is refused with AZ-1302: to answer it, every call of the range would have to be compared with the links.
- `call_linked` (002) is sent for new and withdrawn links, and the live row has `legs`.

## R-15. Access (FR-027)

- **Decision**: Each leg passes the decision of 004 on its own. Of the others, only `legs_hidden`, a number. The identifier of the group is that of a leg within reach, and `group:` with a leg out of reach finds nothing, as if it did not exist. A link to a hidden leg is not listed, nor its evidence. Reviewing needs access to both legs. Settings, sending pairs and sources are not for tokens limited to nodes.

## R-16. Review (FR-006, FR-022)

- **Decision**: Only links of stored calls. States: `automatic`, `confirmed`, `rejected`, `withdrawn`. Undoing returns to `automatic`. The audit is written first. A rejected pair is remembered in memory while it could be compared again, so no probable method repeats it; a deterministic method may still link it, as further evidence, without changing the state.

## R-17. What a leg says about each method (FR-016)

- **Decision**: At close, the block gains `correlation`: for each method `linked`, `none` or `not_evaluated` with its reason. Six at most. It expires with the detail; links stay.
- One leg closes before the other, so a method can find the pair after the block was written. The block is not rewritten: a link always counts over it, and `none` is shown as "when the call closed".

## R-18. Memory and load (FR-021, SC-005)

- **Decision**: One limit for everything, `correlation.max_bytes`, 64 MiB. Calculated at 5,000 calls and 50 new per second: 20,000 legs in progress or closed within 5 minutes at about 700 bytes, 14 MiB; hashes of 10 seconds, 4 MiB, and up to 30 MiB with many nodes with open windows; values already seen with their first leg, 65,536 entries, 5 MiB. Over the limit, the oldest hashes go first, then the oldest closed legs.

## R-19. Tests, benchmarks and what this machine can prove

- **Golden**: the stage `correlation` that 012 reserved, with about 18 new cases (list in [methods.md](./contracts/methods.md#golden-cases)). A case can have several nodes. Each needs the review of a person.
- **Labeled set** for similarity: generated with `internal/synth`, a fixed seed, 2,000 pairs with delays, simultaneous calls to one number and lost messages. It is synthetic, and the published precision says so.
- **Asterisk**: a simulated server for every run, from the events recorded in R-06; and one test by hand against real containers, described in the quickstart.
- **Fuzz**: `Session-ID`, `Replaces`, events of the platform, pairs.
- **Benchmarks**: `correlation` (new), `collector-sustain` with it on, `agent` with streams that start all the time, before and after.
- **Open here**: reference hardware, Safari, SC-009, which needs a person who has never used Aztarn.

## R-20. Dependencies and size

- **Decision**: No new module. The protocol of Asterisk is lines of text; its reader is about 200 lines. The agent must not reach `internal/correlation`; the comparison of R-05 is in `internal/agent/flow`.
