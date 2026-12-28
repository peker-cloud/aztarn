# Contract: Configuration, Commands and Metrics

## Configuration file

Rules, thresholds, trunks and numbers are not here (decision D20). These are limits of the machine; all reload without a restart.

| Key | Default | Meaning |
|---|---|---|
| `analysis.series_step` | `5s` | 1s – 60s. For streams that begin afterwards |
| `analysis.series_max_bytes` | `96MiB` | Memory of all series; `0` keeps none, otherwise 1 MiB – 64 GiB |
| `limits.quality_keys` | `5000` | 100 – 1,000,000. Combinations per minute |
| `storage.retention.quality_minute` | `30d` | Whole days. Quality and concurrency per minute. Quarters follow `storage.retention.minute_aggregates` |

## Commands

| Command | Result | Exit |
|---|---|---|
| `aztarn collector api-token set-permissions ID --permission P…` | The whole new list. Shows before and after, and what ended | 0; 1 not valid (AZ-1153); 5 not running; 6 denied; 8 unknown or revoked; 9 audit not writable |
| `aztarn collector definitions show [--effective]` | The document, as JSON | 0; 5; 6 |
| `aztarn collector definitions check FILE` | All errors with their path; does not need the collector | 0; 1 |
| `aztarn collector definitions apply FILE [--version N] [--yes]` | Replaces them; without `--version`, over what there is, after showing the differences and asking (`--yes`: without asking). `-` reads the standard input | 0; 1; 5; 6; 9; 10 changed meanwhile |
| `aztarn collector definitions reset [--yes]` | Defaults again, after showing the differences and asking; the unreadable file is kept with another name | 0; 5; 6; 9 |
| `aztarn collector statistics recompute --from D --to D [--dry-run]` | Per day: calls, rows of difference, or why it cannot | 0; 1; 5; 6; 9; 11 some days not recomputed |

Audit: `api_token.permissions`, `definitions.change`, `definitions.confirm`, `definitions.reset`, `suppression.create`, `suppression.end`, `statistics.recompute`. Access record: `finding.acknowledge`, `finding.undo`, with `call` and `rule`; the record `search` of the list has its `state`, `rule` and `severity`. The text of a note or reason is in no log; that of a reason is in the audit.

## Metrics

Labels have fixed sets of values. Trunks, numbers and names never appear; metrics by trunk belong to 009.

| Metric | Kind | Labels |
|---|---|---|
| `collector_analysis_seconds` | histogram | `when`: `close`, `live`, `again` |
| `collector_analysis_outcomes_total` | counter | `rule`, `result` |
| `collector_analysis_not_evaluated_total` | counter | `reason` |
| `collector_findings_total` | counter | `rule`, `severity`, `suppressed` |
| `collector_analysis_live_paused` | gauge | – |
| `collector_series_bytes`, `collector_series_refused_total` | gauge, counter | – |
| `collector_coverage_entries`, `collector_coverage_evicted_total` | gauge, counter | – |
| `collector_node_drop_intervals_joined_total` | counter | – |
| `collector_quality_keys`, `collector_quality_folded_total` | gauge, counter | – |
| `collector_definitions_version` | gauge | – |
