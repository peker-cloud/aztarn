# Research: Web UI

Decisions for [spec.md](./spec.md). Each has the decision, the reason and what was rejected. Numbers marked *measured* come from the development machine on 2026-12-24.

## R-01. One listener for API and UI (FR-001, FR-024)

- **Decision**: The UI answers on the address of the API (`api.listen`). Pages are outside `/api/v1`. The certificate, declared proxies, connection limit and rates of 004 apply without a second configuration. `ui.enabled: false` leaves the API; without the API there is no UI.
- **Rationale**: One address to protect, and the rule "no network without encryption" holds for both by construction.
- **Rejected**: A listener of its own (two certificates, two sets of rules, and requests between origins).

## R-02. Pages call the same functions as the API (FR-022, SC-010)

- **Decision**: What the handlers of 004 do between the access decision and the JSON (search with its record, open a call, list nodes, jobs and saved searches) is used by both. A page never calls the API over HTTP and never reaches storage directly.
- One table declares every page and action: method, path, permission, whether it needs the whole installation, whether a monitoring screen may use it, whether it counts as use, and its access records. The router, the navigation, the metrics and the access tests come from it. A row without a permission stops the start, as in 004.
- **Browser scripts use the public API** where it has what they need (detail of a call, live events), identified by the session (R-04). The UI adds data addresses only for the live panel and for one reading of raw SIP per visit (R-09).

## R-03. HTML is written by a small typed builder, not by the template package (FR-004)

- **Decision**: `internal/ui/html` has elements, attributes and text. Text and attribute values are always escaped; there is no function that takes markup. Addresses are a type of their own, made only from the page table and its parameters. There is no way to write a script, a style or an event attribute. Icons are embedded SVG files, written by us.
- **Reason, measured**: linking `html/template` adds 3,354,592 bytes to the binary (29.9 → 33.3 MB) and about 2 MiB of resident memory to **every** command, also the agent, although it never uses it: that package finds methods by name at run time, so the linker keeps the exported methods of the whole program. The agent already has 30 to 31 MiB against a budget of 30 (001 T110), 21 of them pages of the program file. A principle outweighs a convenience.
- **What replaces the guarantee of the package**: this builder has two contexts (text and quoted attribute) where a template language has many; a fuzz target writes hostile text, parses the result with `golang.org/x/net/html` (already a dependency of the module) and compares structure and text; the strict policy of R-05 stops a script even if an escape failed.
- **Rejected**: `html/template`, for its cost above. A generator such as templ (a build step and a dependency). Rendering in the browser from JSON (nothing without JavaScript, FR-002). If the agent becomes a separate binary (a decision that is open, before 011), the cost disappears for it and this can be looked at again.

## R-04. Sessions (FR-009, FR-023, FR-028)

- **Decision**: Signing in checks a token exactly as the API does and creates a session: public ID and 32 random bytes, sent in a cookie; the SHA-256 of the secret is kept in `sessions.json`. Every request looks up the session **and** the token behind it, so expiry, revocation and renewal need no second mechanism.
- **Cookie**: `HttpOnly`, `SameSite=Strict`, no `Domain`. With encryption it is `Secure` and named `__Host-aztarn`. A request that arrives through a declared proxy (`api.trusted_proxies`) is treated in the same way, because the browser speaks with the proxy. Without either, the listener accepts only this host (R-01), and the cookie is `aztarn-local` without `Secure`, because Safari does not send `Secure` cookies to a local address without encryption. This is the only exception to 008 FR-004.
- **Opening a link from a ticket or a chat**: with `Strict` the browser does not send the cookie on the first request, so a signed-in person would see the sign-in screen. A request without a session that says it comes from another site gets a page without data that loads the same address again; that second request is of the same site and carries the cookie. Only then the sign-in screen is shown. It never repeats more than once.
- **Signing in with a session open** in the same browser ends that session.
- **The files of a page and the license** are for anyone and do not look for a session, so they take from the rate of the address and not from that of the person.
- **Use**: a request counts as use unless the table says that it is passive (streams, progress of a job). In the API, live streams are passive, and so is a request that a script makes by itself, which it marks with the header `Aztarn-Passive: 1` (the detail of a call in progress, R-09). The mark can only shorten the session of who sends it. The last use is in memory and written every 5 minutes.
- **Monitoring screen**: a kind of session. The table marks what it may ask for: the panel, its stream, preferences of display, About and sign-out. Everything else is refused with AZ-1402, on the server.
- **Limits**: 1,000 sessions, 20 per identity. A new one over the limit of its identity ends the one of that identity that was used least recently.
- **Failed sign-ins** (FR-025) use the limit of failures of 004, per address. A session is looked at before that limit, so the failures of others behind the same address do not sign anybody out.
- **Backups** leave the file out: after a restore everybody signs in again.
- **Rejected**: A signed cookie without state on the server (it cannot be ended); keeping the token in the browser.

## R-05. Requests from other sites, and what a page may load (FR-004, FR-024)

- **Decision**: `http.CrossOriginProtection` of the standard library looks at every request that changes something and that is identified by a session, in the UI and in the API, and at `POST /sign-in`, which has no session yet: another site could otherwise sign a person in with a token of its own, and see later what they searched for. A request with a token in its header does not need it.
- **Policy of pages**: `default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'`. Also `nosniff`, `Referrer-Policy: same-origin` and `Cache-Control: no-store`. `no-referrer` is not used, because it turns the origin of a form into `null` and the check above would refuse older browsers.
- **No style attributes**: the length of a bar is an attribute of an SVG shape, which the policy does not concern.
- **Texts for scripts** are a script file per language with its fingerprint, not inline data.
- Browser tests fail on any violation that the browser reports.

## R-06. Renewing a token (FR-032, FR-033, SC-012)

- **Decision**: `aztarn collector api-token renew ID [--ttl D]` through the admin socket. The record keeps ID, name, permissions, nodes and creation; the hash, the expiry, `renewed_at`, `renewed_by` and `generation` change. The text of the token has the same ID and another secret.
- A session keeps the generation of the token it began with; another one ends it. Streams end through the existing `OnEnd` call, with the new reason `renewed`.
- **When it is refused**: a revoked token (AZ-1404), and one that is no longer listed, which is unknown (AZ-1350). The name can belong to another valid token meanwhile (AZ-1404 too, naming it). An expired one that becomes valid counts for the limit of 004 (AZ-1351).
- **What an expiry does now**: streams end and running deep searches are cancelled as before, but private saved searches and preferences stay while the token is listed (90 days). They are deleted when it is revoked or leaves the list.
- **Restore over an installation**: of a token that exists on both sides, the record with the higher generation stays, so an earlier secret does not come back. With the same generation it is the record of this server. A higher generation of the backup, which this server never saw, comes back expired like a token that it does not know. A revocation on either side is final.
- **A token that this server does not know** (every one on a new server) comes back expired at the moment of the restore: nobody can tell whether it was renewed or revoked after the backup. It stays listed for 90 days with its saved searches and preferences, and `renew` makes it work. `aztarn restore` names these tokens and the command. This changes 004 R-18, where they came back valid.
- **Audit**: `api_token.renew`, written before the change.

## R-07. Live panel: one board per filter (FR-003, FR-010, FR-030, SC-002, SC-009)

- **Decision**: A *board* exists for each distinct filter and data scope that somebody looks at. It has one subscription to the hub of 002 and keeps the rows that match, newest first. Every 250 ms, if something changed, it prepares what each page size shows, and every panel of the board gets the same bytes. Without panels it ends.
- **Changed from the draft plan**, which computed it once per second: a live event reaches a subscriber at 1.39 s at p95 (004 R-22), and up to one second more would exceed the 2 s of SC-002. A call still changes at most once per second, because the events already come so.
- **What is sent**: the rows of the page that changed, the order when it changed, and the counters. Values, not markup: language and time zone are applied in the browser, so that panels in both languages share a board.
- **Rows do not move** under the pointer or focus (User Story 4, scenario 3): the browser holds back order changes while the list is in use and says how many calls are new.
- **RTP by direction**: the live row gets the totals of each direction. Today events carry only the sum, and a call whose media stopped sends no more events, so a new subscriber would not know them. Each row of a call has the totals of its moment; a row never changes, so nobody waits for a lock to read them. The rule is that of a stored call: of the node that saw most, never the sum of nodes. `closer` and the live row use one function.
- **Bars**: the two totals are drawn against the larger one of the call. While the caller side of a flow is not known, its direction has a dash, as every value that was not observed.
- **Limits**: a panel is a stream of 004 (`api.max_streams`, 4 per identity). A hidden tab closes its stream after 10 s and opens it again when it is seen. Over the limit, the panel shows its state of that moment and says why it does not move.
- **Under pressure** (the same signals that pause a deep search: the write queue above its threshold, or drops) boards prepare an update every 5 s instead of every 250 ms, and the counts are not read again. The page says so. The normal pace returns after 10 s without pressure. The 2 s of SC-002 do not apply meanwhile.
- **Calls of each node** are counted by the board of the scope without a filter, from the live rows: a call counts for each node that observed it.

## R-08. Calls today and per minute (FR-010, FR-026)

- **Decision**: From the counts per minute of 003, read with `search.Counts`. They count a call when it has ended, in the minute in which it began. The panel adds the calls in progress by the minute in which they began, as a series of its own; without it the last minutes would look as if traffic fell.
- *Today* begins at midnight in the time zone of the person. The sums are shared by scope and zone: the hours that are over are kept in memory, and only the last two hours are read again, once per minute. A correction for an older minute shows after at most 15 minutes.
- *Changed while implementing*: a minute is stored some 70 s after it is over, so the calls that ended in the last two minutes would be in no series. The counts add them from the memory of the collector (`aggregate.Pending`). *Today* also has the calls in progress that began today.
- The filter of the panel does not apply to these numbers, and the screen says so: the counts have no numbers or parties.
- The same hour of last week is missing when that day is not stored; it is then absent from the chart, not zero (FR-029).
- While the storage does not answer, the numbers that come from it are absent with the reason, and the list, the calls in progress and the nodes go on.

## R-09. Call detail and the ladder (FR-011, FR-020, SC-003)

- **Decision**: The server writes the summary, the media table and the first 200 messages as a list, which is all there is without JavaScript. The script asks for `GET /api/v1/calls/{uuid}?raw=false` and replaces the list by the ladder.
- **Ladder**: rows of a fixed height; only those on screen, and some around, exist as elements. 5,000 rows make a page of 140,000 px, which every browser accepts. Lanes and arrows are SVG. It is a grid with position and size for assistive technology, and one row at a time has the focus. The policy of R-05 allows no style written by a script, so the rows that are not elements are replaced by an empty drawing, whose height is an attribute. A message is followed by who captured it, when, and what it is, not by its position, which a late message changes.
- **Lanes**: one per address that sent or received, grouped under the node that observed it; "a lane per node" of the spec is the group. An address that several nodes saw appears once, under the first.
- **Raw SIP**: the first selection asks the UI for the raw text of the whole call, with an identifier of the visit. The server remembers the visits that it recorded (10,000, one hour), so later messages of a call in progress do not leave another record. A visit belongs to one session and one call. The page brings its identifier, 16 random bytes; the server accepts any of that form, because another one only leaves one more record.
- **Call in progress**: the script follows it with the live events of 004 and asks again for the detail without raw text, at most every 2 s, when messages are added. These requests are passive (R-04). The summary, the notices and the media table come from `GET /calls/{uuid}/state` as texts, written by the code that writes the page, so that the rules for units, languages and absent values exist once.
- **A link to a message** (`m`) brings it into sight and does not read its raw text: opening a call never leaves a reading.
- **Without JavaScript**, the raw text of one message is a page of its own, which is a reading each time.

## R-10. Search screen (FR-012, FR-018, FR-026)

- **Decision**: The address of a results page always has an absolute range. A search with "last hour" is answered with a redirection to the address with `from` and `to`, before anything is read or recorded. So the address can be copied, reloaded and shared, and shows the same period. "Search again until now" and "copy as a relative link" are actions.
- **Tokens**: `internal/query` gives the parts of a text with their positions; the server draws the tokens. While somebody types there are only suggestions of field names and closed values, from the field catalog, in the browser. No request is made.
- **Assisted filter**: its field, comparison and value are part of the same form, and the server adds the condition to the text before the redirection. So it works without JavaScript.
- **Relative ranges** are in whole seconds. "Until now" keeps the length of the period and moves its end.
- **Counts of a long range** are those of every call that the person may see, because they are not kept by condition; the screen says so. The step is the shortest one of the API with at most 200 bars, or a day.
- **Only a number or a Call-ID**: a text without a field name that has digits only becomes `number:`, and one with `@` becomes `callid:`. Separators such as `+`, spaces and dashes are accepted in a number of up to 18 digits. The screen shows the query that resulted. Any other text without a field offers the queries that it could mean and a deep search.
- **Saved searches**: the sidebar has the names, those of the person first, up to 20; the empty search has them all with their query, range and owner. It does not look there whether each one can be run, because every page would pay for it. The form saves what is on the screen: relative when the search ended now, or fixed.
- **Matches of a deep search that runs**: the page asks for its progress every 2 s while somebody sees it, which is not use of the session. Matches come with it until the page has 100, with the cursor that the page got when it left its record; the rest is on the next page. The text around a match is written in one line, with ↵ for each end of line.
- **Back to the list**: pages are not stored by the browser, so the list is read again: the first page leaves a new record, the following ones have their cursor in the address. The browser restores the position. The row is kept in the state of that entry of the history, without captured data: only the internal ID of the call. The session storage of the tab would need the address, with its numbers, as a key.
- **Addresses contain numbers**: this is what makes links work. They stay in the history of the browser and in the log of a proxy; the guide says so, with how to turn that log off.

## R-11. Comparing two calls (FR-027)

- **Decision**: `internal/calldiff` receives two details and returns aligned rows. Messages are aligned by the longest common sequence over (request or answer, method, direction, class, sent again or not), then header by header, and SDP line by line. Of two alignments with as many pairs, the one with more equal statuses is taken: a 180 goes beside a 180, not beside a 100. A direction is that of the path on which the first request went.
- **Of each call**, and hidden unless asked for: tags, branches, Call-ID, the numbers of `CSeq`, `RSeq` and `RAck`, `Date`, `Timestamp`, `Session-ID`, the nonce, response and count of a digest, and `Content-Length`, which follows from the body; in SDP, the ID and version of the session, the ports of the media, ICE credentials and candidates, SSRC and the keys of SRTP. Port 0 refuses the media, and is a difference. So is a header that only one of the messages has.
- The order of different headers, their case and their compact names are not differences. Messages are read without the SIP parser, which refuses what is not valid: it can be what somebody looks for.
- **Times**: each message has its time since the start of its call. It is shown and not marked, because it is never the same twice; the times to ringing and answer and the duration are compared in the summary.
- **Selection**: a checkbox in each row of the search, which works without JavaScript. A person cannot choose a third one.
- It runs on the server, reads raw SIP and leaves one record for each call. Without that permission it compares times, codecs, states and addresses.
- At most 500 messages of each call are compared; the screen says when there are more.

## R-12. Nodes, HEP sources and state of the system (FR-014, FR-016)

- **Decision**: Enrolling and revoking use the functions of 004, and leave the audit record of 004 with the token as author. The form of a HEP source changes nothing on the server: it writes the heplify command and, with a key, the lines for the configuration. A key is generated in the browser and never sent.
- **heplify**: the options are those of the usage of heplify 2.1.2 (`-i`, `-m`, `-hs`, `-hi`, `-hp`, `-nt`, `-skipverify`). Every word is quoted for the shell. When the transport has no listener yet, the lines include it, and the page says that it needs a restart. Over TLS heplify checks the certificate, so the page says what the source must trust.
- **The token once**: the page with it is not kept (`no-store`), and a script empties it when the person leaves, because browsers keep whole pages for "back".
- **Notices** (storage paused, certificate, drops) come from the events and the state that 004 already gives, only to those who have `settings.manage` without a limit to nodes. They read what the collector has in memory: `StorageView` asks the database, which is too much for every page.

## R-13. Languages, numbers and times (FR-005, FR-028, SC-004)

- **Decision**: Keys `ui.*` in the catalogs of `internal/i18n`. The server formats with small functions for `en` and `es`; the browser has the same rules in one module. One table of examples tests both, in Go and in the browser. `Intl` is used in the browser only for time zones, because its Spanish does not group four digits and its results change between browsers.
- Keys used by scripts have the prefix `ui.js.`; only those go into the script file of each language.
- **No text outside the catalogs**: the text function of the builder takes a key or a value marked as data. A test walks the source and refuses a constant text given as data.
- **Time zone**: that of the browser, sent by the sign-in page, unless the person chooses one. Without JavaScript, UTC. It is always written next to the time.
- **Preferences** are in `preferences.json` by identity, at most 1,000, and in backups. Before signing in, language and theme are in a cookie without identity.
- **Order**: what the person chose; then the cookie, when they chose nothing; then what the browser says. "That of the browser" is no choice, so it follows each browser.
- **Time zones**: only names that the browser knows too. Names of files of the system, such as `right/UTC`, are refused, because the scripts would stop with them.

## R-14. Look and accessibility (FR-006 to FR-008, SC-005)

- **Decision**: One style sheet with the tokens of `docs/design/ui-reference.md` as variables, for both themes. No framework.
- A test computes the contrast of every pair of text and background tokens. *Computed while planning*: five uses in the reference were under 4.5:1 (tertiary text and links on filled backgrounds, the warning text, the top of the primary button, links in the dark theme; between 3.4 and 4.49). The reference has new values for them. The dark theme has no tokens for `--fill-subtle`, borders or severities; they are defined with the first screen and added to the reference.
- axe-core (MPL-2.0) runs in the browser tests on every screen, language and theme. It is a pinned file under `internal/testkit/browser/vendor/`, with its license, used only by tests (Principle VII, D16).
- What axe cannot see is tested apart: a pass of stories 1 to 4 with the keyboard only, the focus after each action, and announcements of live changes, which are limited to one every 10 s.

## R-15. Assets (FR-001, FR-019)

- **Decision**: Embedded files; the name served contains the start of their SHA-256, with one year of cache. They are compressed once, when first asked for. Modules import each other by fixed names, so the server rewrites the names in the import map, which is a file of its own with a fingerprint.
- **Import maps** must be inline for browsers today, which the policy refuses. Therefore modules are served under a directory with the fingerprint of all of them (`/assets/<hash>/panel.js`) and import by relative name. There is no import map.
- An open page of an earlier version asks for a directory that no longer exists: it gets 404, and the live stream says the version, so the page asks to be reloaded.
- Budget: 300 KB for HTML, CSS and scripts, compressed; a test adds them up per page, and the benchmark `ui-open` measures what a browser receives.

## R-16. Tests and what this machine can prove

- **Browser tests** use `chromedp` (MIT) with the installed Chromium, as 012 R-06 decided, in the suites `e2e` and `security`. The module enters `go.mod` for tests; a test checks that the binary does not contain it.
- **Budgets**: profile `ui-panels` (20 panels with 5 different filters at 5,000 simultaneous calls, SC-009), `ui-open` (page weight, time to the first data, a call with 5,000 messages) and `collector-idle` with the UI (SC-011).
- **Snapshots** of key screens are compared with a tolerance and are specific to one platform; the reference ones are made with the Chromium of the Linux machine that runs the suites, in English with the light theme and in Spanish with the dark one. A file beside them names the place: the system, the version of the browser and the width of its letters. Anywhere else the screens are drawn and not compared, and the test says so. A pixel differs when one of its colors is more than 32 of 255 away, and a screen when 0.5 % of its pixels do; two runs differ by 0.01 % at most. They warn of a change that somebody has to look at.
- **Firefox** is checked by hand with the quickstart. **Safari is not available** on the development machine and stays open. So do the reference laptop (SC-001, SC-003) and a person who has never used Aztarn (SC-007).

## R-17. Dependencies and size

- **Decision**: No new module in the product. For tests: `chromedp` with its own dependencies (MIT, BSD) and axe-core (MPL-2.0).
- The agent must not import `internal/ui`; the test of 004 on its import graph covers it. The size of the binary and the resident memory of agent and idle collector are measured before and after.
- **Measured** (Linux, stripped; six runs of each, interleaved, on the development machine): the binary went from 29,946,016 to 31,985,824 bytes (+6.8 %). The agent stays the same: 30.8–31.3 MiB at 100 calls, against 31.0–31.6 before. The idle collector went down from 23.1–23.5 to 21.2–21.5 MiB, with the UI on.
- The first measurement had the agent 0.7 MiB larger. It is one binary, so an agent paid at its start for what only the collector uses. Three rules follow, for later features as well: a text of the help is looked up only when the help is shown, a catalog is parsed only for the language that somebody asks for, and expressions, dictionaries and tables that an agent does not use are made at their first use (`sync.OnceValue`). What the packages allocate at the start went from 685 KB before the UI, and 809 KB with it, to 383 KB.

## R-18. About, source code and what is not shown (FR-013, FR-015, FR-017, FR-017a, FR-021)

- **Decision**: Version, commit and date come from what Go records in the binary (`vcs.revision`, `vcs.time`). The date is that of the commit and not of the build, so that two builds of the same source stay equal; the dialog says "source of" next to it. A build without that information says that it is not known. The spec and the design reference say the same.
- The address of the source code is the same in the interface, in `GET /version` and in `aztarn version`: the one of `server.source_url` when somebody set it; otherwise the release or the commit of the build in the repository of the project, and the repository when neither is known. `aztarn version` reads the configuration of the host for it, or the file of `--config`. The text of the license is embedded and served by the collector, so it opens without Internet access.
- **Screens of later features** have no row in the page table, and therefore no address and no place in the navigation. A test compares the navigation with the table. Fields that are not measured are left out of the assisted filters; typed by hand, the search says that they are not measured (004 FR-016).
