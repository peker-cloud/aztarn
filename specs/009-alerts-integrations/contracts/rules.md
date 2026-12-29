# Contract: Rule Types and Templates

`Basis`: **ended**, calls that ended in the window; **started**, calls that started in it; **now**, calls in progress; **state**, of the collector. See [R-01](../research.md#r-01-when-a-call-counts-fr-001-fr-010-sc-007).

## Types about calls

| Type | Value | Direction | Basis | Divided by |
|---|---|---|---|---|
| `metric` with `asr`, `ner`, `ser`, `seer`, `acd`, `mos_p50` | That of 006 | below | ended | all |
| `metric` with `ineffective`, `one_way`, `no_media`, `loss`, `srd`, `jitter` | That of 006; `percentile` 50–99 for the last two | above | ended | all |
| `attempts` | Number in the window | above or below | started | all |
| `concurrency` | Calls in progress | above or below | now | all but destination |
| `codes` | Number or share of calls with a code, a class (`5xx`) or a list of up to 20 | above | ended | all |
| `findings` | Number or share of calls with a finding of `rule` (or any) and a severity of at least `severity`, without suppressed ones | above | ended | all |
| `media_in_progress` | Number of calls with one-way media or none so far, not suppressed | above | now | all but destination |
| `change_before` | Change in percent of a metric, attempts or codes against the window before | above or below | that of the value | all |
| `change_weeks` | The same against the average of 1–4 previous weeks | above or below | that of the value | all |
| `destination_spike` | Attempts to a destination group, as a multiple of its previous weeks, with a minimum number of attempts | above | started | destination |
| `no_calls` | No attempts in the window, where previous weeks had at least `usual` | – | started | trunk, node, tenant, all |

"All" under *Divided by* means every division, and also none.

**Limited by a search**: only types of basis *ended*, and not `change_weeks`: the search is evaluated on the call at its close, and the stored statistics have no calls to search in.

**Comparison with previous weeks** (`change_weeks`, `destination_spike`, `no_calls`): the window is 15 minutes to 1 hour. The stored statistics have neither a trunk with a destination group, nor a tenant with a node and one of both, so the limits and the division together cannot ask for them. The time of the week is that of the zone of the schedule, or of the server. Fewer usual attempts than one count as one.

**Change of a number of attempts** (`change_before`, `change_weeks`): the minimum number of calls is needed in one of both times, so that a fall to none counts. For the other values it is needed in both.

### Parameters

| Parameter | Types | Value |
|---|---|---|
| `metric` | `metric`, and `change_before` and `change_weeks`, which also take `attempts` and `codes` | A name of the first two rows |
| `percentile` | `srd`, `jitter` | 50–99, `95` |
| `direction` | `attempts`, `concurrency`, `change_before`, `change_weeks` | `above` or `below` |
| `codes` | `codes`, and a change of `codes` | 1–20 of `503` or `5xx` |
| `share` | `codes`, `findings`, and a change of `codes` | `true`: percent of the calls; `false`: their number |
| `finding`, `at_least` | `findings` | ID of a rule of 006, or any; a severity, `info` |
| `weeks`, `minimum_weeks` | Comparison with previous weeks | 1–4, `4`; 1–4, `2` |
| `usual` | `no_calls` | Attempts in the same window of previous weeks, `20` |
| `attempts` | `destination_spike` | At least so many in the window, `50` |
| `after`, `above`, `below`, `within` | Those of the state of Aztarn that name them | Seconds; ms or %; %; seconds |
| `leave_out` | `node_silent` | Nodes, up to 100 |

Durations are numbers of seconds, as in the rest of the definitions (006).

## Calls behind an alert

What the link shows, in the search language, beside the object (`trunk:`, `node.first:`, `tenant:` or `destination:`), the limits of the rule and the time. An alert gives both numbers: "6 of 125 calls".

| Type | Search | Time |
|---|---|---|
| `asr`, `ner`, `ser`, `seer` | `partial:no (code:none OR code:>=300)`: the attempts without an answer | `ended` |
| `ineffective` | `partial:no (code:408 OR code:500 OR code:503 OR code:504)` | `ended` |
| `one_way`, `no_media` | `media:one_way`, `media:no_media` | `ended` |
| `loss`, `srd`, `jitter` | `loss:>X`, `srd:>X`, `jitter:>X`, with the threshold that was crossed | `ended` |
| `mos_p50` | `mos:<X` | `ended` |
| `acd` | `code:200..299` | `ended` |
| `codes` | `code:` with its codes or class | `ended` |
| `findings` | `finding:` with its rule, and `severity:`. This search is also what the rule counts | `ended` |
| `attempts`, `destination_spike` | Only the object | Start; those still in progress appear when they end |
| `no_calls` | Only the object, over the two hours before | Start; `matching` is 0 |
| `concurrency` | Only the object, in the live panel | Now |
| `media_in_progress` | Its two findings, in the live panel | Now |
| `change_before`, `change_weeks` | That of the value that it compares | That of the value |

The numbers and the search come from one definition in the code. `finding:` and `severity:` are two conditions on the call, not on the same finding, so a call with that finding and a more severe one of another rule counts.

## State of Aztarn

| Type | Holds while | Ends |
|---|---|---|
| `node_silent` | An agent or HEP source sent nothing for `after` (5 minutes; those of rare traffic can be left out; a revoked node never counts) | When it sends |
| `clock_offset` | The offset of a node is above `above` (100 ms) | Below it |
| `agent_drops` | An agent dropped packets in the window | A window without drops |
| `collector_drops` | The collector dropped messages or calls in the window | A window without drops |
| `write_queue` | The queue is above `above` (80 %) | Below it |
| `storage_unavailable` | The storage does not take writes | It does |
| `storage_paused` | Writes are paused by the disk limit | They are not |
| `disk_space` | Free space is below `below` (15 %) | Above it |
| `maintenance` | The last maintenance failed, or is overdue | The next one ends without errors |
| `archive` | Days that failed to be archived | None is left |
| `certificate` | The certificate of the API ends within `within` (14 days) or cannot be used | Renewed |
| `platform` | A platform of 007 is not connected | It is |
| `provider` | A provider of 008 does not answer | It does |
| `destination_silent` | A destination of alerts does not answer; sent to the others | It does |
| `record_altered` | A record of the audit was found altered | After one hour |

A type whose feature is not in use (no archive, no platforms) is shown as not applicable, and its alerts end. What the collector does not know yet after a start is not evaluated, and its alerts go on.

## Templates

Shown with their values; nothing runs until a copy is enabled (FR-001a).

| Template | Type | Values |
|---|---|---|
| Share of calls with one-way media, by trunk | `metric one_way` | warning 3 %, critical 10 %, 5 min |
| Share of calls without media, by trunk | `metric no_media` | 3 %, 10 % |
| Calls in progress with one-way media, by trunk | `media_in_progress` | 10, 50 calls |
| Loss, by trunk | `metric loss` | 3 %, 5 % |
| NER, by trunk | `metric ner` | 90 %, 80 % |
| Server responses (5xx), by trunk | `codes` | 10 %, 30 % |
| ASR against previous weeks, by trunk | `change_weeks` | −30 %, −50 %, 30 min |
| No calls where there usually are, by trunk | `no_calls` | 15 min, usual ≥ 20 |
| Attempts to a destination group above the usual | `destination_spike` | 3 times, 10 times, ≥ 50 attempts |
| One for each row of the table of the state of Aztarn | | Those of the table; `warning`, and `critical` for `storage_unavailable`, `storage_paused` and `node_silent` |

The last row is the group of FR-032. The values of the others are starting points, and the form says that they depend on the traffic. SC-008 tests them all.

## Evaluation

1. Outside its schedule a rule is not evaluated (FR-030).
2. Without a whole window: `collecting`. Fewer calls than the minimum: `few_calls`.
3. "Above" means greater than, "below" less than: a value equal to the threshold does not cross it.
4. The condition must hold in every evaluation during `for`. `few_calls` in between begins it again.
5. The end needs `recover_after` with values on the other side.
6. In a rule with two values, the severity goes up after `for` above the critical one, and down after `recover_after` below it.
