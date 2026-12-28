# Quickstart: Validate Leg Correlation

Every section states what must be true afterwards. Contracts: [contracts/](./contracts/). Run on Linux from the repository root.

## 1. Without a collector

```bash
make test SUITES=unit RUN='Correlation|Link|Group|Fingerprint|Similarity|Platform'
STRICT=1 make test SUITES=golden
```

Expected: every case of [methods.md](./contracts/methods.md#golden-cases) has its links and no other (SC-001, SC-002), and those that cannot be compared say why (SC-008).

## 2. A new installation (SC-004, SC-006, SC-007)

Start a standalone collector without definitions, open the live panel, and replay `legs-x-cid` and then `legs-b2bua-queue` in real time.

| Do | Must be true |
|---|---|
| Look at the rows | Both get "2 legs" at most 5 s after the second leg gave its evidence, without reloading |
| Open one, then "Whole call" | One flow with the leg of each message; the order between legs is explained; media of both |
| Read the link | "Deterministic, header X-CID" in the first; "Probable" with confidence and payloads in the second |
| Search `group:` with the identifier of any leg | The same legs |
| Use a token limited to a node that saw one leg | "1 more leg, on nodes that you cannot see", and nothing else about it |

## 3. A constant header

Replay `legs-constant-header`. Expected: its links are withdrawn, the settings name the header and the reason, and AZ-1613 is in the events.

## 4. A real Asterisk

By hand; needs Docker and downloads a public image. `go run ./tools/asterisk-lab` starts versions 16 and 22 with the configuration of the [contract](./contracts/configuration.md#on-the-side-of-asterisk) and makes one call with two legs.

Expected: the source is `connected`; both legs are linked with the method `platform`; stopping the container shows `connecting` and AZ-1611 while calls go on; the account cannot run any action.

## 5. Pairs

```bash
sudo aztarn collector api-token create --name contact-center --permission correlation.send
curl -H "Authorization: Bearer $TOKEN" -d '{"pairs":[{"a":"leg-1@example.com","b":"leg-2@example.com"}]}' https://collector.example.com/api/v1/correlation/pairs
```

| Do | Must be true |
|---|---|
| Send the pair of two calls in progress | Linked at once, method `external` |
| Send one of calls that ended 3 h ago | Linked within a minute |
| Send an unknown one | The same answer as for a known one; counted as unmatched after 5 minutes |
| Use the token on `/calls` | 403 |

## 6. Review and similarity

Enable `similarity` and replay `legs-transcoding`. Reject its link: it leaves the group in both calls, stays visible on request with who and when, and a new replay links the new calls, not the rejected pair. Undo it. With fewer than 50 and 50 reviewed links, a recalibration is refused with AZ-1603.

## 7. Budgets

```bash
make bench PROFILES='correlation collector-sustain collector-idle agent'
```

Expected: no drops with the sustained load, and the collector within its budgets (SC-005); a batch of calls is written in at most 10 ms more with correlation than without (SC-004); a group of 4 legs and 200 messages opens in under 500 ms at p95 (SC-007); the agent within its budgets with streams that start all the time, and the report compares it with the version before (FR-029).
