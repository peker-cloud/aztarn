---
title: Registro de auditoría
section: 9
status: complete
source_sha256: 09b81d8add4c62bb5563332e2b2f13c45289476e21e143b57112ebae5deb4e5f
---

# Registro de auditoría

El colector escribe un registro de cada acción que cambia quién puede conectarse o qué datos se conservan. Los registros están en archivos de su directorio de estado, para que existan también cuando la base de datos no responde. Quién buscó y leyó llamadas está en el [registro de acceso](#registro-de-acceso), que es aparte. Lo que alguien hace en la interfaz web deja los mismos registros que en la API, con el token con el que inició sesión. Los usuarios se agregan con la especificación 008.

## Qué se registra

| `action` | Cuándo | `target` |
|---|---|---|
| `token_create` | Se creó un token de enrolamiento | El ID del token, nunca su secreto |
| `agent_revoke` | Se revocó un agente | El ID del nodo |
| `config_reload` | Se volvió a leer la configuración. `changes` lista cada retención que cambió, con su valor anterior y el nuevo | El archivo de configuración |
| `storage_rehydrate` | Se trajo un día de vuelta del archivo | El día |
| `storage_restore` | Se restauró un respaldo | El almacenamiento y la hora del respaldo |
| `api_token.create`, `api_token.renew`, `api_token.revoke` | Se creó, se renovó o se revocó un token de la API. `api_token` tiene su nombre, permisos, nodos y vencimiento | El ID del token, nunca su secreto |
| `api_token.permissions` | Se cambiaron los permisos de un token de API. `api_token` los tiene antes y después | El ID del token |
| `definitions.change`, `definitions.confirm`, `definitions.reset` | Se cambiaron, confirmaron o devolvieron a sus valores predeterminados troncales, números, reglas o umbrales. `changes` lista cada valor antes y después | La versión nueva |
| `suppression.create`, `suppression.end` | Se suprimió una regla por un tiempo, o alguien la terminó antes. `changes` tiene la regla, el alcance, las horas y el motivo | El ID de la supresión |
| `link.review` | Alguien confirmó o rechazó un vínculo entre dos legs, o deshizo la revisión. `changes` tiene el estado antes y después | Ambas llamadas, por su ID interno |
| `statistics.recompute` | Se contaron de nuevo las estadísticas de un día | El día |

**El registro va primero.** Si no puede escribirse, la acción no se realiza (AZ-1152) y el comando lo indica.

## Leerlo

Los archivos son `state.dir/audit/audit-0001.jsonl` y siguientes, con un registro JSON por línea:

```bash
sudo tail -n 20 /var/lib/aztarn/collector/audit/audit-0001.jsonl | jq .
sudo jq -r 'select(.action == "config_reload" and .changes) | [.at, .actor.user, .changes[]] | @tsv' /var/lib/aztarn/collector/audit/audit-*.jsonl
```

| Campo | Contenido |
|---|---|
| `at` | Hora, UTC |
| `actor` | ID y nombre de usuario del proceso que lo pidió. Para la interfaz web y la API, el nombre del token en `user` y su ID en `api_token` |
| `action`, `target` | Ver arriba |
| `result` | `ok`, o `refused` con su `code` |
| `changes` | Configuración que cambió |
| `prev_sha256` | SHA-256 del registro anterior |

## Verificarlo

Cada registro contiene el hash del anterior, también de un archivo al siguiente, así que se detecta un registro cambiado o eliminado:

```bash
aztarn collector status --diag | jq .audit
```

El resultado indica el archivo y la línea de la primera diferencia. Alguien que controle el usuario del servicio podría escribir de nuevo toda la cadena: copie los archivos a otro equipo con regularidad si necesita prueba contra eso.

## Tamaño

Un archivo contiene 16 MiB y se conservan 16 como máximo, suficiente para varios cientos de miles de registros. Nunca se borra ni se sobrescribe nada: cuando el último está lleno, las acciones que necesitan un registro se rechazan hasta que usted haga espacio. Para eso, detenga el colector, mueva el directorio `audit` completo a un lugar seguro, e inícielo. Empieza una cadena nueva.

Si mueve solo los archivos más antiguos, la verificación informa que falta un archivo.

## Después de una restauración

Una restauración trae los archivos de auditoría del respaldo y continúa su cadena con un registro `storage_restore`. Con `--replace`, los archivos que había en el equipo quedan al lado como `audit-replaced-TIME`, y también terminan con un registro de la restauración.

El [registro de acceso](#registro-de-acceso) se conserva de la misma forma como `access-replaced-TIME`. Nada borra estos directorios: elimínelos cuando sus propias reglas lo permitan, porque el registro de acceso contiene números.

## Registro de acceso

Cada búsqueda y cada lectura de SIP sin procesar por la API deja un registro de quién la hizo, desde dónde y qué pidió. Una búsqueda sin su registro no se realiza: si no puede escribirse, la solicitud se rechaza (AZ-1341). Revocar un token sigue funcionando en ese caso, porque los archivos de auditoría son aparte.

Los archivos son `state.dir/access/access-DÍA-NÚMERO.jsonl`, con un registro JSON por línea:

```bash
sudo jq -r 'select(.action == "search") | [.at, .who.name, .from, .object.query] | @tsv' /var/lib/aztarn/collector/access/access-*.jsonl
sudo jq -r 'select(.object.call == "CALL_UUID") | [.at, .who.name, .action] | @tsv' /var/lib/aztarn/collector/access/access-*.jsonl
```

| `action` | Cuándo |
|---|---|
| `search`, `transactions.search`, `live.search` | Una búsqueda. Sus páginas siguientes no dejan otro registro |
| `call.read_raw` | Se abrió una llamada con su SIP sin procesar |
| `live.subscribe`, `live.end` | Empezó y terminó una transmisión en vivo |
| `deep_search.create`, `deep_search.cancel`, `deep_search.read_matches` | Búsquedas profundas |
| `correlation.pairs` | Un programa envió pares de Call-ID. De los pares solo queda cuántos eran |
| `finding.acknowledge`, `finding.undo` | Alguien [reconoció](../user-guide/findings.md) los hallazgos de una regla en una llamada, o los dejó pendientes otra vez |
| `session.begin`, `session.end` | Alguien inició sesión en la interfaz web, y la sesión terminó. `object` tiene su tipo y el motivo del fin: `sign_out`, `idle`, `max`, `token` (vencido, revocado o renovado) o `limit` |
| `access.denied` | Un inicio de sesión que no se aceptó (AZ-1400), una solicitud sin un token válido, o sin el permiso. La primera de una dirección en un minuto tiene su propio registro; las otras son un solo registro con `count` y `until` |

| Campo | Contenido |
|---|---|
| `at`, `id` | Hora, UTC, e ID de la solicitud, que también está en la respuesta |
| `who` | Tipo, ID y nombre del token. Un token que no es válido nunca se escribe, ni en parte |
| `from` | Dirección del cliente |
| `object` | La consulta con su rango, la búsqueda guardada, el texto de una búsqueda profunda, o la llamada. De la lista de hallazgos, también el estado, la regla y la severidad; de un reconocimiento, la llamada y la regla, no la nota |
| `result`, `code`, `calls` | `ok`, `partial`, `refused` o `error`, con el código AZ, y cuántas llamadas se devolvieron |
| `prev_sha256` | SHA-256 del registro anterior |

**Contiene los números que se buscaron.** Dé acceso a él como lo daría a las llamadas. Los respaldos lo incluyen.

Se conserva 90 días (`access_log.retention`) y hasta 256 MiB (`access_log.max_bytes`). Con ese tamaño se borra el archivo más viejo, y el evento AZ-1340 nombra el período que se perdió.

Para verificar que nada se cambió ni se quitó:

```bash
sudo aztarn collector access-record verify
```

Nombra el archivo y la línea de la primera diferencia y termina con 1. Los archivos más viejos se borran por antigüedad, así que la verificación empieza en el primero que queda. No puede verse que alguien borró solo los más viejos: copie los archivos a otro equipo si necesita prueba de eso. Un corte de energía puede perder los registros del último segundo.
