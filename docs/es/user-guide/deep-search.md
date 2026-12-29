---
title: Búsqueda profunda
section: 6
status: complete
source_sha256: e964bdea8f426ac04be61c1b04783ae000fdc6c1683abc1b6b8c78a706be0d32
---

# Búsqueda profunda

Una [búsqueda](search.md) mira el resumen de cada llamada: números, direcciones, códigos, tiempos. Una búsqueda profunda mira dentro de los mensajes capturados, por ejemplo para encontrar un encabezado propio de su sistema. Eso significa leer y descomprimir cada llamada del rango, así que trabaja en segundo plano, usa una parte pequeña del servidor y entrega sus coincidencias mientras avanza.

Úsela cuando ningún campo del lenguaje de búsqueda tenga lo que necesita. Cuando hay uno, una búsqueda responde en el momento.

## Antes de empezar

Usted necesita el permiso `deep_search`, que incluye ver el SIP crudo. Lo tiene el rol Operador, y puede tenerlo un token:

```bash
sudo aztarn collector api-token create --name deep --permission calls.view --permission calls.view_raw --permission deep_search
```

La pantalla **Búsqueda profunda** y la API hacen lo mismo. Los ejemplos de la API usan el comando `api` de su [guía](../integrations/api-guide.md#crear-un-token).

## Con la pantalla

1. Abra **Búsqueda profunda**, o presione `g` y después `d`.
2. Escriba el **texto a buscar**, o solo el nombre de un **encabezado**. El método y el código de respuesta la limitan a algunos mensajes: todo esto debe cumplirse en el mismo.
3. En **Solo en las llamadas que cumplen**, escriba condiciones del [lenguaje de búsqueda](search.md), como `to:*0142`. La hacen más corta.
4. Elija el período y seleccione **Iniciar**.

![Una búsqueda profunda con su estado y sus coincidencias](../images/deep-search.png)

Una búsqueda con `header:`, o con un texto sin campo, no puede encontrarlo en los resúmenes. La pantalla de búsqueda entonces lo dice y ofrece preparar una búsqueda profunda. Completa este formulario y no inicia nada.

La página de una búsqueda profunda tiene su estado, el motivo cuando está en pausa o se detuvo, qué parte del período se revisó, y sus coincidencias a medida que aparecen. Puede salir de ella: la búsqueda profunda continúa, y está en la lista de **Búsqueda profunda** cuando vuelve. La página trae coincidencias nuevas hasta tener 100; el resto está en la página siguiente.

Cada coincidencia tiene el texto que la rodea, en una línea, con ↵ donde termina una línea del mensaje. Ábrala, y la llamada aparece en el mensaje que coincidió. `Esc` vuelve a las coincidencias.

**Sin revisar por dentro** cuenta las llamadas cuyos mensajes no se pudieron leer, con el motivo. **Cancelar** termina la búsqueda profunda y conserva sus coincidencias. **Usar estas condiciones otra vez** completa el formulario con ellas.

## Iniciar una con la API

Esto busca `7731` en el encabezado `X-Campaign`, en las llamadas del último día a números que terminan en 0142:

```bash
api http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' -d '{"query": "to:*0142", "last": "24h", "header": "X-Campaign", "text": "7731"}'
```

```json
{
  "id": "5f0c…", "state": "running", "reason": null, "position": null, "slow": false,
  "progress": {"calls": 0, "complete_from": "2026-12-23T16:00:00Z", "covered": 0, "read_bytes": 0},
  "matches": 0, "skipped": {}, "dropped_days": [], "expires_at": null
}
```

El ejemplo muestra algunos de los campos. Lo que puede pedir:

| Campo | Significado |
|---|---|
| `query` | Una consulta en el lenguaje de búsqueda. Reduce las llamadas que se leen, así que un número, una dirección o un nodo hacen mucho más corta la búsqueda profunda |
| `last`, o `from` y `to` | El rango, como en una búsqueda. Una hora por defecto, 7 días como máximo |
| `text` | Lo que se busca, hasta 500 bytes. Mayúsculas y minúsculas son iguales, salvo que `case_sensitive` sea true |
| `regex` | Con `true`, `text` es una expresión regular con la sintaxis de [RE2](https://github.com/google/re2/wiki/Syntax) |
| `header` | El mensaje debe tener este encabezado, y `text` se busca solo en su contenido. Cuentan las formas cortas (`f` por `From`), los encabezados repetidos y los de varias líneas |
| `method` | Solo las solicitudes con este método, y sus respuestas |
| `code` | Solo las respuestas con este código |

Hace falta `text`, `header` o una condición `header:` en la consulta. Todas las condiciones sobre el mensaje deben cumplirse en el mismo mensaje.

```bash
api http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' -d '{"last": "24h", "text": "campaign: 77(31|32)", "regex": true, "method": "INVITE"}'
api http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' -d '{"last": "24h", "query": "header:\"X-Campaign=7731\" code:486"}'
api http://127.0.0.1:9063/api/v1/deep-searches -H 'Content-Type: application/json' -d '{"last": "24h", "header": "X-Campaign", "code": 486}'
```

Las condiciones de encabezado de la consulta son `header:X-Campaign` (está presente) y `header:"X-Campaign=7731"` (su contenido tiene ese texto). Una búsqueda normal las rechaza.

## Seguirla

```bash
api http://127.0.0.1:9063/api/v1/deep-searches
api http://127.0.0.1:9063/api/v1/deep-searches/JOB_ID
```

Va de la llamada más nueva a la más antigua. `complete_from` dice desde cuándo se miró todo, y `covered` qué parte del rango es.

| Estado | Significado |
|---|---|
| `queued` | Espera su turno; `position` dice cuál |
| `running` | Trabaja |
| `paused` | El colector está ocupado con las llamadas que llegan: su cola de escritura se llena (`write_queue`) o algo se descartó (`drops`). Sigue por sí misma |
| `finished` | Miró todo el rango |
| `stopped` | Llegó a un límite, que `reason` nombra. Sus coincidencias son válidas; de `complete_from` hacia atrás no se miró nada |
| `failed` | No se pudo leer el almacenamiento (`storage`) o no se pudieron escribir las coincidencias (`disk`) |
| `cancelled` | Por una solicitud, o porque su token o su cuenta terminó |
| `interrupted` | El colector se detuvo. Una búsqueda profunda no vuelve a empezar por sí misma |

`skipped` cuenta las llamadas dentro de las que no se pudo mirar, y por qué: su detalle venció antes que la llamada (`detail_expired`), superaba el límite de tamaño (`detail_too_large`), no se puede leer (`detail_unreadable`) o se eliminó mientras tanto (`day_dropped`). Que no haya coincidencias en ellas no significa que el texto no estuviera.

## Leer las coincidencias

Puede leerlas mientras trabaja:

```bash
api http://127.0.0.1:9063/api/v1/deep-searches/JOB_ID/matches
```

```json
{
  "state": "finished",
  "matches": [
    {"call_uuid": "0198…", "first_at": "2026-12-23T15:41:07.12Z", "seq": 1, "late": false, "node": "edge-a", "message": "INVITE", "captured_at": "2026-12-23T15:41:07.12Z", "offset": 212, "context": "…X-Campaign: 7731…", "context_encoding": "utf8"}
  ],
  "next": null
}
```

Hay una coincidencia por cada mensaje, con el texto que la rodea. Abra la llamada con su `call_uuid`; `seq` es el número del mensaje ahí. Mientras la búsqueda profunda trabaja, `next` siempre está presente: pregunte de nuevo con él como `cursor` para obtener lo que se encontró desde entonces.

Cada lectura aplica los permisos que usted tiene en ese momento. Las coincidencias se borran 24 horas después del final (`expires_at`) y no forman parte de los respaldos.

## Cancelar una

```bash
api -X POST http://127.0.0.1:9063/api/v1/deep-searches/JOB_ID/cancel
```

Termina en el momento y conserva las coincidencias que tiene. Cada uno ve y cancela sus propias búsquedas profundas. Con `settings.manage` además, y sin límites, las de todos.

## Hacerla más corta

- Agregue condiciones a `query` y elija un rango más corto.
- Busque un texto de tres letras o más. Sin él, la respuesta dice `slow: true`: hay que decodificar y leer entero cada mensaje. También pasa con una expresión como `\d+`, que no tiene texto fijo.
- Trabaja una por persona o token a la vez, y dos en total. Las demás esperan.

## Los límites y su costo

Todas las búsquedas profundas juntas usan como máximo la mitad de un procesador, incluido el trabajo de la base de datos, y leen como máximo 32 MiB por segundo. Una búsqueda profunda termina después de 30 minutos de trabajo o de 10.000 coincidencias. Estos límites están en la sección `deep_search` de la [configuración](../reference/configuration.md); `enabled: false` desactiva las búsquedas profundas y detiene las que trabajan.

Con esta parte del procesador, un equipo de prueba miró 100.000 llamadas cortas en 10 a 25 segundos, con PostgreSQL o SQLite. Las llamadas con muchos mensajes y los discos lentos toman más tiempo.

Iniciar una, cancelarla y leer sus coincidencias deja un registro de quién lo hizo y qué buscó.
