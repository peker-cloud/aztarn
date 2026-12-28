# Contract: Correlation Methods

In order of certainty. Only the first four are deterministic.

| Method | On by default | Needs | Cannot join |
|---|---|---|---|
| `header` | yes: `X-CID`, `Session-ID` | The same value in the INVITE of both legs, or the Call-ID of one in the header of the other | Equipment that drops or never adds it; a call made with the same value after the others ended |
| `replaces` | yes | An INVITE with `Replaces`, and the dialog that it names | Blind transfers |
| `platform` | with a configured platform | An Asterisk that publishes the Call-ID of its channels | Channels from before the connection |
| `external` | with a token that sends | A pair of Call-IDs, at most 24 h after the calls | Calls that Aztarn did not observe |
| `media_fingerprint` | yes | Media of both legs through one host, with the same codec and without encryption | Transcoding, SRTP, direct media, only silence |
| `similarity` | no | 60 % of the signals observed | Two calls that resemble each other equally |

## Rules for all

- A leg is compared while it is in progress and 5 minutes after its close (`external`: 24 h).
- Never two legs with the same Call-ID: that is one call.
- A probable link needs its threshold, and its margin over the next candidate. Otherwise none is made (`ambiguous`).
- A deterministic method never replaces the state that a person gave to a link.
- The text on screen is "Deterministic" or "Probable, 82 %", with the name of the method.

## What an agent does by itself

- For each new stream: the hashes of up to 20 different payloads, for at most 3 s.
- When one starts: the same for up to 64 streams in progress on the other side of its host, for 1 s, and it sends those with 4 equal payloads or more.
- `rtp.fingerprint_packets: 0` turns off both, and `rtp.in_progress.enabled: false` only the second.

## Golden cases

| Case | Expected |
|---|---|
| `legs-x-cid`, `legs-x-cid-call-id`, `legs-session-id` | `header`; in the second one only the outgoing leg has it, with the Call-ID of the incoming one |
| `legs-constant-header` | Its links withdrawn, none left; `shared_value` |
| `legs-second-carrier` | Three legs, `header` |
| `legs-attended-transfer` | `replaces`, transfer |
| `legs-blind-transfer` | Joined by media, marked as transfer |
| `legs-proxy-same-call-id` | One call, no link |
| `legs-b2bua`, `legs-b2bua-two-nodes` | `media_fingerprint` |
| `legs-b2bua-queue` | `media_fingerprint`, `in_progress` |
| `legs-b2bua-silence` | Linked once there is audio |
| `legs-b2bua-only-silence` | `silence` |
| `legs-b2bua-two-addresses` | Linked with the host defined |
| `legs-shared-recording` | No link; `ambiguous` |
| `legs-transcoding`, `legs-srtp` | `transcoded`, `encrypted` |
| `legs-conference` | One group of four |
| `legs-same-number` | Simultaneous calls to one number: only the right pairs |
