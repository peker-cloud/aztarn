# Contract: Pages

Every page is declared once ([research R-02](../research.md)). *Whole*: not for an identity limited to nodes. *M*: a monitoring screen may ask for it. *P*: passive, does not count as use. Answers are `text/html`, `no-store`, except where stated.

| Method and path | Permission | Whole | M | P | Record | What |
|---|---|---|---|---|---|---|
| `GET /` | – (session) | no | yes | no | – | To the first screen that the person may open |
| `GET /sign-in` | public | – | yes | – | – | Form: token, monitoring screen, language; source code link |
| `POST /sign-in` | public | – | yes | – | `session.begin`, `session.end` | Session and the page that was asked for |
| `POST /sign-in/display` | public | – | yes | – | – | `language`, `theme`, `next`: in the cookie `aztarn-display`, which has no identity. Then to the sign-in page |
| `POST /sign-out` | – (session) | no | yes | no | `session.end` | |
| `GET /live` | `calls.view` | no | yes | no | `live.search` | Live panel; `q` |
| `GET /live/panel` | `calls.view` | no | yes | yes | `live.subscribe`, `live.end` | Stream, see [live-panel.md](./live-panel.md) |
| `GET /search` | `calls.view` | no | no | no | `search` | `q`, `from`, `to`, `last`, `cursor`, `saved`; `field`, `op`, `value` are the assisted filter. Only `q` with absolute `from` and `to`, in UTC, answers with results; any other form is redirected to it, and `last` counts over `from` and `to`. `saved` alone is redirected to its query and range at that moment, and stays in the address: it only says which saved search the page offers to change. Without parameters nothing is searched, and the page lists the saved searches |
| `GET /calls/{uuid}` | `calls.view` | no | no | no | `call.open`, once an hour (008) | Call detail without raw SIP; `m` brings a message into sight and does not read it, `page` without script |
| `GET /calls/{uuid}/state` | `calls.view` | no | no | yes | `call.open`, once an hour (008) | JSON with the texts of the page, except its messages, for the script of a call in progress |
| `GET /calls/{uuid}/raw` | `calls.view_raw` | no | no | no | `call.read_raw`, once per visit | JSON as in the API; `visit` |
| `GET /calls/{uuid}/messages/{seq}` | `calls.view_raw` | no | no | no | `call.read_raw` | One message, for browsers without script |
| `GET /compare` | `calls.view` | no | no | no | `call.read_raw`, one per call; without the permission `call.open` | `a` and `b`, the calls; `all` shows also what every call has of its own. `call`, twice, comes from the form of the search and leads to `a` and `b` |
| `GET /deep-searches` | `deep_search` | no | no | no | – | List and form; `q`, `text`, `regex`, `case_sensitive`, `header`, `method`, `code`, `last`, `from`, `to` fill in the form and start nothing |
| `POST /deep-searches` | `deep_search` | no | no | no | `deep_search.create` | The same fields |
| `GET /deep-searches/{id}` | `deep_search` | no | no | no | `deep_search.read_matches` | State and matches, 100 on a page; `cursor`. The record is of the first page, as in the API |
| `GET /deep-searches/{id}/state` | `deep_search` | no | no | yes | – | JSON with the texts of the page, for the progress. With the `cursor` that a page gave, also the matches found since then |
| `POST /deep-searches/{id}/cancel` | `deep_search` | no | no | no | `deep_search.cancel` | |
| `POST /saved-searches` | `calls.view` | no | no | no | – | Create: `name`, `q`, `last` or `from` and `to`, `shared` |
| `POST /saved-searches/{id}` | `calls.view` | no | no | no | – | Change, with the version that was read. After another change the page says how the search is now, with the form again |
| `POST /saved-searches/{id}/delete` | `calls.view` | no | no | no | – | |
| `GET /nodes` | `calls.view` | no | no | no | – | Its nodes; with `nodes.manage`, also the form of a new agent |
| `POST /nodes/enroll` | `nodes.manage` | yes | no | no | audit | `node`, `address`, `ttl`. The command with the token, once. "Back" shows the page without it |
| `GET /nodes/hep-source` | `nodes.manage` | yes | no | no | – | `name`, `addresses`, `id`, `interface`, `server`, `transport`, `no_key`. Command and configuration lines. No parameter for a key |
| `GET /nodes/{id}/revoke` | `nodes.manage` | yes | no | no | – | Confirmation with the name. Only agents: a HEP source ends in the configuration |
| `POST /nodes/{id}/revoke` | `nodes.manage` | yes | no | no | audit | |
| `GET /system` | `settings.manage` | yes | no | no | – | Collector, storage, the latest 200 events |
| `GET /preferences`, `POST /preferences` | – (session) | no | yes | no | – | `language`, `zone`, `theme`, `page_size`, `shortcuts`; `saved` only says that it worked. Also the table of the shortcuts |
| `GET /about` | – (session) | no | yes | no | – | Also shown as a dialog |
| `GET /license` | public | – | yes | – | – | Text of the license, embedded |
| `GET /assets/{hash}/{file}` | public | – | yes | – | – | One year of cache |

"– (session)" is any signed-in person. The navigation is made from the rows that the person may open.

## Answers

- Without a session: 303 to `/sign-in?next=…`, where `next` can only be a path of this table, with its parameters, so that the filters are kept. A request for JSON or a stream gets 401.
- Refused: 403, not found or outside the scope: 404 (the same page), busy: 503, rate: 429 with the time to wait. Each shows the AZ code, the translated text and the request ID.
- An action that worked answers 303 to its result, so that reloading does not repeat it. The enrollment token is the exception: its page answers directly and is not kept.
- An unknown parameter is refused (AZ-1308), as in the API.
- A form that is refused comes back with what was typed, except a token.

## Notices (FR-016)

On every page of a person with `settings.manage` and no limit to nodes, never on a monitoring screen. They are read from memory, without a question to the database, and each links to its part of `/system`.

| Notice | While |
|---|---|
| Writes paused, with what was measured and its limit | The storage is paused |
| The storage does not accept writes | The last write failed |
| End of the certificate of the API | 14 days before, and after it |
| The new certificate files cannot be used | The earlier ones stay in use |
| Data dropped, or deleted before its time: how many events, and the latest | 24 h after an event AZ-1161, AZ-1162, AZ-1214 or AZ-1215 |

## Session in the API

`/api/v1` accepts the session cookie where it accepts a token (004 FR-012). A request with an `Authorization` header ignores the cookie. What changes something must come from the same site (AZ-1401), also `POST /sign-in`. The header `Aztarn-Passive: 1` says that a script asks by itself; that request, and live streams, do not count as use. A monitoring screen gets nothing from the API but `GET /version`.

## Keyboard (FR-007)

The keys of a letter or a sign are off with the preference; the arrows, `Enter`, `Home` and `End` always work in a list that has the focus. None works while a field has the focus: `/` search, `j` `k` or arrows next and previous row, `Enter` open, `Esc` back (first it closes the raw SIP), `r` raw SIP, arrows right and left unfold and fold a message that several nodes saw, `g l` live, `g s` search, `g d` deep search, `g n` nodes, `?` help, a dialog with the keys that the person can use here. Every function has a visible control as well.

> **Added by 009**: alerts, their history, silences, rules and destinations ([contract](../../009-alerts-integrations/contracts/pages.md)).

> **Added by 007**: legs of a call, whole call, links pending review and correlation settings ([contract](../../007-leg-correlation/contracts/pages.md)).

> **Added by 006**: quality, concurrency, findings, trunks and analysis rules, and the diagnostics panel of a call ([contract](../../006-quality-analytics/contracts/pages.md)).
