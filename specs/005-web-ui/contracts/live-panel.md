# Contract: Live Panel Stream

`GET /live/panel?q=…&size=50`, `text/event-stream`. Internal to the UI: it can change with each version, and the first event says the version. Scripts of others use `/api/v1/live/events`.

| Event | Data |
|---|---|
| `hello` | `version` of the assets, `zone`, `today_from` (when today began), `filtered` |
| `view` | The whole page: `rows`, `order`, `total` of calls that match. First after `hello`, and when an update was missed |
| `update` | `rows` that changed (whole rows), `order` only when it changed, `total` |
| `counts` | `active` (all calls in progress in the scope), `today`, `minutes` (last hour by outcome and in progress), `last_week` or `null`, `as_of`. What comes from the storage is `null`, with `reason`, while it does not answer. Once per minute, and `active` with each `update` |
| `nodes` | Status, active calls and clock offset of each node, when they change, at most every 5 s |
| `pace` | `every_ms`: 250, or 5000 while the collector is under pressure. When it changes |
| `end` | `expired`, `revoked`, `renewed`, `signed_out`, `idle`, `max_duration`, `shutdown` |

- **Row**: `id`, `state`, `partial`, `first_at`, `caller`, `callee`, `nodes`, `messages`, `media`: `{"from_caller": {"packets", "lost"}, "from_callee": {…}}`, or `null` while no media was seen; a direction is `null` while it is not known. No raw SIP.
- At most 4 `update` per second for a panel, and one change per second for a call.
- A comment line every 15 s. After `max_duration` (`api.stream_max`) the page connects again without a notice.
- The page marks its values as not current 5 s after losing the connection, with the time of the last event. `end` with `expired`, `revoked`, `renewed`, `sign_out`, `idle`, `max` or `limit` goes to the sign-in screen.

## Live events of 002 and 004

The live index row and `LiveCall` of the API get `rtp_from_caller` and `rtp_from_callee`, with `packets` and `lost`, `null` while not known. They follow the rule of a stored call: totals of the node that saw most of that direction. `counters` of an event does not change.
