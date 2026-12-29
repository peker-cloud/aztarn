# Contract: Pages

Rows for the page table of [005](../../005-web-ui/contracts/pages.md). None is open to a monitoring screen.

| Method and path | Permission | Whole | Record | What |
|---|---|---|---|---|
| `GET /calls/{uuid}/whole` | `calls.view` | no | `call.open`, once an hour (008) | The whole call: legs, one flow, media of each leg. `leg` (repeated) chooses them; `m`, `page` as in the call detail |
| `POST /calls/{uuid}/links/{other}` | `correlation.manage` | no | audit | `state` (`confirmed`, `rejected`, `automatic`), `note`, `next` |
| `GET /correlation` | `calls.view` | no | `search` | Links pending review, both legs side by side: range, `state`, `method`, `below` (confidence), `cursor`. In the navigation (`g c`) |
| `GET /correlation/settings`, `POST /correlation/settings` | `correlation.manage` | yes | audit | Methods, headers, hosts, thresholds; state of the sources; values set aside |
| `GET /correlation/similarity` | `correlation.manage` | yes | – | Weights in use, initial and earlier values |
| `POST /correlation/similarity` | `correlation.manage` | yes | audit, `search` | `do`: `propose` (a recalibration, which changes nothing), `save`, `initial`, `earlier` |

## What each screen says

- **Call detail**: a section "Legs of this call" above the flow, only when there are links. One row per leg: number in the order of start, start, from, to, addresses, nodes, duration, final status, and "Deterministic" or "Probable, 82 %" with the method. A button opens the whole call. For a call without links, one closed line, "Linked legs: none", with what each method says inside, as it was when the call closed.
- **Whole call**: the same ladder as a call, with the number of its leg on each message. The table of legs has a box for each one: those marked are in the flow, which is the filter by leg and the choice of up to 16. Above it: "Order between legs: by time. Largest correction: 1.2 ms". Below: the media table of each leg.
- **Evidence** of a link: in a line that unfolds, with the values and links to the messages. Who may review it does so there, once both calls are stored: confirm, reject, undo, with a note.
- **Rejected and withdrawn links** of a call: in another line that unfolds, with who and when, or why it was withdrawn.
- **Lists**: the mark "3 legs" in a row opens the whole call. It is text with an outline, without color.
- **Legs out of reach**: "2 more legs, outside what you can see". Expired: "1 leg has expired".
- **Colors**: confidence has none. SIP error codes stay red, as everywhere (005 FR-006).
- **Settings** say next to each method what it needs and what it cannot join, and recommend first that the PBX carries an identifier.
- **Live**: the mark and the legs appear without reloading. In the whole call, new messages appear by themselves; when its legs change, the page is read again, or says so while somebody has a message open.
