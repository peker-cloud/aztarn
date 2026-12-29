# Research: Alerts and Integrations

Decisions of the plan of [spec.md](./spec.md). Measured on a laptop with 4 cores (i5, 11th generation), not on the reference hardware.

## R-01. When a call counts (FR-001, FR-010, SC-007)

- **Decision**: What describes a result or the media (ASR, NER, SER, SEER, ACD, SRD, codes, findings, one-way media, loss, jitter, MOS) counts a call when it **ends**. What describes traffic (attempts, absence of calls, spikes of a destination group) counts it when it **starts**. Concurrency and media so far use the calls in progress. The formulas are those of 006.
- **Rationale**: The quality view counts a call in the minute in which it started and corrects that minute later. In the last minutes, only the calls that failed have ended, so ASR would look low on every trunk with long calls. In the other direction, a wave of long calls to one destination would be seen an hour late if it were counted at the end.
- **Consequence**: The same five minutes can give another number in the quality view. Totals over a long time are the same. The screens name the basis: "calls that ended" or "calls that started".
- **Alternatives considered**: Counting by start as in 006, and waiting until most calls have ended: with calls of one hour it is late or false. Storing the statistics twice: doubles their space for a difference that only matters in the last minutes.

## R-02. Engine (FR-001, FR-002, FR-012, SC-001, SC-002, SC-010)

- **Decision**: Package `internal/alerts`. Each enabled rule keeps, for each object (trunk, node, tenant, destination group or all), a ring of at most 21 slots with only the numbers that its metric needs, and their running sum. A slot is a twentieth of the window and at least one evaluation interval. Each evaluation takes away the slot that left the window, so its cost does not depend on the number of calls. Rules with the same metric, limits, division and window share their rings.
- **Fed by** the same record that the quality collector gets at the close of a call, and by the same notice of calls that begin, change and end. Without enabled rules the engine is not subscribed. The metrics of calls (R-13) are another subscriber, which is always there and has its own budget (SC-010).
- **Measured** with a prototype:

  | | Time of one evaluation | Memory |
  |---|---|---|
  | 100 rules × 200 trunks, 30 of them with percentiles | 12 ms | 53 MiB |
  | The complete statistics of 006 added again for **one** rule × 200 trunks × 5 minutes | 14 ms | – |

  The second way would take 1.4 s for 100 rules. With the first, 12 ms every 15 s is 0.1 % of a core. The benchmark of the feature repeats it with real calls and ingest.
- **Memory** is limited by `alerts.max_bytes` (64 MiB). A rule that does not fit is shown as not evaluated, with the reason. Rings of an object without calls for a whole window are released.
- **Limits by a search** (FR-003): the query is evaluated on the call at its close, with the evaluator that the live panel has. At most 50 enabled rules have one. Fields that only the stored calls have are refused when the rule is saved.
- **Window**: 1 minute to 1 hour, 5 minutes by default. An hour is enough for an alert; longer trends belong to the quality view.

## R-03. Start and restart (FR-015)

- **Decision**: A rule starts evaluating when it has observed one whole window: after a start of the collector, after it is enabled, and after a change of what it counts. Until then it says "Collecting since 10:02, evaluates from 10:07". An alert that was firing stays as it was, marked as not evaluated now, and goes on to its end only with values. Rules on the state of the collector and on calls in progress do not wait, except for nodes: they get their own limit plus two minutes after a start.
- **Alternatives considered**: Filling the window from the stored minutes: they count by start (R-01), so the first values after each restart would be the misleading ones. Reading the stored calls by their end: one more way to calculate, for a wait of five minutes. Writing the rings to disk: up to 50 MiB for each stop, and calls during the stop are missing anyway.
- **Durations** use the monotonic clock while the collector runs, so a jump of the clock does not shorten them (edge case).

## R-04. Comparison (FR-002)

- **With the minutes before**: the ring has twice the slots; the rule gives a change in percent and a minimum number of calls in both halves (for the attempts themselves, in one of them).
- **With previous weeks**: the stored quarters of the same weekday and time in up to 4 weeks, as in 006 R-13, read in the background each quarter of an hour, one query at a time, with the limits of a search. The window is 15 minutes to 1 hour. The rule needs data of at least 2 weeks by default; with fewer it is shown as not evaluated, with how many there are.
- **Previous weeks count by start, and rates by end** (R-01). In quarters that are complete the difference is small, because both have the long and the short calls of a stable traffic. The screen names it. Traffic rules have no difference.
- **If the storage does not answer**, the values read for the next two quarters are used, then the rule is not evaluated.

## R-05. State of Aztarn itself (FR-002, FR-032)

- **Decision**: Rules read conditions, not events. An event tells that something happened; a condition tells whether it still does, which an alert needs to end. The collector already has nearly all of them for its state page. Conditions are read from memory at each evaluation.
- **Revoked nodes** are left out of every rule. They are never deleted, so otherwise they would be silent for ever.
- **Conditions** that come from counters (drops of an agent or of the collector) hold while the counter grew in the last window.
- **Events without a state** (access record deleted, record altered): they start an alert that ends after one hour, and stays in the history. The list is in [contracts/rules.md](./contracts/rules.md#state-of-aztarn).
- **Group action** (FR-032): one change of the definitions with several rules, so one version and one record that names each of them.

## R-06. Where each thing lives (FR-004, FR-015, FR-016, FR-027)

- **Rules**: section `alerts` of the definitions (006), with its validation as a whole, refusal of an old version, audit, backup and document in the API. The section has a limit of its own, 512 KiB, and that of the document goes from 1 MiB to 1.5 MiB, so that many rules never keep somebody from saving a trunk. As `correlation` and `tenants`, it needs its own permission.
- **Active alerts and silences**: `alerts/state.json` in the state directory, written once at most for each evaluation, before anything is sent. At most 2,000 alerts of about 1 KiB.
- **History**: `alerts/history-YYYY-MM-DD.jsonl` by the day of its end, one line for each alert that ended, with its deliveries. Deleted by age (90 days) and by size (256 MiB, the oldest first, with an event). An alert has at most 50 deliveries written, and the rest as a count. A search always has a time range and reads by day, with a limit of 10 s, as the audit viewer.
- **Rationale**: 003 FR-005 already keeps in the state directory what must work without the database, and an alert about the database is the example. It gets amended: it still names alert rules among the tables.
- **Alternatives considered**: History in the database: needs two migrations, a second copy while it does not answer, and alerts about its own absence would arrive late. The audit chain for the history: it is not a record of what people did; silences and rules are, and those go to the audit.

## R-07. Life of an alert (FR-012, FR-015, SC-004)

- One alert for each rule and object, with an identifier. Its states and changes are in [data-model.md](./data-model.md#states).
- **Each change has a number.** The identifier of a notification is alert + number + destination, the same in each attempt. The state is on disk before the first attempt, and the result after it. If the collector stops in between, the same notification goes again with the same identifier: the receiver can tell, and Alertmanager and Zabbix only have the latest state.
- **No data**: after the longest of 30 minutes and two windows without enough calls, the alert ends as "without data". It is not shown or sent as recovered.
- **Two thresholds**: a rule can have "warning" and "critical" values, or one severity. A change between them is a change of the same alert, with the same durations.
- **Deleted objects**: a rule that names a trunk, node or tenant which does not exist is shown as not evaluated; an alert about it ends as "object removed".

## R-08. Silences (FR-004, FR-023)

- They match by rule, trunk, node, tenant and minimum severity; at least one of the first four, or an explicit "everything", which needs somebody without limits.
- A silence stops notifications, not evaluation or history. If it starts while an alert fires, the destinations get nothing more, except its end. If the alert started under the silence and ended under it, nothing is ever sent.
- At its end, or when somebody ends it, alerts that still fire are notified as a start with their real start time.
- For Alertmanager, a silenced alert that was already sent goes on being refreshed, because otherwise it would end there by itself. For Zabbix, one that was sent keeps its severity until it ends, and one that was not sent does not count.

## R-09. Delivery (FR-008, FR-021, SC-005)

- **Decision**: One goroutine and one queue of 1,000 changes for each destination. For the same alert, a newer change replaces the one that waits. After three failed attempts the destination is "silent": its queue is emptied, it is tried again every 5 s to 5 min, and on the first success it gets the present state: alerts that fire, and the end of those that it knew. An attempt without an answer can have arrived, so an alert of any attempt counts as known, also of those while it was silent and of one that a stop of the collector cut.
- **Limits**: 10 s for each attempt, answers of at most 64 KiB, 100 alerts in each webhook request and Alertmanager request.
- **Together**: changes of one evaluation go in one request, so 200 trunks that fire at once are two webhook requests. Above 100 active alerts of a rule, the rest is one alert that says how many there are.
- **Refused by the destination** (4xx except 408 and 429): not repeated; shown with the answer. Alertmanager does not document that a request with one refused alert keeps the others, so after a 400 the alerts are sent one by one.
- **Address**: no redirections, no proxy of the environment, no user and password in the URL. The operator writes the address in the file, so private addresses are allowed, which is where Alertmanager and Zabbix usually are. The API and the UI cannot set it.

## R-10. Alertmanager (FR-005)

- `POST /api/v2/alerts`, a JSON list. `labels` identify the alert, so they have only what does not change: `alertname`, `rule`, `trunk`, `node`, `tenant`, `destination_group`, `severity`, and `job="aztarn"`. The value goes in `annotations`. A change of severity ends one and starts the other.
- `endsAt` is always sent: for an alert that fires, now + 4 refreshes; without it, Alertmanager would use its own `resolve_timeout`, 5 minutes by default. The refresh is 1 minute, and the end is repeated for 5 minutes, as its documentation asks.
- Sent to **every** address of the cluster, never to one of them: its documentation says so. Each address has its own queue and state.
- Basic authentication or a bearer token, from a variable or a file, and an own certification authority, are optional.
- Sources: [Alerts API](https://prometheus.io/docs/alerting/latest/alerts_api/), [high availability](https://prometheus.io/docs/alerting/latest/high_availability/), [configuration](https://prometheus.io/docs/alerting/latest/configuration/).

## R-11. Zabbix (FR-006)

- **Protocol**: `ZBXD`, one byte of flags (`0x01`), length and reserved field, 4 bytes each, little-endian, and the JSON of `sender data`. The answer says how many values were processed and failed, not which ones. So the values of an alert go apart from the periodic ones, and a failed value is repeated in the next period: Zabbix refuses the values of a trunk that it just discovered until its server knows the new items.
- **Template**, for one host "Aztarn": discovery of trunks and of nodes, and items by trunk (attempts, calls in progress, ASR, NER, one-way media, highest severity of an active alert, text of that alert), by node (state, seconds without data, highest severity) and of the installation. Triggers read the highest severity, so the thresholds have one home: Aztarn. Values each minute, discovery each hour and when it changes.
- **Encryption**: with certificates, TLS 1.2 or 1.3. Zabbix can also use a shared key (PSK), which the library of Go does not offer; a TLS implementation of a third party, only for this, is not worth its risk. The documentation says to use certificates, or a tunnel, or a proxy of Zabbix on the same host. Accepted in the review of the plan.
- **Versions**: 6.0, 7.0, 7.4 and 8.0 are supported by their maker today. The template is written in the format of 6.0. Its documentation says that newer versions import older formats, but some imports failed in its bug tracker, so the test imports it in the oldest and the newest one.
- Not found in the documentation, and confirmed with real servers 6.0 and 8.0 (`tools/alerts-lab`): discovery takes values from the trapper in both; packets of 250 values are taken; the template of the format 6.0 is imported in both, also a second time over itself; names with quotes and commas work in the keys; the text of the alert shows in the problem.
- Found by that test: an item without *allowed hosts* takes values from everywhere in 6.0, and only from the server itself in 8.0, where the import writes `127.0.0.1,::1`. **Decision**: the template has a macro `{$AZTARN.HOSTS}` with that value, so that both versions behave the same and nobody is open without knowing. Whoever imports it writes the address of the collector there.
- **By HTTP**: Zabbix reads `GET /api/v1/alerts/active` with a token that has only `calls.view`. An example of the item is in the documentation, not a second template.
- Sources: [sender protocol](https://www.zabbix.com/documentation/current/en/manual/concepts/sender/sender_protocol), [header](https://www.zabbix.com/documentation/7.4/en/manual/appendix/protocols/header_datalen), [encryption](https://www.zabbix.com/documentation/current/en/manual/encryption), [discovery](https://www.zabbix.com/documentation/current/en/manual/discovery/low_level_discovery), [trapper items](https://www.zabbix.com/documentation/current/en/manual/config/items/itemtypes/trapper), [compatibility](https://www.zabbix.com/documentation/7.0/en/manual/appendix/compatibility).

## R-12. Webhook (FR-007)

- Format in [contracts/notifications.md](./contracts/notifications.md). The signature covers the time and the body, so that a request cannot be repeated later with another time. Two secrets can be valid at once, to change them without losing notifications: both signatures are sent.
- `https` is required, except for `allow_unencrypted: true`, which the state page shows.
- Any 2xx is a success.

## R-13. Metrics by trunk (FR-009, FR-010, FR-025, SC-003)

- **Decision**: Separate families for the total, trunks, nodes and tenants, and never their product: 200 trunks × 50 nodes × 20 tenants would be 200,000 series for each metric.
- **Series**: at most 80 for each trunk (40 for each direction, which exists only when it has calls) and 40 for each node and tenant.

  | | Series |
  |---|---|
  | 200 trunks, both directions | 16,000 |
  | 50 nodes | 2,000 |
  | 20 tenants | 800 |
  | Those of today, and agents (50 × 30) | about 2,000 |
  | Total | about 20,800 |

  The limit is `observe.max_series`, 25,000. Above it, new trunks count under `other`.
- **Counted** as in R-01: attempts when they start, the rest when a call ends, which is what a counter that only grows needs. They begin at zero with each start, as every counter of Prometheus.
- **Who sees names** (`observe.names`):

  | Value | Trunks, tenants and destination names |
  |---|---|
  | `local` (default) | For the server itself without a token, and for whoever presents it |
  | `token` | Only with the token |
  | `off` | Nobody |

  Without the right, the request gets the metrics of today, not an error (FR-009). "The server itself" is a connection from a loopback address without headers of a proxy (`Forwarded`, `X-Forwarded-For`, `X-Real-IP`, `Via`).
- **A limit of this**: a reverse proxy on the same server that adds none of those headers looks like the server itself. It cannot be detected. The documentation of the installation says to use `token` there, and the state page shows which value is in use.
- **Encrypted**: the same page is also at `/metrics` of the listener of the API, which has TLS, and there it always asks for the token. The token on the port without encryption, from another host, gives a notice in the log and in the state page.
- **Alternatives considered**: An API token instead of one of its own: it expires, and Prometheus would lose the metrics without anybody noticing. A second TLS configuration for the port of the metrics: one more certificate to renew.

## R-14. Dashboards and template (FR-006, FR-011)

- **Decision**: Written by hand once as data in Go beside the list of metrics, and generated by `tools/docgen` into `internal/integrations/files/{en,es}/`, for whoever takes them from the repository. The binary makes them from the same data when somebody asks for one, in the language of that person, so it carries no copy. A check fails when a file is not the generated one, or a query names a metric or label that does not exist.
- Obtained from the screen of destinations, the API, or `aztarn collector integration-file NAME`.
- Links use a variable `aztarn_url` of the dashboard, which the download fills with the public address when there is one, and the search language with the trunk and the times of the panel.
- Valid for Grafana 10 and newer, with panels that it has without plugins. The test imports them into a real Grafana, runs each query, and follows the link of a point with a browser: the name of the trunk and the times arrive (`tools/alerts-lab`).

## R-15. Link to the calls (FR-013, SC-007)

- The search had no way to ask for calls by their end. **Decision**: field `ended` of the search language, for calls that ended: `ended:>=2026-01-05T10:00:00Z`. The column exists, so there is no migration.
- An alert keeps the earliest start among the calls that it counted, so the range of the link is exactly wide enough and each query still has a time range. The alert whose calls are many hours long gets a wide range; with the trunk filter it uses the index.
- Calls in progress: the link goes to the live panel with the same filter.
- **Which calls**: each rule type has a search, in [contracts/rules.md](./contracts/rules.md#calls-behind-an-alert). The engine counts them with that same search, evaluated on the call when it closes, so the number in the alert (`matching`) and in the search are the same by construction. `calls` is the other number: in how many calls the value was measured.
- Tested for every rule type with calls behind it.

## R-16. Preview of the past days (FR-014)

- Reads the stored statistics by quarter, or by minute where they still exist and the range is at most 24 hours, through the views of 006 with the limits of a search, and runs the same evaluation over them. It counts by start (R-01) and cannot see steps shorter than the rows. The screen says "Approximate: calls by when they started, every 15 minutes".
- Not available for limits by a search, calls in progress and the state of Aztarn: nothing stored has them.

## R-17. Permissions and tenants (FR-023, FR-024, SC-009)

- `alerts.manage` (rules, test of a destination, group action): on the whole installation, for `admin`. `alerts.silence`: works with limits, for `operator`, `listener` and `admin`. Seeing alerts is `calls.view`, and so is reading the rules and their present state, for who has no limits, as with the analysis rules of 006: whoever is on duty needs to know what is evaluated and to choose a rule in a silence.
- **What a limited person sees**: alerts whose object is theirs: tenant, trunk or node. One about everything, a destination group or the state of Aztarn is not theirs. There is no count of what is left out. Trunk names of others never appear, because an alert names only its own object.
- **The name and note of a rule** are written by an administrator and reach whoever sees the alert. The form says so beside the field.
- **A reserved destination** (`tenants` in the configuration): a rule can use it when each object that it can produce belongs to those tenants. It is checked when a rule or the tenants are saved, and again before each delivery, because the configuration file can change later. Then it is not sent, and the state of the destination says why. A rule limited by a search cannot use one: nothing shows in advance whose calls it will find.

## R-18. Rejected dependencies (Principle XII)

None is added. The clients of Alertmanager and Prometheus bring dozens of modules for a list of JSON and a text format that the collector already writes.

## R-19. Tests

- Unit tests with a simulated clock for each rule type and state; table of the matrix of access; isolation suite of 008 with the new paths.
- Receivers of test in `internal/testkit/receivers`: webhook that verifies signatures, delays and errors; Alertmanager and Zabbix that validate the protocol.
- `tools/alerts-lab`: real Alertmanager, Zabbix (6.0 and 8.0), Prometheus and Grafana in containers, one at a time, run by hand and never part of `make test`. Removed at the end.
- Fuzzing: rule document, answer of Zabbix, value of `ended`, history lines.
- Benchmark profile `alerts`: 100 rules, 200 trunks, sustained ingest.
