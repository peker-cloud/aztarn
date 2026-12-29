# Contract: API

Additions to [004](../../004-search-api/contracts/rest-api.md), with its rules.

| Method and path | Permission | Record |
|---|---|---|
| `GET /alerts/active` | `calls.view` | – |
| `GET /alerts/history`, `GET /alerts/{id}` | `calls.view` | access |
| `GET /alerts/rules`, `GET /alerts/rules/{id}` | `calls.view`, without limits | – |
| `POST /alerts/rules`; `PUT`, `DELETE /alerts/rules/{id}` | `alerts.manage` | audit |
| `POST /alerts/rules/preview` | `alerts.manage` | access |
| `GET /alerts/templates` | `alerts.manage` | – |
| `POST /alerts/system-rules` | `alerts.manage` | audit |
| `GET /alerts/silences` | `calls.view` | – |
| `POST /alerts/silences`; `POST /alerts/silences/{id}/end` | `alerts.silence` | audit |
| `GET /alerts/destinations` | `alerts.manage` | – |
| `POST /alerts/destinations/{name}/test` | `alerts.manage` | audit |
| `GET /integration-files/{name}` | `alerts.manage` | – |

`GET` and `PUT /definitions` (006) carry the section `alerts`. Changing it there needs `alerts.manage`; without it, a document with another section `alerts` than the present one is refused.

## Answers

- `active`: `{"evaluated_at": …, "highest_severity": "warning", "alerts": […]}`, each one as in a [webhook](./notifications.md#webhook), with `state`, `silence`, `first`, `highest` and `last`. `?severity=`, `?trunk=`, `?node=`, `?tenant=`, `?rule=`.
- `history` needs a range, and has the same filters, `end_reason` and the pages of 004.
- `rules/{id}` adds `evaluation`: `state` with its reason, `basis`, and the present value of each object, up to 1,000.
- `POST` and `PUT` of a rule carry `definitions_version` (refused when it is not the current one, as in 006). The answer names alerts that ended because of the change.
- `preview` takes a rule and a range of up to 30 days. It answers with `alerts` (start, end, object, highest value), `step_s` and `basis: "started"`.
- `system-rules` takes `rules` (names of templates) and `destinations`; all or none.
- `silences`: a person with limits must name at least one tenant, trunk or node of theirs. Those of others that touch their objects are shown without the names of the rest.
- `destinations`: name, kind, address without secrets, `tenants`, `state`, `since`, `error`, `queued`, `dropped`, `rules`; also those that rules name and are not in the configuration.
- `test` answers within 10 s: `delivered`, `status`, `error`, `took_ms`.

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
| AZ-1801 | 400 | The rule is not valid; `field` says where |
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
