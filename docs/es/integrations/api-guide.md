---
title: Guía de la API
section: 10
status: complete
source_sha256: 123f5b5a781674051fd45723c8812834ead177a4f7b7a1be460437c2abf3a75f
---

# Guía de la API

El colector responde una API REST en `http://127.0.0.1:9063/api/v1`. Esta guía va desde un token hasta una llamada abierta con `curl`. La [referencia de la API](../reference/api.md) lista todos los endpoints, parámetros y campos.

## Antes de empezar

La API escucha solo en el equipo del colector. Ejecute los ejemplos ahí, o llegue por SSH:

```text
ssh -L 9063:127.0.0.1:9063 collector.example.com
```

Para ofrecerla en la red, el colector necesita un certificado (`api.tls`) o un proxy inverso declarado (`api.trusted_proxies`). Si no, se niega a iniciar (AZ-1310), porque los tokens y los datos de las llamadas viajarían sin protección.

## Crear un token

```bash
sudo aztarn collector api-token create --name first-steps --permission calls.view --permission calls.view_raw
```

El comando muestra el token una sola vez. Póngalo en una variable sin dejarlo en el historial de la terminal, y defina un comando corto que lo envíe:

```bash
read -rs AZ_TOKEN
api() { curl -sS --compressed -H @<(echo "Authorization: Bearer $AZ_TOKEN") "$@"; }
```

Después de `read`, pegue el token y presione Enter. El encabezado va por un descriptor de archivo, así que otros usuarios del equipo no ven el token en la lista de procesos. Esto necesita `bash`. Los permisos, los titulares, el vencimiento y la revocación están en [Tokens](../administration/sso-and-tokens.md).

Quién es el token, y qué puede hacer ahora, está en `/me`. Un token de una persona puede hacer lo que ambos pueden, así que `effective` puede tener menos que `permissions`:

```bash
api http://127.0.0.1:9063/api/v1/me
```

Las claves de las llamadas cifradas (SDES) aparecen como `[hidden]` en los mensajes, y `keys_hidden` es verdadero, salvo que el token tenga `audio.listen`.

## Encontrar una llamada

```bash
api -G http://127.0.0.1:9063/api/v1/calls --data-urlencode 'q=to:*0142' -d last=24h
```

```json
{
  "calls": [
    {"call_uuid": "0198…", "first_at": "2026-12-22T15:41:07.12Z", "caller": "1155550100", "callee": "1155550142", "final_status": 486, "duration_ms": null}
  ],
  "range": {"from": "2026-12-21T16:00:00Z", "to": "2026-12-22T16:00:00Z", "default": false},
  "partial": false, "complete_from": "2026-12-21T16:00:00Z", "not_measured": [], "next": null
}
```

El ejemplo muestra algunos de los campos. `q` es el [lenguaje de búsqueda](../user-guide/search.md); deje que `curl` lo codifique con `--data-urlencode`. Lo que no se conoce es `null`.

El rango de tiempo es `last`, o `from` y `to`. Una hora lleva su diferencia con UTC, o es local con `tz`:

```bash
api -G http://127.0.0.1:9063/api/v1/calls -d last=30m
api -G http://127.0.0.1:9063/api/v1/calls --data-urlencode 'from=2026-12-22T09:00:00-03:00' --data-urlencode 'to=2026-12-22T12:00:00-03:00'
api -G http://127.0.0.1:9063/api/v1/calls -d from=2026-12-22 -d to=2026-12-23 -d tz=America/Argentina/Buenos_Aires
```

Las respuestas están siempre en UTC.

## Abrir una llamada

Use un `call_uuid` de la búsqueda:

```bash
api http://127.0.0.1:9063/api/v1/calls/CALL_UUID
```

```json
{
  "state": "stored",
  "call": {"call_uuid": "0198…", "final_status": 486},
  "detail_state": "found",
  "flows": [],
  "messages": [{"seq": 1, "method": "INVITE", "observations": [{"node": "edge-a", "raw": "INVITE sip:1155550142@example.org SIP/2.0…"}]}]
}
```

`state` dice dónde está la llamada: `live`, `closing` (esperando a guardarse) o `stored`. Los mensajes vienen en orden causal, cada uno con lo que vio cada nodo. Sin el permiso `calls.view_raw` se omite el texto de los mensajes y `raw_withheld` lo indica. También puede omitirlo usted:

```bash
api -G http://127.0.0.1:9063/api/v1/calls/CALL_UUID -d raw=false
```

Para encontrar un texto dentro de los mensajes de muchas llamadas, inicie una [búsqueda profunda](../user-guide/deep-search.md).

## Seguir una llamada a través de una PBX

Una llamada que pasa por una PBX son varias, sus [legs](../concepts/calls-legs-hops.md). Pídalos todos desde cualquiera de ellos:

```bash
api http://127.0.0.1:9063/api/v1/calls/CALL_UUID/group
```

`group.legs` tiene una entrada por cada leg, y `group.links` dice qué los une: el `method`, si es `deterministic` o `probable`, la `confidence` de uno probable, y la `evidence`. `methods`, junto a `group`, dice qué hizo cada método con la llamada que pidió, con el motivo cuando no pudo comparar. `/calls/CALL_UUID/group/flow` da los mensajes de todos los legs en un solo orden.

- `group:CALL_UUID` en una búsqueda encuentra los mismos legs.
- `legs` en una lista de llamadas es cuántos legs tiene su llamada completa, y null sin vínculos.
- Un programa que sabe qué Call-ID van juntos puede [enviarlos](correlation-sources.md#enviar-pares).

## Leer todas las páginas

Una página tiene 50 llamadas, o hasta 500 con `limit`. Mientras `next` no sea `null`, hay más. Repita la solicitud con ese valor, sin cambiar nada más:

```bash
api -G http://127.0.0.1:9063/api/v1/calls -d last=24h -d limit=2
api -G http://127.0.0.1:9063/api/v1/calls -d last=24h -d limit=2 -d cursor=NEXT
```

Las páginas conservan el rango de la primera: las llamadas que llegan mientras tanto no repiten ni desplazan a otras.

Cuando `partial` es `true`, el tiempo de la búsqueda se agotó antes de leer todo el rango. `complete_from` es la hora desde la cual se devolvieron todas las coincidencias, y `next` continúa ahí.

## Contar llamadas

```bash
api -G http://127.0.0.1:9063/api/v1/aggregates/calls -d last=24h -d step=1h -d by=outcome
```

```json
{
  "step": "1h", "by": ["outcome"], "groups": [{"outcome": "486"}], "counted_by": "first_node",
  "partial": false, "points": [{"at": "2026-12-22T15:00:00Z", "group": 0, "count": 2}]
}
```

`group` es la posición en `groups`, desde 0. Un intervalo sin llamadas no tiene punto. Los conteos son rápidos sobre cualquier rango, porque se guardan por minuto: una llamada se cuenta cuando termina, en el minuto en el que empezó, y un minuto aparece unos 15 segundos después de completarse. Una llamada se cuenta en el nodo que la observó primero, así que un nodo puede mostrar aquí menos llamadas de las que encuentra una búsqueda.

Los registros SIP y otras solicitudes fuera de llamadas se cuentan aparte. Las de fuentes HEP también se pueden buscar, cuando el colector las guarda completas (`non_invite.store_full`):

```bash
api -G http://127.0.0.1:9063/api/v1/aggregates/outside-calls -d last=24h -d by=method
api -G http://127.0.0.1:9063/api/v1/transactions -d last=24h --data-urlencode 'q=method:REGISTER'
```

## Calidad y hallazgos

Las mediciones de las llamadas por troncal, nodo o destino, una celda por intervalo:

```bash
api -G http://127.0.0.1:9063/api/v1/quality -d last=24h -d step=1h -d by=node -d metric=ner -d metric=asr
```

```json
{
  "step": "1h", "by": "node", "groups": [{"node": "edge-a"}], "counted_by": "first_node",
  "cells": [{"at": "2026-12-26T15:00:00Z", "group": 0, "calls": 212, "observed": "full", "values": {"ner": {"value": 87.3, "of": 212, "few": false, "threshold": null}}}]
}
```

`value` es `null` cuando ninguna llamada tiene esa medición, y `of` es la cantidad de llamadas que hay detrás. Una celda con `observed` `none` no tiene valores: el colector no estaba en ejecución. Las métricas están en [Cómo se mide la calidad](../concepts/quality.md).

Las fallas por código y los hallazgos por regla de un rango completo, y las llamadas en curso a lo largo del tiempo:

```bash
api -G http://127.0.0.1:9063/api/v1/quality/breakdown -d last=24h
api -G http://127.0.0.1:9063/api/v1/concurrency -d last=6h -d by=node
```

Las llamadas con [hallazgos](../concepts/analysis.md) que nadie reconoció todavía, y el análisis de una llamada. `outcomes` dice de cada regla si tiene un hallazgo, no encontró nada o no se evaluó, y por qué:

```bash
api -G http://127.0.0.1:9063/api/v1/findings -d last=24h -d state=pending
api http://127.0.0.1:9063/api/v1/calls/CALL_UUID/analysis
api http://127.0.0.1:9063/api/v1/trunks
```

Un hallazgo es una observación con el umbral que superó. El colector no inicia nada por él; qué hacer lo decide su programa.

## Seguir llamadas en vivo

Las llamadas en curso responden al mismo lenguaje, con los campos que tiene una llamada mientras sigue y con `state`: `trying`, `early`, `confirmed`, `terminating` o `failed`. Un campo que se conoce recién al final, como `duration`, se rechaza.

```bash
api -G http://127.0.0.1:9063/api/v1/live/calls --data-urlencode 'q=to:*0142 -state:trying'
```

```json
{
  "more": false,
  "calls": [{"call_uuid": "0197e0b2-6c1e-4d3a-9f57-2a6b8c0d1e2f", "state": "confirmed", "caller": "1155550100", "callee": "1155550142", "node_ids": ["edge-a"], "messages": 2, "flows": 0}]
}
```

`/live/events` envía las mismas llamadas y después lo que les pasa, como Server-Sent Events. Sigue hasta que presione Ctrl+C:

```bash
api -N -G http://127.0.0.1:9063/api/v1/live/events --data-urlencode 'q=to:*0142 -state:trying'
```

```text
event: call
data: {"call": {"call_uuid": "0197e0b2-6c1e-4d3a-9f57-2a6b8c0d1e2f", "state": "confirmed"}, "change": null}

event: ready
data: {"calls": 1}
```

| Evento | Significado |
|---|---|
| `call` | Una llamada que coincide: primero todas las actuales, después cada una nueva o que cambió. `change` tiene sus mensajes nuevos, sin su texto, y sus contadores de medios |
| `ready` | Se enviaron las llamadas actuales |
| `call_closed` | Terminó una llamada que coincidía, con el motivo |
| `call_left` | La llamada sigue pero ya no coincide: quítela de su lista |
| `gap` | Faltan eventos: este cliente leyó demasiado lento (`lost` dice cuántos), o se volvió a conectar (`null`) |
| `end` | Terminó el flujo: `expired`, `revoked`, `renewed` o `permissions_changed` (el token), `disabled`, `deleted`, `withdrawn`, `limits_changed` u `owner_stopped` (su titular), `max_duration` o `shutdown` |

Una llamada tiene como máximo un evento `call` por segundo. Después de `max_duration`, una hora de forma predeterminada (`api.stream_max`), o de una conexión perdida, vuelva a conectarse: un flujo nuevo empieza con las llamadas actuales, así que reemplace su lista por ellas. Después de un `gap` en medio de un flujo, haga lo mismo, o consulte `/live/calls`.

Un token puede tener 4 flujos (`api.max_streams_per_identity`). Una línea de comentario cada 15 segundos mantiene abierta la conexión. Un proxy inverso no debe acumular la respuesta antes de pasarla, y debe permitir que una conexión quede en silencio por más tiempo que ese.

## Nodos y colector

```bash
api http://127.0.0.1:9063/api/v1/nodes
```

El estado del colector necesita el permiso `settings.manage`, y enrolar un agente necesita `nodes.manage`:

```bash
api http://127.0.0.1:9063/api/v1/collector/status
api -H 'Content-Type: application/json' -d '{"node": "edge-c", "ttl": "24h"}' http://127.0.0.1:9063/api/v1/enrollment-tokens
```

## Errores

Todos los errores tienen la misma forma, con un código que explica la [referencia de errores](../reference/error-codes.md):

```bash
api -G http://127.0.0.1:9063/api/v1/calls --data-urlencode 'q=to:'
```

```json
{"error": {"code": "AZ-1300", "message": "the query is not valid at 3: …", "request_id": "01KD…", "details": {"position": 3, "length": 0}}}
```

`request_id` está también en el encabezado `X-Request-Id` y en el log del colector.

| Estado | Qué hacer |
|---|---|
| 400 | Corrija la solicitud. `details` da la posición en la consulta |
| 401 | El token no es válido, venció o se revocó, o su titular no puede usarlo ahora. La respuesta no dice cuál |
| 403 | Al token le falta el permiso que nombra el mensaje |
| 404 | No existe, o el token no puede verlo |
| 429, 503 | Espere los segundos del encabezado `Retry-After` y repita |

Un token puede enviar 20 solicitudes por segundo, y el triple por un momento (`api.rate`). Cada token ejecuta dos búsquedas a la vez (`search.max_per_identity`).

## Escribir un cliente

- Ignore los campos y valores que no conozca. Las versiones siguientes pueden agregar algunos, y nunca quitan uno dentro de `/api/v1`.
- No tome `null` por 0: el valor no se midió.
- Genere los tipos a partir del documento OpenAPI, que no necesita un token:

```bash
curl -sS -o aztarn-openapi.json http://127.0.0.1:9063/api/v1/openapi.json
```

## Qué se registra

Buscar llamadas, seguir las que están en vivo y abrirlas deja un registro: qué token y, si tiene, su titular, cuándo, desde qué dirección, y la consulta. Contar no lo deja. Si el registro no se puede escribir, la solicitud se rechaza (AZ-1341).
