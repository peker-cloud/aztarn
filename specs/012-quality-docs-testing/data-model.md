# Data Model: Test Strategy and Documentation Set

Entities from the spec's Key Entities section, plus the supporting entities the design needs. This feature stores nothing in a database: every entity is a versioned file in the repository or an artifact under `build/`. The exact file schemas are in [contracts/](./contracts/).

---

## Golden case

One directory under `testdata/golden/<case-id>/`. Schema: [contracts/golden-case.md](./contracts/golden-case.md).

| Field (`case.yaml`) | Type | Rules |
|---|---|---|
| `id` | string | Same as the directory name; `^[a-z0-9][a-z0-9-]{2,63}$`; unique |
| `description` | string | 1–500 characters, English, neutral vocabulary (Principle XV) |
| `tags` | list of string | From a fixed vocabulary (`multi-node`, `forked`, `b2bua`, `one-way-media`, `clock-skew`, `tcp`, `fragmented`, `hep`, `registration`, `scanner`, …) |
| `origin` | enum | `field-anonymized`, `synthetic`, `lab` |
| `anonymized` | object | Required when `origin=field-anonymized`: `tool_version`, `options` (rtp-payload, time-shift, scrub-agents), `verified: true` |
| `requirements` | list of req ID | Qualified IDs (`002/FR-005`); each must exist in the requirement catalog |
| `profiles` | list of enum | Analysis profiles that have expected findings and measurements: `conservative`, `standard`, `strict` |
| `clock_skews` | map node → µs | Known injected offsets, for clock correction checks (optional) |
| `clock_offsets` | map node → list of {`t_us`, `offset_us`} | Offsets that change during the capture (drift, steps), relative to the capture start, with increasing `t_us`; linear between points. A node listed here uses this series instead of `clock_skews` (optional) |
| `reviewed` | bool | `false` after `golden-add`; the suite fails until a reviewer sets it to `true` |
| `reviewed_by` | string | A role or handle; must not contain an email address |

**Files**: `capture.pcapng` (at most 2 MB, uncompressed). Under `expected/`: `assembly.yaml`, `counters.yaml`, `measurements.<profile>.yaml`, `findings.<profile>.yaml`, `correlation.yaml`, plus feature-specific files (`registration.yaml`, `export.yaml`, …). Each expected file is optional, but a case needs at least one.

**State transitions**:

```text
(captured) --anonymize+verify--> (anonymized) --golden-add--> UNREVIEWED --review--> REVIEWED
REVIEWED --golden-add (regenerate)--> UNREVIEWED
```

A case is never committed while still in the anonymized state without expected files, because `make check` rejects a case directory without `case.yaml` and at least one expected file.

## Golden stage

A comparison step that a feature registers in code (`internal/golden`).

| Field | Type | Rules |
|---|---|---|
| `name` | string | Matches the expected file stem (`assembly`, `counters`, …); unique |
| `per_profile` | bool | When true, runs once per profile listed in `case.yaml` |
| `run` | func(capture, case) → canonical result | Deterministic; uses the fake clock; no network |
| `render` | func(result) → text | Optional human rendering for diffs (the `assembly` ladder) |

Relationship: Golden case 1 — N expected files; each expected file 0..1 registered stage. With 0 stages the file is reported as `pending`.

## Requirement and requirement annotation

| Entity | Fields | Rules |
|---|---|---|
| Requirement | `spec` (NNN), `id` (FR-xxx[a-z]), `text`, `spec_status` | Parsed from `specs/NNN-*/spec.md` lines `- **FR-xxx**:`; key `NNN/FR-xxx` |
| Annotation | `test` (package + function or file), `requirements` (list of keys), `suite` | From `// Requirements:` doc comments (Go) or `# Requirements:` headers; an unknown key is an error |

Derived per requirement: `tests` (count), `passed`, `failed`, `status` ∈ {`covered`, `failing`, `uncovered`, `pending`}. A requirement is `pending` when it is uncovered and its specification status is `Draft` or `Planned`, or when it is listed under the specification's `## Delivery Passes` section and the status is not yet `Implemented`.

## Test suite run and test report

| Field | Type | Notes |
|---|---|---|
| `suite` | enum | `unit`, `golden`, `storage`, `integration`, `e2e`, `security` |
| `status` | enum | `passed`, `failed`, `skipped` |
| `skip_reason` | string | Required when skipped; names the missing prerequisite and the doc page |
| `counts` | object | `passed`, `failed`, `skipped` (per test) |
| `duration_ms` | int | |
| `seed` | int | The `-shuffle` seed |

The test report adds `requirements[]` (above), `golden[]` (per case and stage: `passed`, `failed`, `pending`, `unreviewed`) and the environment (Go version, OS, kernel). Schema: [contracts/reports.md](./contracts/reports.md).

## Fuzz target

| Field | Type | Rules |
|---|---|---|
| `package` | import path | Must contain at least one `Fuzz` function when the package is marked `//aztarn:parser` |
| `name` | string | `FuzzXxx` |
| `corpus_dir` | path | `<package>/testdata/fuzz/<name>/`; committed; replayed by plain `go test` |
| `seed_source` | enum | `golden-extract`, `handwritten` |

Lifecycle: a crash found by `make fuzz` is written to `corpus_dir`. The fix commit includes both the crasher file and the fix, and the crasher is replayed on every `go test` from then on.

## Benchmark profile

`bench/profiles/<name>.yaml`; the default is `reference`.

| Field | Type | Rules |
|---|---|---|
| `name` | string | |
| `hardware` | object | `arch`, `cores_physical`, `min_base_ghz`, `microarch_min_year`, `memory_gb`, `disk` (`nvme`), `kernel_major`; no vendor or model names |
| `collector_limits` | object | `cpus: 2`, `memory_gb: 4` (cgroup) |
| `rates` | object | `agent_concurrent_calls: 100`, `agent_rtp_pps: 10000`, `collector_concurrent_calls: 5000`, `collector_new_cps: 50`, `steady_window_s`, `duration_s` |
| `dataset` | object | `days: 30`, `calls_target_day: 2400000`, `density_other_days: 0.10`, `detail_sample: 100000` |

## Budget

`bench/budgets.yaml`, one entry per budget in the constitution table.

| Field | Type | Rules |
|---|---|---|
| `id` | string | Stable, for example `agent.cpu`, `agent.rss`, `agent.disk_writes`, `agent.net_per_call`, `collector.sustain_drops`, `live.latency_p99`, `call.open_p95`, `search.1d_p95`, `collector.idle_rss`, `storage.bytes_per_call` |
| `metric` | string | Name of the metric produced by the benchmark |
| `comparator` | enum | `lt`, `le`, `eq` |
| `value` / `unit` | number / string | For example `1` / `percent_of_core`, `30` / `MiB`, `0` / `bytes` |
| `source` | string | `constitution`; a test checks the value against the constitution table |
| `informational` | bool | `true` for "to be measured and documented" budgets (storage per call): reported, never failing |

## Benchmark report

`build/bench/report.{json,md}`; release copies go in `bench/reports/vX.Y.Z.{json,md}`.

| Field | Type | Notes |
|---|---|---|
| `version`, `commit`, `date` | string | |
| `profile` | string | Plus the `host_fingerprint` and the environment actually detected |
| `results[]` | list | `budget_id` or `micro` name, `measured`, `unit`, `samples`, `threshold`, `result` ∈ {`pass`, `fail`, `info`}, `previous`, `delta_pct`, `regression` (bool) |
| `baseline` | string | The previous report used for comparison, or `none` |

## Documentation page

A Markdown file under `docs/<lang>/`. Its section membership comes from `docs/map.yaml`. Schema: [contracts/docs-conventions.md](./contracts/docs-conventions.md).

| Field | Type | Rules |
|---|---|---|
| `path` | relative path | Same relative path under `docs/en/` and `docs/es/` |
| `lang` | enum | `en`, `es` |
| `section` | int 1–13 | Matches FR-010 numbering through `docs/map.yaml` |
| `title` | string | Front matter; translated |
| `generated` | string or null | Generator name (`docgen:config`, `docgen:metrics`, `docgen:errors`, `docgen:api`, `docgen:glossary`) or null for hand-written pages |
| `source_sha256` | hex | `es` pages only: hash of the `en` page they translate; must match |
| `quickstart_steps` | derived | Code blocks preceded by `<!-- test: quickstart step=N -->` |

Validation: both languages exist; the heading-level sequence and the count of code blocks match; shell, PowerShell and YAML code blocks are identical; links and anchors resolve; no banned vocabulary; generated pages match a fresh generation.

## Anonymization mapping

Created during one `aztarn anonymize` run. It is written to disk only with `--mapping`, and never inside the repository.

| Field | Type | Rules |
|---|---|---|
| `kind` | enum | `ipv4`, `ipv6`, `domain`, `user`, `number`, `token` (tag, Call-ID, branch, nonce) |
| `original` | string | Sensitive |
| `synthetic` | string | IPv4 from RFC 5737 ranges; IPv6 from 2001:db8::/32; domains under example.com, example.org or example.net; numbers `+?555…` keeping the digit count; tokens of the same length |
| `first_seen` | packet index | Determines allocation order (deterministic) |

Invariants: the mapping is one-to-one within a kind; the same original always maps to the same synthetic value across all packets and, when `--mapping-in` is used, across captures. If there are more than 762 IPv4 addresses, the run stops with an error.

## Synthetic traffic profile

`testdata/synth/profiles/<name>.yaml`: `seed`, `call_mix` (answer ratio, final response weights), `duration` (lognormal mu, sigma, cap), `codecs`, `quality` (rates of loss, burst, jitter, one-way, no-media, missing-RTCP), `topology` (nodes, B2BUA legs, forking ratio, clock skews), `noise` (OPTIONS per second, REGISTER with challenge ratio, scanner bursts). Output modes: `pcapng`, `hep`, `agent`, `rows`.
