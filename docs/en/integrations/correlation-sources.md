---
title: Correlation sources
section: 10
status: complete
---

# Correlation sources

A PBX knows which calls it joined. When Aztarn hears it from there, the [link](../concepts/correlation.md) between the legs is certain. There are two ways: Aztarn asks an Asterisk, or any program sends pairs of Call-IDs.

If a source stops, calls are captured, stored and linked by the other methods as before.

## Asterisk

Aztarn connects to the manager interface (AMI) of Asterisk 16 or later with `chan_pjsip`, and reads the events of its channels. It never sends an action other than its own login.

### On the side of Asterisk

In `manager.conf`:

```ini
[general]
enabled = yes
tlsenable = yes
tlsbindaddr = 192.0.2.20:5039
tlscertfile = /etc/asterisk/keys/ami.pem
channelvars = CHANNEL(pjsip,call-id)

[aztarn]
secret = CHANGE_ME
deny = 0.0.0.0/0.0.0.0
permit = 192.0.2.10/255.255.255.255
read = call
write =
```

- `read = call` and an empty `write` give an account that can hear events and do nothing.
- `permit` has the address of the collector only.
- `channelvars` adds the Call-ID to the events. **It is for every account of this PBX.** If the option is already there, add the value after a comma. Without it Aztarn cannot find the calls, and records AZ-1612.

Reload with `asterisk -rx "manager reload"`.

### On the side of the collector

```yaml
correlation:
  platforms:
    - name: pbx-a
      address: 192.0.2.20:5039
      ca_file: /etc/aztarn/pbx-ca.pem
      user: aztarn
      secret_file: /etc/aztarn/pbx-a.secret
```

Give the secret in a file that only the collector can read, or in an environment variable with `secret_env`. Reload with `sudo systemctl reload aztarn-collector`: a restart is not needed. There can be 16 platforms.

`insecure: true` connects without TLS. The secret and the numbers of the calls then travel in the clear, so use it only when Asterisk is on the same host.

### Its state

The [correlation settings](../administration/correlation-settings.md) and `aztarn collector status` have each platform:

| State | Meaning |
|---|---|
| Connected | It answers. *Last data* is the last event |
| Connecting | It does not answer (AZ-1611). The collector tries again by itself, after one second at first and then less often |
| Refused | It refused the account, or its certificate is not valid (AZ-1610). Correct the configuration and reload |
| Off | Correlation or the method is turned off |

Calls that were already in progress when the connection began are not joined by this method.

## Send pairs

Any program that knows the Call-IDs of two legs can send them, such as a contact center or a script beside the PBX. Create a token that can do nothing else:

```bash
sudo aztarn collector api-token create --name contact-center --permission correlation.send
```

```bash
curl -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"pairs": [{"a": "leg-1@example.com", "b": "leg-2@example.com"}]}' \
  https://aztarn.example.com/api/v1/correlation/pairs
```

```json
{"accepted": 1, "refused": []}
```

- Up to 500 pairs in a request. `refused` has the position of each pair that is not valid, with the reason: `empty`, `too_long` or `equal`.
- **The answer never says whether a call exists.** A token that only sends learns nothing about your calls.
- The order of the two and sending a pair again make no difference.
- The token cannot be limited to nodes: it has no way to know where a call was seen.
- With several legs, send each one with the first: `1, 2` and `1, 3`.

### When to send them

When the second leg begins is best: the link then appears at once in the live panel. A pair can also be sent later:

| The calls | What happens |
|---|---|
| In progress, or ended less than 5 minutes ago | They are linked at once |
| Ended in the last 24 hours (`correlation.pairs_max_age`) | They are looked for in the storage, 20 each second. This waits while the collector has calls to store |
| Not known yet | The pair waits 5 minutes for them |

**Pairs that wait are only in memory**: a restart of the collector loses them. If your program can, send again those of the last minutes; it has no other effect. When too many wait, the answer is 429 with AZ-1604, and `Retry-After` says when to try again.

`collector_pairs_total` counts the pairs that were linked and those without their call. Many of the second kind mean that the Call-IDs are not those that travel in the messages, or that a leg passes where nothing captures it.

## See also

- [Have the PBX carry an identifier](../administration/correlation-settings.md#have-the-pbx-carry-an-identifier), which needs no source
- [Metrics](../reference/metrics.md)
