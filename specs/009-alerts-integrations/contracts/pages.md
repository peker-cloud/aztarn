# Contract: Pages

Additions to [005](../../005-web-ui/contracts/pages.md), inside its frame and rules. Texts in the catalogs, en and es.

| Page | Permission | Content |
|---|---|---|
| `/alerts` | `calls.view` | Active alerts, newest first; filters; silenced ones apart. "Silence…" on each. Updated by itself |
| `/alerts/{id}` | `calls.view` | Values against the threshold, times, calls or state behind it, silences, deliveries (those only with `alerts.manage`) |
| `/alerts/history` | `calls.view` | Range, filters, pages |
| `/alerts/silences` | `calls.view` | Now, planned, ended. Form with `alerts.silence` |
| `/alerts/rules` | `calls.view`, without limits | Rules with present value beside the threshold and state with its reason. With `alerts.manage`, also the switch and the templates |
| `/alerts/rules/edit` | `alerts.manage` | Form of one rule, preview, who uses what |
| `/alerts/setup` | `alerts.manage` | The group action: list with thresholds, all ticked, destinations, one button |
| `/alerts/destinations` | `alerts.manage` | State, test, rules that use each; dashboards and template to download |

The navigation gains "Alerts" with the number of active alerts that are not silenced, for whoever has `calls.view`.

## Routes

| Method and path | Permission | Whole | Record | What |
|---|---|---|---|---|
| `GET /alerts`, `GET /alerts/live` | `calls.view` | no | – | List; and its changes, by the stream of 005 |
| `GET /alerts/{id}`, `GET /alerts/history` | `calls.view` | no | `alert.view` | |
| `GET /alerts/silences` | `calls.view` | no | – | |
| `POST /alerts/silences`, `POST /alerts/silences/{id}/end` | `alerts.silence` | no | – (audit) | `rule`, `trunk`, `node`, `tenant`, `everything`, `severity`, `from`, `to`, `reason` |
| `GET /alerts/rules` | `calls.view` | yes | – | |
| `GET /alerts/rules/edit`, `GET /alerts/setup`, `GET /alerts/destinations` | `alerts.manage` | yes | – | `rule`, `template` |
| `POST /alerts/rules`, `POST /alerts/rules/{id}/action` | `alerts.manage` | yes | – (audit) | The fields of a rule and `version`; `do` is `enable`, `disable` or `delete` |
| `POST /alerts/rules/preview` | `alerts.manage` | yes | `search` | |
| `POST /alerts/setup`, `POST /alerts/setup/dismiss` | `alerts.manage` | yes | – (audit) | `rule`, `destination`, `version` |
| `POST /alerts/destinations/{name}/test` | `alerts.manage` | yes | – (audit) | |
| `GET /alerts/files/{name}` | `alerts.manage` | yes | – | |

## Rules

- **Colors**: the severity has its color and always its name, because an administrator set that threshold (006 FR-034). Values that are within, few calls and not evaluated have none. A destination that does not answer is text and mark in neutral colors.
- **Without rules**, `/alerts` says that nothing is evaluated and offers `/alerts/setup` to whoever can; others see only the sentence.
- **An empty list** never concludes that everything is in order. It says "No active alerts. 12 rules evaluated, 1 not evaluated", with a link to the reason.
- **Numbers of an alert**: "6 of 125 calls"; the first one is the link.
- **A rule limited by a search** has the reserved destinations disabled, with the reason.
- **Basis**: beside each value, "calls that ended", "calls that started" or "calls in progress".
- **Quick silence**: 1, 2, 4 or 8 hours, or until a time; the reason is required.
- **A limited person** sees the count of their own alerts in the navigation, and nothing says that there are others.
- **The forms work without scripts**, with a keyboard and a screen reader. A change of the list is announced politely, without sound.
