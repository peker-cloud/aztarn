# Contract: API

Additions to [004](../../004-search-api/contracts/rest-api.md), with its rules.

| Method and path | Permission | With limits | Record |
|---|---|---|---|
| `GET /alerts/active` | `calls.view` | yes | – |
| `GET /alerts/history`, `GET /alerts/{id}` | `calls.view` | yes | access |
| `GET /alerts/rules`, `GET /alerts/rules/{id}` | `calls.view` | no | – |
| `POST /alerts/rules`, `PUT /alerts/rules/{id}`, `DELETE /alerts/rules/{id}` | `alerts.manage` | no | audit |
| `POST /alerts/rules/preview` | `alerts.manage` | no | access |
| `GET /alerts/templates` | `alerts.manage` | no | – |
| `POST /alerts/system-rules` | `alerts.manage` | no | audit |
| `GET /alerts/silences` | `calls.view` | yes | – |
| `POST /alerts/silences`, `POST /alerts/silences/{id}/end` | `alerts.silence` | yes | audit |
| `GET /alerts/destinations` | `alerts.manage` | no | – |
| `POST /alerts/destinations/{name}/test` | `alerts.manage` | no | audit |
| `GET /integration-files/{name}` | `alerts.manage` | no | – |

*With limits*: whether somebody limited to tenants, trunks or nodes may use it.

`GET` and `PUT /definitions` (006) carry the section `alerts`. Changing it there needs `alerts.manage`; without it, a document with another section `alerts` than the present one is refused. The answer of `PUT`, also of a dry run, has `alert_rules_losing`: the rules that name a trunk, tenant or group that the new document does not have. The answer of a revoked node (002) has `alert_rules`, those that name it.

## Answers

- `active`: `{"evaluated_at": …, "highest_severity": "warning", "alerts": […]}`, each one as in a [webhook](./notifications.md#webhook), with `state`, `silence`, `condition_since`, `first`, `highest`, `last`, and `link` and `highest_link`, the pages with what is behind the last two. `highest_severity` is that of those that are not silenced. `link` is null when the person may not see what is behind it. `?severity=`, `?trunk=`, `?node=`, `?tenant=`, `?rule=` (ID or name), each many times.
- `GET /alerts/{id}` adds `highest_severity`, `silences`, `deliveries` (empty without `alerts.manage`) and `more_deliveries`.
- `history` also has the alerts that ended and that a destination does not know of yet. It needs a range, and has the same filters, `end_reason` and the pages of 004.
- `rules`: each rule as in the definitions, with `evaluation`: `state` with its `reason`, `basis`, and the names that are `missing`. `rules/{id}` adds to it `objects`, with the present value of each, up to 1,000.
- `POST` and `PUT` of a rule carry `definitions_version` (refused when it is not the current one, as in 006); `DELETE` takes it in the address. The answer has the new version, the rule and `ended`, the alerts that end because of the change.
- `preview` takes a rule and a range of up to 30 days. It answers with `alerts` (start, end, object, highest value), up to 1,000, `more`, `step_s` and `basis: "started"`.
- `system-rules` takes `rules` (names of templates) and `destinations`; all or none.
- `silences`: a person with limits must name at least one tenant, trunk or node of theirs. Those of others that touch their objects are shown without the names of the rest: `complete` is then false, and the reason is absent.
- `destinations`: name, kind, address without secrets, `unencrypted`, `tenants`, `running_signal`, `state`, `since`, `error`, `error_at`, `queued`, `dropped`, `rules`, and `not_allowed`, those of the rules that could send something beyond its tenants, of which it gets nothing; also those that rules name and are not in the configuration, as `missing`.
- `integration-files` takes `?language=en` or `es`; the answer is the file, as JSON or YAML.
- `test` answers within 10 s: `delivered`, `error`, `took_ms`. One at a time, 10 in a minute.

## Records

| Record | Action |
|---|---|
| Audit | `definitions.change` for rules, the group action and its dismissal, as in 006 |
| Audit | `alert_silence.create`, `alert_silence.end`, `alert_destination.test` |
| Access | `alert.view`, for one alert and for the history |

An end by time is not an action of a person, and leaves no record of the audit; the silence keeps it.

## Search language (004)

`ended`: when the call ended, for stored calls and deep search. RFC 3339, with `>`, `>=`, `<`, `<=` and range: `ended:"2026-01-05T10:00:00Z".."2026-01-05T10:05:00Z"`. It does not replace the time range of the search.

## Errors

| Code | HTTP | When |
|---|---|---|
| AZ-1801 | 400 | The rule is not valid; `values` says where, as for the definitions of 006 |
| AZ-1802 | 409 | A rule with that name exists |
| AZ-1803 | 409 | The limit of rules, or of rules with a search, was reached |
| AZ-1804 | 409 | A destination is reserved for tenants that the rule goes beyond, or the rule is limited by a search |
| AZ-1805 | 404 | No such alert, rule, silence or destination, or it is not theirs |
| AZ-1806 | 400 | The silence is not valid |
| AZ-1807 | 409 | The silence already ended |
| AZ-1808 | 422 | This rule has no preview |
| AZ-1809 | 429 | A test or preview is in progress, or there were too many |
| AZ-1810 | 409 | The change of tenants would leave a rule sending beyond its destination |

Events: AZ-1820 destination silent or answering again, AZ-1821 changes dropped, AZ-1822 a rule does not fit in memory, AZ-1823 more alerts than the limit, AZ-1824 history deleted by size, AZ-1825 state of alerts unreadable (it starts empty, and the file is kept), AZ-1826 series folded.
