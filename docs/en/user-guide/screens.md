---
title: Screens
section: 6
status: complete
---

# Screens

The web interface shows what the collector knows, to whoever has a token. This page explains the frame that every screen shares, and the search. A screen is only listed when it exists in your version and your token may open it.

## Sign in

Open the address of the collector, for example `https://aztarn.example.com`, and type an API token. The administrator [creates it](../administration/sso-and-tokens.md). The browser does not keep the token: it gets a session with the permissions, the nodes and the expiry of the token.

- A session ends when you sign out, when nobody uses it for 12 hours, after 7 days, or when the token expires or is revoked. The administrator can change both times.
- After it ends, the next page asks for the token and then takes you where you were.
- When your token expires in 14 days or less, every screen says so, with the ID that the administrator needs to renew it.
- **Monitoring screen** is for a screen on a wall. Its session opens the live panel only, whatever the token may do.

The interface follows the language, the time zone and the light or dark theme of your browser. The language is English or Spanish.

## The frame

- On the left are the screens that you may open, the name of your token, and how to sign out. On a narrow window they are at the top.
- **Source code** leads to the source code of the version that is running.
- An error has a code such as `AZ-1305`, what it means and what to check. The number of the request finds it in the log of the collector.
- A dash (–) is a value that was not observed or not measured. It is never a zero.

| Key | What it does |
|---|---|
| `/` | Goes to the search field |
| `g` then `s` | Opens the search |
| `j`, `k` or the arrows | The next and the previous row of a list |
| `Home`, `End` | The first and the last row |

## Search

A number or a Call-ID is enough: type it, choose the period and press Enter. The screen writes the condition for you, so you see what was searched. For anything else there are the [search language](search.md) and **Add a filter**, which makes a condition from a field, a comparison and a value.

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

The newest calls come first, 50 on a page. The title says how many there are only when that is known; otherwise it says that there are more.

- **A search that reaches its time limit** shows what it found, from when on it is complete, and a link to continue.
- **A period over the maximum** (`search.max_range`, 7 days) is not searched. You get a chart and a table of how many calls there were in it. They count every call that you may see, without your conditions. Open a day or an hour to search in it. A whole number or a whole Call-ID can be searched over any period.
- **A field that this version does not measure**, such as `mos`, is named. An empty list then says nothing about the calls.
- **Outcome** is *Answered* or the final code. The error codes of SIP, from 400 to 699, are in red.
- **Notes** marks calls whose start was not observed, those of which only the summary is stored, and those brought back from the archive.

When you leave the list and go back, the period, the conditions and the row are as you left them. The list is read again, which leaves another access record.

### Share a search

The address of a page with results always has its period as two fixed times, also when you chose the last hour. Whoever opens it sees the same period, with the calls that their own token may see.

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
