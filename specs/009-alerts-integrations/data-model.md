# Data Model: Alerts and Integrations

## Rule (`definitions.json`, section `alerts.rules`)

| Field | Rule |
|---|---|
| `id` | 8 bytes in hexadecimal, written by the collector |
| `name` | 1–100 characters, unique |
| `template` | Name of the template that it comes from; can be absent |
| `enabled` | `false` by default |
| `type` | One of [contracts/rules.md](./contracts/rules.md) |
| `parameters` | Those of the type |
| `limits` | `tenants`, `trunks`, `nodes`, `destinations`: up to 100 names each, all must exist; or `query`, ≤ 1,000 characters. Empty: everything |
| `by` | `all`, `trunk`, `node`, `tenant` or `destination`, among those of the type |
| `window` | 1m–1h, `5m` by default |
| `for`, `recover_after` | 0–24h, `5m` by default |
| `warning`, `critical` | Values, at least one; for `below` types critical ≤ warning, for `above` critical ≥ warning. In types without a value, `severity` instead |
| `minimum_calls` | 1–1,000,000, `50` by default; only for shares, averages and percentiles |
| `destinations` | Names of the configuration, 0–16. One that is not there any more is kept, and shown as missing |
| `schedule` | Can be absent. `days` (1–7 of `mon`…`sun`), `from`, `to` (`HH:MM`; `to` ≤ `from` ends the next day), `zone` (IANA name); up to 7 |
| `reminder` | 15m–7d; can be absent |
| `note` | ≤ 500 characters, plain text |

`alerts.setup_dismissed` (`true` when somebody closed the offer of FR-032).

## Alert (`alerts/state.json`)

| Field | Rule |
|---|---|
| `id` | UUID |
| `rule` | ID; `rule_name`, `type`, `threshold`, `window` and `basis` as they were at the last change |
| `object` | `kind` (`all`, `trunk`, `node`, `tenant`, `destination`, `system`), `name`, `tenant` when it has one |
| `state` | See below |
| `severity` | `warning`, `critical`, or that of the rule: `info`, `notice`, `warning`, `critical` |
| `started_at`, `condition_since` | |
| `first`, `highest`, `last` | Value, unit, `calls` (in which it was measured), `matching` (those of the link; [rules](./contracts/rules.md#calls-behind-an-alert)), time; in a comparison also `measured` and `usual`, the two values that it compares. "Highest" is the furthest from the threshold |
| `calls_from` | Earliest start of the calls in the window (R-15) |
| `change` | Number of the last change; from 1 |
| `sent` | By destination: last change delivered, the severity that it knows, time, result, attempts |
| `silence` | ID of the silence that covers it; can be absent |
| `measures` | Tells whether the rule still measures the same, also after a restart |
| `reminded_at` | Last reminder |
| `link`, `highest_link` | What leads to what is behind the last value and behind the highest one: a search with its range, the live panel, a node or the state page |
| `ended_at`, `end_reason` | Of an alert that ended. It stays here until its destinations know, a day at most, and then goes to the history |

Pending conditions are not stored: a restart begins their duration again.

## States

```text
within ──condition──▶ pending ──for──▶ firing ⇄ silenced
   ▲                     │                │
   └──── condition ends ─┘                ├─ recovered        (recover_after)
                                          ├─ without_data     (R-07)
                                          ├─ outside_schedule
                                          ├─ rule_changed     (changed, disabled, deleted)
                                          ├─ object_removed
                                          ├─ expired          (conditions without a state, 1 h)
                                          └─ restored         (FR-028; never notified)
```

A rule and object without an alert is `within`, `few_calls`, `collecting`, `outside_schedule` or `not_evaluated` with its reason (`memory`, `weeks`, `storage`, `missing_object`). Only `within` means that the value is within the threshold. A condition of Aztarn whose feature is not in use is `not_applicable`.

`missing_object`: none of the names of a list exists any more. While some do, the rule goes on with them, and the screen names those that are missing.

A change of `name`, `note`, `destinations`, `reminder` or the end of the schedule does not end alerts; a change of anything that is measured does. A default that is written where there was none is not a change.

## Silence (`alerts/state.json`)

`id`; `rules`, `trunks`, `nodes`, `tenants` (names, up to 100 each; all that are present must match), `everything`, `minimum_severity`; `starts_at`, `ends_at` (≤ 30 days between them, starts ≤ 90 days ahead); `reason` (1–500); `created_by`, `ended_by`, `ended_at`. Kept for 90 days after its end. At most 1,000 that have not ended.

## History line

The alert with `ended_at`, `end_reason`, `silences` (IDs of those that covered it, up to 20) and `deliveries`, up to 50 (`destination`, `change`, `at`, `result`, `attempts`, `error`).

## Destination (configuration; [contracts/configuration.md](./contracts/configuration.md))

| Field | Rule |
|---|---|
| `name` | 1–64 characters a-z, 0-9 and -, unique |
| `kind` | `alertmanager`, `zabbix` or `webhook` |
| `tenants` | Those for which it is reserved, up to 100; empty: for all |

The other keys are those of its kind, in the contract. In memory: `state` (`answers`, `silent`, `refuses`, `unknown` until something was sent), `since`, last error without secrets, queue, dropped, missing or not allowed uses.

## Bounds

| What | Limit | Setting |
|---|---|---|
| Rules; enabled with a search | 500; 50 | fixed |
| Objects of a rule | 1,000; the rest under `other`, counted | fixed |
| Section `alerts`; whole document of definitions | 512 KiB; 1.5 MiB | fixed |
| Memory of the metrics of calls | 16 MiB with 200 trunks and 50 nodes | by `observe.max_series` |
| Memory of the engine | 64 MiB | `alerts.max_bytes` |
| Active alerts of a rule; in all | 100; 2,000 | `alerts.max_per_rule`; fixed |
| Silences | 1,000 | fixed |
| Destinations | 16; 8 addresses of an Alertmanager cluster | fixed |
| Queue of a destination | 1,000 changes | fixed |
| Attempt; answer read | 10 s; 64 KiB | fixed |
| History | 90 days, 256 MiB | `storage.retention.alerts`, `alerts.history_max_bytes` |
| Search in the history | 10 s, 1,000 in a page | fixed |
| Preview | 30 days, one at a time for each person | fixed |
| Test of a destination | one at a time, 10 in a minute | fixed |
| Series | 25,000 | `observe.max_series` |
