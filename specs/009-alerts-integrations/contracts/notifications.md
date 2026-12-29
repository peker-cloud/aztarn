# Contract: Notifications

No notification has numbers, Call-IDs or text of messages (FR-020). Texts are in the language of `alerts.language`.

## Webhook

`POST`, `Content-Type: application/json`, `User-Agent: Aztarn`.

| Header | Value |
|---|---|
| `Aztarn-Notification-Id` | The same in each attempt with the same content |
| `Aztarn-Timestamp` | Unix seconds of this attempt |
| `Aztarn-Signature` | `v1=` and HMAC-SHA256, in hexadecimal, of `timestamp + "." + body`. With two secrets, two values separated by a comma |

The receiver calculates it over the bytes as they arrived, compares in constant time, and refuses a time more than 5 minutes away.

```json
{"format": 1, "id": "5f0c…", "kind": "alerts", "installation": "https://aztarn.example.com",
 "alerts": [{
   "id": "0190…", "change": 1, "event": "started", "severity": "warning",
   "rule": {"id": "a1b2c3d4e5f60718", "name": "One-way media by trunk", "type": "metric", "note": null},
   "object": {"kind": "trunk", "name": "carrier-a", "tenant": null},
   "metric": "one_way", "value": 4.8, "unit": "%", "threshold": 3, "direction": "above",
   "calls": 125, "matching": 6, "basis": "ended", "window_s": 300,
   "started_at": "2026-01-05T10:05:00Z", "ended_at": null, "end_reason": null,
   "summary": "One-way media 4.8% (threshold 3%) on trunk carrier-a, 6 of 125 calls in 5 min",
   "url": "https://aztarn.example.com/search?…"}]}
```

- `calls`: in how many the value was measured. `matching`: how many the link shows. Both are absent for the state of Aztarn.
- `kind`: `alerts`, `test` or `running` (the periodic signal, with an empty list).
- `event`: `started`, `severity_changed`, `reminder`, `ended`. A destination that was silent gets the present state with `started` or `ended`.
- `end_reason`: those of the [states](../data-model.md#states).
- New fields can appear in format 1; a field never changes its meaning.
- 2xx is success. 408, 429 and 5xx are repeated; other answers and redirections are not.

## Alertmanager

| Label | Value |
|---|---|
| `alertname` | Name of the rule |
| `job` | `aztarn` |
| `rule`, `severity` | ID of the rule; severity |
| `trunk`, `node`, `tenant`, `destination_group` | Only those that the object has |
| `object` | Name of any other object, such as a storage or a provider |
| Those of `labels` in the configuration | Fixed ones, such as the team |

Annotations: `summary`, `description` (with the note and the value), `value`, `threshold`. `generatorURL` is the link. A test is `alertname="AztarnTest"`, and ends after one minute. The periodic signal is `alertname="AztarnRunning"`, `severity="none"`. When there is nothing to send, an empty list tells whether it answers.

## Zabbix

Keys, on the host of the configuration. `{#…}` come from the discovery. The template takes values only from the addresses of its macro `{$AZTARN.HOSTS}`, by default the server of Zabbix itself, as Zabbix 8.0 does.

| Key | Value |
|---|---|
| `aztarn.trunks`, `aztarn.nodes` | Discovery: `{#TRUNK}`, `{#TENANT}`; `{#NODE}` |
| `aztarn.trunk.attempts["{#TRUNK}"]`, `.in_progress`, `.asr`, `.ner`, `.one_way` | Last 5 minutes; a share only with calls |
| `aztarn.trunk.severity["{#TRUNK}"]` | 0 none, 1 info, 2 notice, 3 warning, 4 critical |
| `aztarn.trunk.alert["{#TRUNK}"]` | Text of the highest active alert, or empty |
| `aztarn.node.state["{#NODE}"]`, `.silent_s`, `.severity`, `.alert` | |
| `aztarn.severity`, `aztarn.alert`, `aztarn.alerts` | Highest severity, its text and the number of active alerts that have neither a trunk nor a node; and of all, in the last one |
| `aztarn.running` | 1 each minute, with or without `running_signal`. Trigger without data for 5 minutes, disabled in the template |
| `aztarn.test` | Text of the last test |

A silenced alert that was not sent before does not count for the severities; one that was sent counts until it ends. With a reserved destination, only the trunks and nodes of its tenants are sent.
