---
title: Alertmanager, Zabbix y webhooks
section: 10
status: complete
source_sha256: 0f24a938072115c8204ee74ebbb1b7563152f953ccc41dffbfe5e67234106d10
---

# Alertmanager, Zabbix y webhooks

Las [alertas](../administration/alerts.md) pueden ir a tres tipos de destino. Sus direcciones y secretos están en `collector.yaml`, en `alerts.destinations`, 16 como máximo. Después de cada cambio:

```bash
sudo aztarn collector --check-config
sudo systemctl reload aztarn-collector
sudo aztarn collector alerts test NAME
```

Una notificación no tiene números de quienes llaman, Call-ID ni texto de mensajes. Tiene un vínculo, que comienza con `alerts.public_url`, y quien lo abre inicia sesión para ver las llamadas. Los textos están en el idioma de `alerts.language` (`en` o `es`).

Un secreto es un archivo que solo puede leer el servicio, o una variable de entorno. Nunca se escribe en la configuración:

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

Escriba todas las direcciones de un clúster: cada una recibe todas las alertas, y Alertmanager quita lo repetido. `user` con una contraseña, o `token_file`, y `ca_file` son solo para un Alertmanager que los necesita.

| Etiqueta | Valor |
|---|---|
| `alertname` | Nombre de la regla |
| `job` | `aztarn` |
| `rule`, `severity` | ID de la regla; `info`, `notice`, `warning` o `critical` |
| `trunk`, `node`, `tenant`, `destination_group`, `object` | De qué trata: solo las que tiene |
| Las de `labels` | Las suyas |

El valor y el umbral son anotaciones, junto con `summary` y `description`.

Una ruta que envía las críticas a quien está de guardia y las demás a un canal, con un mensaje por regla:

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

- Aztarn renueva cada alerta activa cada minuto. Si el colector se detiene, Alertmanager las termina por sí mismo después de unos 4 minutos: consulte [Saber cuándo se detiene Aztarn](../administration/alerts.md#saber-cuándo-se-detiene-aztarn).
- Cuando cambia la severidad, termina una alerta y comienza otra, porque la severidad es una etiqueta.
- Un silencio de Aztarn evita que se envíe una alerta nueva. Los silencios de Alertmanager también funcionan; Aztarn no los conoce.

## Zabbix

Aztarn envía valores al puerto trapper de un servidor o proxy de Zabbix. La plantilla funciona con Zabbix 6.0 y posteriores; se probó con 6.0 y 8.0.

1. Obtenga la plantilla en **Alertas**, **Destinos**, o con un comando en cualquier equipo que tenga el binario:

   ```bash
   aztarn collector integration-file zabbix-template.yaml > zabbix-template.yaml
   ```

2. En Zabbix, importe el archivo en **Recopilación de datos**, **Plantillas** (**Configuración**, **Plantillas** en 6.0).
3. Cree un host llamado `Aztarn` con esa plantilla. No necesita interfaz.
4. En las macros del host, ponga en `{$AZTARN.HOSTS}` la dirección desde la que se conecta el colector, por ejemplo `192.0.2.20`. La predeterminada es el propio servidor de Zabbix. Zabbix acepta valores solo desde estas direcciones.
5. Configure el destino y recargue el colector:

   ```yaml
   alerts:
     destinations:
       - name: monitoring
         kind: zabbix
         address: 192.0.2.10:10051
         host: Aztarn
   ```

6. Ejecute `sudo aztarn collector alerts test monitoring`. El ítem de la última prueba del host recibe el texto.

Las troncales y los nodos aparecen solos. Una troncal que Zabbix acaba de descubrir puede tardar uno o dos minutos en aceptar valores: Zabbix los rechaza hasta que su servidor leyó los ítems nuevos, y Aztarn los envía otra vez.

| Ítem | Valor |
|---|---|
| `aztarn.trunk.attempts[…]`, `.in_progress`, `.asr`, `.ner`, `.one_way` | Los últimos 5 minutos de cada troncal. Los porcentajes, solo cuando hubo llamadas |
| `aztarn.trunk.severity[…]`, `aztarn.trunk.alert[…]` | Su alerta activa más alta: 0 ninguna, 1 informativa, 2 aviso, 3 advertencia, 4 crítica, y el texto |
| `aztarn.node.state[…]`, `.silent_s`, `.severity`, `.alert` | Lo mismo de cada nodo |
| `aztarn.severity`, `aztarn.alert` | La alerta más alta que no es sobre una troncal ni un nodo |
| `aztarn.alerts` | Alertas activas en total |
| `aztarn.running` | 1, cada minuto |

Los disparadores siguen las severidades, así que los umbrales son los de las reglas de Aztarn y se cambian en un solo lugar. El disparador para un colector que se detiene está deshabilitado al principio. Habilítelo en un host.

### Cifrado con certificados

```yaml
      tls:
        ca_file: /etc/aztarn/zabbix-ca.pem
        cert_file: /etc/aztarn/zabbix-client.pem
        key_file: /etc/aztarn/zabbix-client.key
```

En el host de Zabbix, abra **Cifrado** y permita **Certificado** para las conexiones desde el host. Las claves precompartidas no se admiten. Sin `tls`, los valores cruzan la red sin cifrar: los nombres de las troncales y los nodos, y las mediciones.

### Que lea Zabbix

Cuando nada puede conectarse a Zabbix, haga que pregunte a la [API](api-guide.md). Cree un token con `calls.view`, un ítem **Agente HTTP** con la URL `https://aztarn.example.com/api/v1/alerts/active` y el encabezado `Authorization: Bearer {$AZTARN.TOKEN}`, e ítems dependientes con JSONPath:

| Valor | JSONPath |
|---|---|
| Severidad más alta, o null | `$.highest_severity` |
| Alertas activas | `$.alerts.length()` |
| Textos | `$.alerts[*].summary` |

Haga que `{$AZTARN.TOKEN}` sea una macro secreta.

## Webhook

```yaml
alerts:
  destinations:
    - name: chat
      kind: webhook
      url: https://hooks.example.com/aztarn
      secret_file: /etc/aztarn/webhook.secret
```

Aztarn envía un `POST` con JSON. Las alertas que comienzan juntas van en una sola solicitud, hasta 100.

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

- `kind` es `alerts`, `test`, o `running` con una lista vacía: la señal de `running_signal`.
- `event` es `started`, `severity_changed`, `reminder` o `ended`.
- `id` y el encabezado `Aztarn-Notification-Id` son los mismos en cada intento, para que pueda reconocer una repetición.
- Una alerta es la misma mientras su `id` es el mismo. `change` crece con cada cambio.
- Pueden aparecer campos nuevos. En el formato 1, un campo nunca cambia de significado.

Responda 2xx en menos de 10 segundos. Después de 408, 429, 5xx o ninguna respuesta se envía otra vez. Cualquier otra respuesta es un rechazo y no se repite, y las redirecciones no se siguen.

### Verificar la firma

Sin ella, cualquiera que encuentre la dirección puede enviarle alertas. `Aztarn-Signature` es `v1=` y el HMAC-SHA256, en hexadecimal, de la hora de `Aztarn-Timestamp`, un punto y el cuerpo tal como llegó. Compárelo antes de leer el JSON, y rechace una hora que difiera más de 5 minutos.

En Python:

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

En Go:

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

El secreto es el contenido del archivo sin el fin de línea.

**Para cambiar el secreto** sin perder alertas, ponga el nuevo en `secret_file` y el anterior en `previous_secret_file`, y recargue: el encabezado tiene entonces las dos firmas, separadas por una coma. Cambie el receptor y quite `previous_secret_file`.

### Reenviar a un chat

Los servicios de chat reciben su propio tipo de mensaje, así que un programa pequeño en el medio convierte uno en otro. Este verifica la firma, con la función de arriba, y envía los resúmenes a una dirección que recibe `{"text": "…"}`, como muchos chats:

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
                return self.send_error(503)  # Aztarn lo envía otra vez
        self.send_response(204)
        self.end_headers()

http.server.ThreadingHTTPServer(("127.0.0.1", 9099), Forward).serve_forever()
```

En el mismo equipo, `url: http://127.0.0.1:9099` necesita `allow_unencrypted: true`. El nombre de una troncal puede tener caracteres a los que su chat da un significado: escápelos como él lo pide.

Aztarn no envía correo electrónico. Alertmanager y Zabbix sí, y también puede hacerlo un programa como este.

## Cuando no llega nada

| Lo que ve | Mire |
|---|---|
| La prueba no se entrega | El error junto a ella, y en **Destinos**. La conexión sale del colector: revise su [firewall](../security/firewall.md) |
| La prueba llega y las alertas no | Si la regla tiene ese destino, si está activa en **Alertas**, y si la cubre un silencio |
| Zabbix rechaza los valores | El nombre del host, que tenga la plantilla, y `{$AZTARN.HOSTS}` |
| 401 de su webhook | El secreto: un archivo con fin de línea se lee sin él. Y los relojes de los dos equipos |
| Falta el vínculo | `alerts.public_url` |
| "Reglas que no pueden usarlo" | El destino está [reservado](../administration/alerts.md#reservado-para-algunos-tenants) y la regla no está limitada a sus tenants |
