# Quickstart: Validate Quality and Diagnostics

Every section states what must be true afterwards. Contracts: [contracts/](./contracts/). Run on Linux from the repository root.

## 1. Without a collector

```bash
make test SUITES=unit RUN='Analysis|EModel|Rule|Definitions|Trunk|Numbers|Quality|Distribution|Weeks'
STRICT=1 make test SUITES=golden
```

Expected: loss and jitter equal the packets of each case within 0.1 points and 1 ms, and MOS the tables of G.107 within 0.1 (SC-002). With the Conservative profile, no finding at Warning or above that a case does not declare (SC-001). The cases with an incomplete capture give `not_evaluated` with their reason (SC-006).

## 2. A new installation (SC-014)

Start a standalone collector without any definition and replay the case `one-way-media`, as in [004, section 3](../004-search-api/quickstart.md#3-a-search-by-hand-user-stories-1-to-3).

| Do | Must be true |
|---|---|
| Open the call | Finding "One-way media", Warning, with value, threshold, "default" and evidence; without color |
| Follow its evidence | The stream or message is selected |
| Replay it in real time with the live panel open | The finding appears "so far" 10 to 15 s after the answer; `finding:media.one-way` filters it |
| Open Quality | A map by node, and a link to define trunks |

## 3. Permissions and definitions

```bash
sudo aztarn collector api-token set-permissions ID --permission calls.view --permission rules.manage --permission settings.manage --permission findings.acknowledge
aztarn collector definitions check trunks.json
sudo aztarn collector definitions apply trunks.json
```

| Do | Must be true |
|---|---|
| Look at the open session | It did not end; the new screens are there on the next request |
| Remove `calls.view_raw` with a stream open | What needed it ends within 5 s |
| Preview a trunk before saving it | Calls per trunk and overlaps; nothing changed |
| Save from two windows | The second is refused with AZ-1502 and shows what is saved |
| Confirm the threshold of one rule | Its new findings have color; the audit has who, before and after |
| Disable a rule; replay the case | "Not evaluated: disabled" within 5 s after saving (SC-005) |
| Damage `definitions.json` and restart | Calls are stored, the defaults apply, AZ-1510; changes are refused until `definitions reset` |

## 4. Statistics (SC-003)

```bash
STRICT=1 make test SUITES=storage RUN='Quality|Concurrency|Recompute|Acknowledge'
sudo aztarn collector statistics recompute --from 2026-12-20 --to 2026-12-26 --dry-run
```

Expected: equal to a direct sum of the calls in both engines, with late calls, restarts and both changes of the clock. After `kill -9`, the quarters equal their minutes. Recomputing twice writes nothing the second time.

From a cell above its threshold, one action gives its calls, and two more the evidence (SC-010).

## 5. Findings of the team

Acknowledge a finding in one session. Expected: it leaves the pending list in another one, the search still finds the call, the counts do not change, and undoing brings it back. A suppressed rule still stores its finding, marked, until its end.

## 6. Budgets

```bash
make bench-system BENCH_PROFILE=analysis
make bench-system BENCH_PROFILE=quality
unshare -rn make bench-system BENCH_PROFILE=collector-sustain
unshare -rn make bench-system BENCH_PROFILE=reference
```

| Criterion | Limit |
|---|---|
| SC-004 | 1 ms per call on average |
| SC-007 | 1 s at p95, in both engines |
| SC-008, SC-013 | No drops; budgets of 003; 3 % of a core for calls in progress |
| SC-009 | 5 % of the space of the calls |
| SC-011 | Agent within the variation between runs |

SC-012 needs a person who has never used Aztarn, and the final numbers the reference hardware.
