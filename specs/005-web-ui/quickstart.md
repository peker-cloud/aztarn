# Quickstart: Validate the Web UI

Every section states what must be true afterwards. Contracts: [contracts/](./contracts/). Run on Linux from the repository root, with Chromium installed or `AZTARN_CHROME` set.

## 1. Without a browser

```bash
make test SUITES=unit RUN='HTML|Session|Renew|Page|Board|Diff|Contrast|Format|Preferences'
make fuzz FUZZ=HTML
```

Expected: text from outside never becomes markup; every page declares its permission; sessions end by each of their reasons; contrast holds in both themes; numbers and times are equal in Go and in the table that the browser test uses.

## 2. In the browser

```bash
STRICT=1 make test SUITES=e2e,security
```

Expected: each user story passes in both languages and themes; no violation of the content policy; no script from the corpus runs (SC-006); axe reports nothing (SC-005); every page and action answers as declared without identity, without permission, outside its nodes and from another site (SC-008).

## 3. By hand

Start a standalone collector and replay calls as in [004, section 3](../004-search-api/quickstart.md#3-a-search-by-hand-user-stories-1-to-3). Create the token of a person:

```bash
sudo aztarn collector api-token create --name maria-laptop --permission calls.view --permission calls.view_raw --permission deep_search --permission nodes.manage --permission settings.manage
```

Open `http://127.0.0.1:9063/`. From another computer, `ssh -L 9063:127.0.0.1:9063 server` until the API is open to the network with a certificate.

| Do | Must be true |
|---|---|
| Sign in with a wrong token, then with the right one | One message without details; then the live panel |
| Replay a call with media in one direction | One bar grows and the other stays empty, within 2 s |
| Type only the number of the call in the search | The call is found; the address has an absolute range |
| Open the call, look, and leave; open it again and select two messages | `access.jsonl` has exactly one `call.read_raw` |
| Send the address to a person who is signed in, through a chat | It opens without signing in again |
| Unplug the network for 10 s with the panel open. On one machine, `kill -STOP` the collector and then `kill -CONT` | Values are marked as not current after 5 s, then go on |
| Hide the tab for a minute | `collector_ui_panels` goes down, and up when the tab is shown |

## 4. Renewing and revoking (SC-012)

```bash
sudo aztarn collector api-token renew ID
```

Expected: the open screen goes to sign-in within 5 s; the previous token is refused; with the new one, saved searches and preferences are there. After `revoke`, `renew` is refused with AZ-1404. A backup restored on a new server lists the tokens as expired, and each one works after its `renew`.

## 5. Monitoring screen

Sign in with "monitoring screen". Expected: only the live panel; `/search` and any address of `/api/v1` except `/version` are refused with AZ-1402; it stays open past `ui.session_idle` (set it to 5m).

## 6. Budgets

```bash
make bench-system BENCH_PROFILE=ui-open
unshare -rn make bench-system BENCH_PROFILE=ui-panels
unshare -rn make bench-system BENCH_PROFILE=collector-idle
```

Expected: SC-001, SC-003, SC-009, SC-011 and FR-019 within their limits, or stated as open on this hardware (R-16).

## 7. Other browsers

Section 3 in Firefox and in Safari, by hand.
