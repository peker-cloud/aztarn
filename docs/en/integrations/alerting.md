---
title: Alertmanager, Zabbix and webhooks
section: 10
status: complete
---

# Alertmanager, Zabbix and webhooks

[Alerts](../administration/alerts.md) can go to three kinds of destination. Their addresses and secrets are in `collector.yaml`, under `alerts.destinations`, at most 16 of them. After each change:

```bash
sudo aztarn collector --check-config
sudo systemctl reload aztarn-collector
sudo aztarn collector alerts test NAME
```

A notification has no numbers of callers, Call-IDs or text of messages. It has a link, which begins with `alerts.public_url`, and whoever opens it signs in to see the calls. The texts are in `alerts.language` (`en` or `es`).

A secret is a file that only the service can read, or an environment variable. It is never written in the configuration:

```bash
openssl rand -hex 32 | sudo install -m 0640 -o root -g aztarn /dev/stdin /etc/aztarn/webhook.secret
```

## Alertmanager

```yaml
alerts:
  public_url: https://aztarn.example.com
  destinations:
    - name: noc
      kind: alertmanager
      urls:
        - https://alerts-1.example.com:9093
        - https://alerts-2.example.com:9093
      labels: {team: voice}
      user: aztarn
      password_file: /etc/aztarn/alertmanager.password
      ca_file: /etc/aztarn/alertmanager-ca.pem
```

Give every address of a cluster: each one gets all the alerts, and Alertmanager removes what is repeated. `user` with a password, or `token_file`, and `ca_file` are only for an Alertmanager that needs them.

| Label | Value |
|---|---|
| `alertname` | Name of the rule |
| `job` | `aztarn` |
| `rule`, `severity` | ID of the rule; `info`, `notice`, `warning` or `critical` |
| `trunk`, `node`, `tenant`, `destination_group`, `object` | What it is about: only the ones that it has |
| Those of `labels` | Yours |

The value and the threshold are annotations, together with `summary` and `description`.

A route that sends the critical ones to whoever is on call and the rest to a channel, with one message for each rule:

```yaml
route:
  receiver: channel
  routes:
    - matchers: [job="aztarn"]
      group_by: [alertname]
      group_wait: 30s
      group_interval: 5m
      repeat_interval: 4h
      receiver: channel
      routes:
        - matchers: [severity="critical"]
          receiver: on-call
receivers:
  - name: channel
  - name: on-call
```

- Aztarn refreshes each active alert every minute. If the collector stops, Alertmanager ends them by itself after about 4 minutes: see [Know when Aztarn stops](../administration/alerts.md#know-when-aztarn-stops).
- When the severity changes, one alert ends and another begins, because the severity is a label.
- A silence of Aztarn keeps a new alert from being sent. Silences of Alertmanager work too; Aztarn does not know them.

## Zabbix

Aztarn sends values to the trapper port of a Zabbix server or proxy. The template works with Zabbix 6.0 and newer; it was tried with 6.0 and 8.0.

1. Get the template, from **Alerts**, **Destinations**, or with a command on any host that has the binary:

   ```bash
   aztarn collector integration-file zabbix-template.yaml > zabbix-template.yaml
   ```

2. In Zabbix, import the file in **Data collection**, **Templates** (**Configuration**, **Templates** in 6.0).
3. Create a host named `Aztarn` with that template. It needs no interface.
4. In the macros of the host, set `{$AZTARN.HOSTS}` to the address from which the collector connects, for example `192.0.2.20`. The default is the Zabbix server itself. Zabbix takes values only from these addresses.
5. Configure the destination and reload the collector:

   ```yaml
   alerts:
     destinations:
       - name: monitoring
         kind: zabbix
         address: 192.0.2.10:10051
         host: Aztarn
   ```

6. Run `sudo aztarn collector alerts test monitoring`. The item **Last test** of the host gets the text.

The trunks and nodes appear by themselves. A trunk that Zabbix has just discovered can take a minute or two until its items take values: Zabbix refuses them until its server has read the new items, and Aztarn sends them again.

| Item | Value |
|---|---|
| `aztarn.trunk.attempts[…]`, `.in_progress`, `.asr`, `.ner`, `.one_way` | The last 5 minutes of each trunk. The percentages only when there were calls |
| `aztarn.trunk.severity[…]`, `aztarn.trunk.alert[…]` | Its highest active alert: 0 none, 1 info, 2 notice, 3 warning, 4 critical, and the text |
| `aztarn.node.state[…]`, `.silent_s`, `.severity`, `.alert` | The same of each node |
| `aztarn.severity`, `aztarn.alert` | The highest alert about neither a trunk nor a node |
| `aztarn.alerts` | Active alerts in all |
| `aztarn.running` | 1, each minute |

The triggers follow the severities, so the thresholds are those of the rules of Aztarn and are changed in one place. The trigger for a collector that stops is disabled at first. Enable it on one host.

### Encryption with certificates

```yaml
      tls:
        ca_file: /etc/aztarn/zabbix-ca.pem
        cert_file: /etc/aztarn/zabbix-client.pem
        key_file: /etc/aztarn/zabbix-client.key
```

In the host of Zabbix, open **Encryption** and allow **Certificate** for connections from the host. Pre-shared keys are not supported. Without `tls` the values cross the network in clear: the names of trunks and nodes, and the measurements.

### Zabbix reads instead

When nothing may connect to Zabbix, let it ask the [API](api-guide.md). Create a token with `calls.view`, an **HTTP agent** item with the URL `https://aztarn.example.com/api/v1/alerts/active` and the header `Authorization: Bearer {$AZTARN.TOKEN}`, and dependent items with JSONPath:

| Value | JSONPath |
|---|---|
| Highest severity, or null | `$.highest_severity` |
| Active alerts | `$.alerts.length()` |
| Texts | `$.alerts[*].summary` |

Make `{$AZTARN.TOKEN}` a secret macro.

## Webhook

```yaml
alerts:
  destinations:
    - name: chat
      kind: webhook
      url: https://hooks.example.com/aztarn
      secret_file: /etc/aztarn/webhook.secret
```

Aztarn sends a `POST` with JSON. Alerts that begin together go in one request, up to 100.

```json
{"format": 1, "id": "5f0c2b7e", "kind": "alerts", "installation": "https://aztarn.example.com",
 "alerts": [{
   "id": "0190a1b2", "change": 1, "event": "started", "severity": "warning",
   "rule": {"id": "a1b2c3d4e5f60718", "name": "One-way media by trunk", "type": "metric", "note": null},
   "object": {"kind": "trunk", "name": "carrier-a", "tenant": null},
   "metric": "one_way", "value": 4.8, "unit": "%", "threshold": 3, "direction": "above",
   "calls": 125, "matching": 6, "basis": "ended", "window_s": 300,
   "started_at": "2026-01-05T10:05:00Z", "ended_at": null, "end_reason": null,
   "summary": "One-way media 4.8% (threshold 3%) on trunk carrier-a, 6 of 125 calls in 5 min",
   "url": "https://aztarn.example.com/search?q=media%3Aone_way"}]}
```

- `kind` is `alerts`, `test`, or `running` with an empty list: the signal of `running_signal`.
- `event` is `started`, `severity_changed`, `reminder` or `ended`.
- `id` and the header `Aztarn-Notification-Id` are the same in each attempt, so that you can recognize a repetition.
- An alert is the same one while its `id` is the same. `change` grows with each change of it.
- New fields can appear. A field never changes its meaning in format 1.

Answer 2xx within 10 seconds. After 408, 429, 5xx or no answer it is sent again. Any other answer is a refusal and is not repeated, and redirections are not followed.

### Check the signature

Without it, anybody who finds the address can send you alerts. `Aztarn-Signature` is `v1=` and the HMAC-SHA256, in hexadecimal, of the time in `Aztarn-Timestamp`, a period, and the body as it arrived. Compare it before you read the JSON, and refuse a time more than 5 minutes away.

In Python:

```python
import hashlib, hmac, time

def signed(secret: bytes, headers, body: bytes) -> bool:
    at = headers.get("Aztarn-Timestamp", "")
    if not at.isdigit() or abs(time.time() - int(at)) > 300:
        return False
    want = "v1=" + hmac.new(secret, at.encode() + b"." + body, hashlib.sha256).hexdigest()
    given = headers.get("Aztarn-Signature", "").split(",")
    return any(hmac.compare_digest(want.encode(), g.strip().encode()) for g in given)
```

In Go:

```go
func signed(secret []byte, h http.Header, body []byte) bool {
	at, err := strconv.ParseInt(h.Get("Aztarn-Timestamp"), 10, 64)
	if err != nil || time.Since(time.Unix(at, 0)).Abs() > 5*time.Minute {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	fmt.Fprintf(mac, "%d.%s", at, body)
	want := "v1=" + hex.EncodeToString(mac.Sum(nil))
	for given := range strings.SplitSeq(h.Get("Aztarn-Signature"), ",") {
		if hmac.Equal([]byte(strings.TrimSpace(given)), []byte(want)) {
			return true
		}
	}
	return false
}
```

The secret is the content of the file without the line end.

**To change the secret** without losing alerts, put the new one in `secret_file` and the old one in `previous_secret_file`, and reload: the header then has both signatures, separated by a comma. Change the receiver, and remove `previous_secret_file`.

### Forward to a chat

Chat services take a message of their own, so a small program in between turns one into the other. This one checks the signature, with the function above, and sends the summaries to an address that takes `{"text": "…"}`, as many chats do:

```python
import http.server, json, os, urllib.request

SECRET, CHAT = open(os.environ["SECRET_FILE"], "rb").read().strip(), os.environ["CHAT_URL"]

class Forward(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        if not signed(SECRET, self.headers, body):
            return self.send_error(401)
        lines = [f'{a["severity"]}, {a["event"]}: {a["summary"]} {a["url"] or ""}' for a in json.loads(body)["alerts"]]
        if lines:
            message = json.dumps({"text": "\n".join(lines)}).encode()
            request = urllib.request.Request(CHAT, message, {"Content-Type": "application/json"})
            try:
                urllib.request.urlopen(request, timeout=8).close()
            except OSError:
                return self.send_error(503)  # Aztarn sends it again
        self.send_response(204)
        self.end_headers()

http.server.ThreadingHTTPServer(("127.0.0.1", 9099), Forward).serve_forever()
```

On the same host, `url: http://127.0.0.1:9099` needs `allow_unencrypted: true`. The name of a trunk can have characters that your chat gives a meaning to: escape them as it asks.

Aztarn does not send email. Alertmanager and Zabbix do, and so can a program like this one.

## When nothing arrives

| What you see | Look at |
|---|---|
| The test is not delivered | The error beside it, and in **Destinations**. The connection goes out from the collector: check its [firewall](../security/firewall.md) |
| The test arrives and alerts do not | Whether the rule has that destination, whether it is active in **Alerts**, and whether a silence covers it |
| Zabbix refuses the values | The name of the host, that it has the template, and `{$AZTARN.HOSTS}` |
| 401 from your webhook | The secret: a file with a line end is read without it. And the clocks of both hosts |
| The link is missing | `alerts.public_url` |
| "Rules that cannot use it" | The destination is [reserved](../administration/alerts.md#reserved-for-some-tenants) and the rule is not limited to its tenants |
