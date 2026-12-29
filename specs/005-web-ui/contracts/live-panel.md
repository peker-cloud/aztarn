# Contract: Live Panel Stream

`GET /live/panel?q=…&size=50`, `text/event-stream`. Internal to the UI: it can change with each version, and the first event says the version. Scripts of others use `/api/v1/live/events`.

| Event | Data |
|---|---|
| `hello` | `version` of the assets: a page of another version loads itself again. `now`: the time of the server, for the elapsed time of the calls |
| `view` | The whole page: `rows` in their order, `total` of calls that match, `active` of all calls in progress in the scope. First after `hello`, and when an update was missed |
| `update` | `rows` that changed (whole rows), `order` (IDs) only when it changed, `gone` (IDs of calls that ended or do not match any more), `total`, `active` |
| `counts` | `as_of`, `today_from` (when today began), `today`, `minutes`: `from` and 60 values of `answered`, `cancelled`, `failed`, `other` and `in_progress`; `last_week` with 60 values, or `null`; `reason`. What needs the storage is `null`, with the code in `reason`, while it does not answer. Once per minute |
| `nodes` | Status, active calls and clock offset of each node, when they change, at most every 5 s |
| `quality` | With `counts`, once per minute. `by`: `trunk`, or `node` while no trunk is defined; `bounds`: the begin of each of the last 12 hours, and the end; `all`: NER, ASR and one-way media of every call of the last hour; `rows` (at most 50, and `more`): `name`, `label`, `calls` (the search that finds them, or `null`), `hour` with the same three, `cells` with the NER, `calls` and `observed` of each step, and `expired` when only the statistics remain. A figure has `value`, `of`, `few` and `crossed` (`warning`, `critical`, or `default` for a threshold that nobody confirmed). `reason`: the code why there are no values, or `null`. One read serves every panel with the same scope and zone |
| `trunks` | Calls in progress by trunk, `none` included, with `nodes` |
| `pace` | `every_ms`: 250, or 5000 while the collector is under pressure. When it changes |
| `beat` | Nothing (`{}`). Every 2 s, so that the page notices a connection that went silent without being closed |
| `end` | `expired`, `revoked`, `renewed`, `sign_out`, `idle`, `max`, `limit`, `max_duration`, `shutdown` |

- **Row**: `id`, `state`, `partial`, `first_at`, `caller`, `callee`, `nodes`, `messages`, `media`: `{"from_caller": {"packets", "lost"}, "from_callee": {…}}`, or `null` while no media was seen; a direction is `null` while no media of it was seen, or while nobody knows which side sent it; the page shows a dash. No raw SIP.
- At most 4 `update` per second for a panel, and one change per second for a call.
- After `max_duration` (`api.stream_max`) the page connects again without a notice.
- The page marks its values as not current 5 s after losing the connection, or 5 s after the last event of one that is silent, with the time of that event. It then connects again; a try without an answer ends after 10 s. `end` with `expired`, `revoked`, `renewed`, `sign_out`, `idle`, `max` or `limit` goes to the sign-in screen.

## Live events of 002 and 004

The live index row and `LiveCall` of the API get `rtp_from_caller` and `rtp_from_callee`, with `packets` and `lost`, `null` while not known. They follow the rule of a stored call: totals of the node that saw most of that direction. `counters` of an event does not change.

`GET /live/events` sends `beat` as well, but only to a request with a session, in place of the comment line every 15 s that a token gets: a script in a page does not see comments. The page of a call in progress uses it.

> **Added by 008**: `incomplete` in the counts and `twice` in the strip, with their sentences under the numbers; the strip is by node or by trunk, the one that the limits of the person allow.

> **Added by 007**: `legs` in each row, with a mark that opens the whole call ([contract](../../007-leg-correlation/contracts/pages.md)).

> **Added by 006**: `trunk_in`, `trunk_out` and `provisional` in each row, values and strip by trunk, and the filters `finding:` and `trunk:` ([contract](../../006-quality-analytics/contracts/pages.md#what-each-screen-says)).
