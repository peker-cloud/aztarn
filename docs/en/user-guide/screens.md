---
title: Screens
section: 6
status: complete
---

# Screens

The web interface shows what the collector knows, to whoever has an account. This page explains the frame that every screen shares, your preferences, the live panel and the search. The [deep search](deep-search.md#with-the-screen) and [saved searches](search.md#save-a-search) are in their own guides. A screen is only listed when it exists in your version and you may open it.

## Sign in

Open the address of the collector, for example `https://aztarn.example.com`, and sign in with the name and password that the administrator gave you. The first time you choose your own password and, if your role requires it, a second factor. Where the organization has [its own accounts](../administration/sso-and-tokens.md#single-sign-on), there is a button for them, or a field to choose whose account it is.

![The sign-in page with name and password](../images/sign-in.png)

- A session ends when you sign out, when nobody uses it for 12 hours, or after 7 days. The administrator can change both times. It also ends when your account is disabled, and in your other browsers when you change your password.
- After it ends, the next page asks you to sign in and then takes you where you were.
- **My account** has your password, your second factor, your open sessions and your [tokens](../administration/sso-and-tokens.md) for scripts.
- **Use a token** is for a screen on a wall. Its session opens the live panel only, whatever the token may do. When the token expires in 14 days or less, the screen says so, with the ID that the administrator needs to renew it.

The interface follows the language, the time zone and the light or dark theme of your browser. The language is English or Spanish; a browser in any other language gets English. Below the form you can choose another language or theme for this browser. After you sign in, your [preferences](#preferences) come first.

## The frame

- On the left are the screens that you may open, your name, and how to sign out. On a narrow window they are at the top.
- **Preferences** and **Keyboard shortcuts** are below your name.
- **About** shows the version, the commit it was built from and the date of its source, the license, and where the source code is. `aztarn version` prints the same on the server.
- **Source code** leads to the source code of the version that is running.
- An error has a code such as `AZ-1305`, what it means and what to check. The number of the request finds it in the log of the collector.
- A dash (–) is a value that was not observed or not measured. It is never a zero.

### Keyboard shortcuts

Press `?`, or select **Keyboard shortcuts**, to see the keys that you can use. Everything that a key does has a button or a link as well.

| Key | What it does |
|---|---|
| `/` | Goes to the search field |
| `g` then `l` | Opens the live panel |
| `g` then `s` | Opens the search |
| `g` then `f` | Opens the findings |
| `g` then `q` | Opens the quality |
| `g` then `d` | Opens the deep search |
| `g` then `n` | Opens the nodes |
| `g` then `t` | Opens the trunks |
| `g` then `r` | Opens the rules |
| `j`, `k` or the arrows down and up | The next and the previous row of a list, or message of a call |
| `Home`, `End` | The first and the last row |
| `Enter` | Opens the row |
| Arrows right and left | Unfold and fold a message that several nodes saw |
| `r` | Shows or hides the raw SIP |
| `Esc` | Closes the raw SIP, or goes back to the list |
| `?` | Shows the help |

No key does this while you write in a field.

## Preferences

What you choose is kept with your account: it is the same in every browser. When the account is deleted, it is deleted too. Nobody else sees a change.

![The preferences of a person](../images/preferences.png)

| Preference | Values | Without a choice |
|---|---|---|
| Language | English or Spanish | That of the browser |
| Theme | Light or dark | That of the operating system |
| Time zone | A name such as `America/Buenos_Aires` or `UTC` | That of the browser when you signed in |
| Rows on a page | 25, 50, 100 or 200, in the live panel and the search | 50 |
| Keyboard shortcuts | On or off | On |

- The language changes the texts and how dates and numbers are written. SIP methods, codes and headers are always as they were captured.
- Every time that a screen shows has its time zone. Two people in different zones who open the same link see the same period, each in their own time.
- With the shortcuts off, letters and signs do nothing. The arrows, `Enter`, `Home` and `End` still work in a list.

## Live

The first screen: what happens now. It changes by itself, without loading the page again.

![The live panel with calls in progress and the calls per minute](../images/live.png)

- **Calls in progress** and **Calls today** count every call that you may see. Today begins at midnight in your time zone, and includes the calls that are still in progress.
- **NER, ASR and one-way media** are those of the last hour, and **Quality by trunk** has the same for each trunk, with its calls in progress and the last 12 hours. Without trunks it is by node. [Quality over time](quality.md) explains the values and marks.
- **Calls per minute, last hour** puts each call in the minute in which it began, by how it ended. The dashed line is the same hour one week before. When that day is not stored, the screen says so and there is no line. Select a step to search its calls, or open **Table** for the numbers, which are links too. These counts are read once per minute.
- **The list** has the newest calls in progress, 50 unless your preferences say another number. The bars are the RTP packets from each side, drawn against the larger one of the call: an almost empty bar beside a full one is media in one direction. A dash means that no media of that side was observed.
- **Findings so far**, in the list, is the finding with the highest severity of a call that has not ended: one-way media or no media, about ten seconds after it begins. It says when it ended if the media came back. The other rules are evaluated when the call ends.
- **3 legs** beside a call is the mark of a [whole call](correlation.md): it appears by itself when the legs are linked, and leads to all of them. A call has the mark in the search as well.
- **Nodes**, in the sidebar, have their connection, their calls in progress, and how far their clock is from that of the collector.

The filter is for the list only. It takes the [search language](search.md) with the fields that a call in progress has, for example `state:confirmed`, `node:edge-1` or `finding:media.one-way`. The address of the page has the filter, so you can keep it as a bookmark.

**The rows keep their place** while the pointer moves over them or one has the focus. Calls that end meanwhile say *Ended*, and a button shows how many are new. The list continues when you leave it, or one minute after the pointer stops.

**When the values are not current** the page says since when, and connects again by itself. That is so after 5 seconds without connection. A person can have four live streams open at the same time, and a panel is one: another tab shows the state when it was loaded, with the code of the reason. A tab that nobody sees stops after 10 seconds, and continues when you go back to it.

When the collector needs its time to receive and store calls, the panel changes every 5 seconds and says so.

### A screen on a wall

Choose **Use a token** and **Monitoring screen**, with a token of its own that only has the permission to view calls. The panel then stays open although nobody uses it, until the token expires or is revoked. Everything else asks to sign in. Add a filter to the address to show one node only, or limit the token to it.

## Search

A number or a Call-ID is enough: type it, choose the period and press Enter. The screen writes the condition for you, so you see what was searched. For anything else there are the [search language](search.md) and **Add a filter**, which makes a condition from a field, a comparison and a value.

![Search results with a condition and a period](../images/search.png)

Each condition becomes a token inside the field. To change one, select it; the cross removes it. With the keyboard:

| Key | What it does |
|---|---|
| Space, after a condition | Makes it a token |
| Arrow down, then Enter | Takes a suggested field or value |
| Arrow left | Goes to the tokens |
| Enter, on a token | Changes it |
| Delete, on a token | Removes it |

Nothing is searched while you type. When the text has a mistake, it stays as you typed it, with the mistake marked and, when there is one, what you could have meant.

### Results

The newest calls come first, 50 on a page unless your preferences say another number. The title says how many there are only when that is known; otherwise it says that there are more.

- **A search that reaches its time limit** shows what it found, from when on it is complete, and a link to continue.
- **A period over the maximum** (`search.max_range`, 7 days) is not searched. You get a chart and a table of how many calls there were in it. They count every call that you may see, without your conditions. Open a day or an hour to search in it. A whole number or a whole Call-ID can be searched over any period.
- **A field that this version does not measure**, such as `mos`, is named. An empty list then says nothing about the calls.
- **Outcome** is *Answered* or the final code. The error codes of SIP, from 400 to 699, are in red.
- **Notes** marks calls whose start was not observed, those of which only the summary is stored, and those brought back from the archive.

When you leave the list and go back, the period, the conditions and the row are as you left them. The list is read again, which leaves another access record.

To put two calls of the list side by side, mark their boxes and select **Compare**: see [Compare two calls](call-detail.md#compare-two-calls).

### Share a search

The address of a page with results always has its period as two fixed times, also when you chose the last hour. Whoever opens it sees the same period, with the calls that they may see.

- **Copy link** copies that address.
- **Copy link until now** copies one that counts back from the moment when somebody opens it.
- **Search again until now** opens it.

### What an address contains

The conditions are in the address: this is what makes a link work. So **an address can contain telephone numbers**. It stays in the history of the browser, and a reverse proxy in front of the collector writes it to its log. The collector itself does not write addresses to its log; its [access record](../security/audit-log.md) has each search, with who made it.

To keep numbers out of the log of the proxy, turn that log off for Aztarn. In nginx:

```nginx
access_log off;
```

The page never sends its address to other sites. What a browser keeps for the way back to a list is the internal ID of a call, never a number.

Without JavaScript the search works in the same way, except for the suggestions, the changes of single tokens and the buttons that copy.
