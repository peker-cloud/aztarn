# Contract: Pages

Rows for the page table of [005](../../005-web-ui/contracts/pages.md). None is open to a monitoring screen.

| Method and path | Permission | Whole | Record | What |
|---|---|---|---|---|
| `GET /calls/{uuid}/whole` | `calls.view` | no | – | The whole call: legs, one flow, media of each leg. `leg` (repeated) chooses them; `m`, `page` as in the call detail |
| `POST /calls/{uuid}/links/{other}` | `correlation.manage` | no | audit | `state` (`confirmed`, `rejected`, `automatic`), `note`, `next` |
| `GET /correlation` | `calls.view` | no | `search` | Links pending review: range, `state`, `method`. In the navigation (`g c`) |
| `GET /correlation/settings`, `POST /correlation/settings` | `correlation.manage` | yes | audit | Methods, headers, hosts, thresholds; state of the sources; values set aside |
| `GET /correlation/similarity`, `POST /correlation/similarity` | `correlation.manage` | yes | audit | Weights, recalibration, return to the initial or earlier values |

## What each screen says

- **Call detail**: a section "Legs of this call" above the flow, only when there are links. One row per leg: number in the order of start, from, to, addresses, duration, final status, and "Deterministic" or "Probable, 82 %" with the method. A button opens the whole call. For a call without links, one closed line, "Linked legs: none", with what each method says inside, as it was when the call closed.
- **Whole call**: the same ladder as a call, with the number of its leg on each message, and a filter by leg. Above it: "Order between legs: by time. Largest correction: 1.2 ms". Below: the media table of each leg.
- **Evidence** of a link: in a line that unfolds, with the values and links to the messages.
- **Lists**: the mark "3 legs" in a row opens the whole call. It is text with an outline, without color.
- **Legs out of reach**: "2 more legs, on nodes that you cannot see". Expired: "1 leg has expired".
- **Colors**: confidence has none. SIP error codes stay red, as everywhere (005 FR-006).
- **Settings** say next to each method what it needs and what it cannot join, and recommend first that the PBX carries an identifier.
- **Live**: the mark and the legs appear without reloading.
