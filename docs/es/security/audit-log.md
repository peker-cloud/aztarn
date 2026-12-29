---
title: Registro de auditoría
section: 9
status: complete
source_sha256: fcf232c193678f10865d322cc28d487ce4d4bc1e2aeddcf0960e14f9731af42a
---

# Registro de auditoría

Aztarn anota quién hizo qué, cuándo y desde dónde, en dos registros:

- el **registro administrativo**: cada acción que cambia quién puede entrar, qué está definido o qué datos se conservan;
- el [registro de accesos](#registro-de-accesos): quién inició sesión, buscó, abrió llamadas y leyó sus mensajes SIP.

Son archivos en el directorio de estado del colector, para que existan también cuando la base de datos no responde. Son aparte uno del otro, para que muchas búsquedas nunca impidan una acción administrativa. Nada en Aztarn cambia un registro ni borra uno solo.

## Buscar algo

Abra **Auditoría** en la interfaz web. Necesita el permiso `audit.view`, que tiene el rol Administrador.

![Auditoría con sus filtros y lo más reciente de ambos registros](../images/audit.png)

- **¿Quién abrió una llamada?** Abra la llamada y presione **Quién la abrió**. La lista tiene quién la abrió o leyó sus mensajes, cuándo y desde qué dirección.
- **¿Qué hizo alguien?** Escriba su nombre en **Persona** y elija el tiempo. Un nombre de la lista hace lo mismo.
- **¿Quién buscó un número?** Escríbalo en **Sobre**. Encuentra texto exacto dentro de un registro: una llamada, un número, el nombre de un rol.
- **Registro completo** muestra todas sus partes, como las da la API.

Una búsqueda tarda 10 segundos como máximo. Si el tiempo no alcanza para el rango, la página lo dice y continúa desde ahí con **Seguir**. Leer la auditoría también deja un registro, uno por búsqueda.

**Exportar como CSV** y **Exportar como JSON** guardan lo que dan los filtros, hasta 100.000 registros, y dejan un registro de la exportación. En CSV, un texto que una planilla ejecutaría como fórmula empieza con un apóstrofo.

Los programas usan `GET /api/v1/audit` y `GET /api/v1/audit/export`; vea la [API](../reference/api.md).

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
| `alert_silence.create`, `alert_silence.end` | Se silenciaron alertas, o alguien terminó el silencio antes. `changes` tiene lo que cubre el silencio, las horas y el motivo | El ID del silencio |
| `alert_destination.test` | Se envió una prueba a un destino de alertas | El destino |
| `suppression.create`, `suppression.end` | Se suprimió una regla por un tiempo, o alguien la terminó antes. `changes` tiene la regla, el alcance, las horas y el motivo | El ID de la supresión |
| `link.review` | Alguien confirmó o rechazó un vínculo entre dos legs, o deshizo la revisión. `changes` tiene el estado antes y después | Ambas llamadas, por su ID interno |
| `statistics.recompute` | Se contaron de nuevo las estadísticas de un día | El día |
| `user.create`, `user.change`, `user.disable`, `user.enable`, `user.delete` | Se creó, cambió, deshabilitó, habilitó o borró una cuenta. `changes` tiene sus roles y límites antes y después | El ID de la cuenta |
| `user.password`, `user.second_factor`, `user.unlock`, `user.sessions_end` | Cambió una contraseña o un segundo factor, una cuenta ya no tuvo que esperar, o se terminaron sus sesiones. Nunca la contraseña ni un código | El ID de la cuenta |
| `role.create`, `role.change`, `role.delete` | Se creó, cambió o borró un rol, con sus permisos antes y después | El ID del rol |
| `mapping.create`, `mapping.change`, `mapping.delete` | Se cambió lo que da un grupo de un proveedor de identidad | El ID de la asignación |
| `api_token.owner` | Se dio un token a otra persona | El ID del token |
| `sign_in.tokens` | Se cambió si las personas inician sesión con un token | El valor nuevo |
| `audit.export` | Se exportaron registros. `changes` tiene el formato y los filtros | El período |
| `audit.expired` | Se borraron los registros más viejos por antigüedad o tamaño | El período |

**El registro va primero.** Si no puede escribirse, la acción no se realiza (AZ-1152) y el comando lo indica.

## Leer los archivos

Los archivos son `state.dir/audit/audit-0001.jsonl` y siguientes, con un registro JSON por línea:

```bash
sudo tail -n 20 /var/lib/aztarn/collector/audit/audit-0001.jsonl | jq .
sudo jq -r 'select(.action == "config_reload" and .changes) | [.at, .actor.user, .changes[]] | @tsv' /var/lib/aztarn/collector/audit/audit-*.jsonl
```

| Campo | Contenido |
|---|---|
| `at` | Hora, UTC |
| `actor` | `kind` es `user`, `token` o `process` (un comando en el servidor), con `id`, el nombre en `user`, la dirección en `from` y el navegador o programa en `client`. `token` es el token que usó una persona |
| `action`, `target` | Ver arriba |
| `result` | `ok`, o `refused` con su `code` |
| `changes` | Configuración que cambió |
| `prev_sha256` | SHA-256 del registro anterior |

## Verificarlos

Cada registro contiene el hash del anterior, también de un archivo al siguiente, así que se detecta un registro cambiado o quitado. El archivo `end`, junto a ellos, tiene el hash del más nuevo. El colector verifica ambos registros una vez por día y al iniciar, y **Auditoría** dice cuándo lo hizo y qué encontró. Para verificarlos ahora:

```bash
sudo aztarn collector audit verify
sudo aztarn collector access-record verify
```

Cada comando nombra el archivo y la línea de la primera diferencia, y termina con 1.

- Cuando Aztarn borra los archivos más viejos, un registro tiene su período y su último hash. Los archivos que faltan sin él se informan.
- Alguien que controle el usuario del servicio podría escribir de nuevo toda la cadena, o borrar `end` y después cambiar el registro más nuevo. Envíe una [copia a syslog](#enviar-una-copia-a-syslog), o copie los archivos a otro equipo, si necesita prueba contra eso.
- Un corte de energía puede perder los registros del último segundo del registro de accesos. Tampoco se detecta un cambio hecho en ese segundo a un registro que todavía no está en `end`.

## Cuánto se conservan

| | Tiempo | Tamaño |
|---|---|---|
| Registro administrativo | `storage.retention.audit`, 365 días | `audit.max_bytes`, 256 MiB |
| Registro de accesos | `access_log.retention`, 90 días | `access_log.max_bytes`, 256 MiB |

En cualquiera de los dos límites se borran los archivos más viejos, y un registro dice qué período tenían: `audit.expired` o `records.expired`. Por tamaño, es también el evento AZ-1722 o AZ-1340. Si ese registro no puede escribirse, no se borra nada.

## Enviar una copia a syslog

Está desactivado de forma predeterminada. Una copia en otro equipo muestra lo que había si alguien cambia los archivos.

```yaml
audit:
  syslog:
    address: tls://syslog.example.com:6514   # or tcp:// or udp://
    ca_file: /etc/aztarn/syslog-ca.pem       # empty: the authorities of the system
```

Recargue con `systemctl reload aztarn-collector`. Cada registro es un mensaje de RFC 5424 con su JSON. **Tiene los números que se buscaron**: use `tls://` salvo que la red sea suya.

Un servidor que no responde no detiene nada: 10.000 registros esperan en memoria, y después se descartan los más viejos y se cuentan en `collector_audit_forward_dropped_total`. Los archivos del colector siempre los tienen todos. Con `tcp://` y `udp://`, lo que se envía mientras el servidor cierra la conexión puede perderse sin contarse.

## Después de una restauración

Una restauración trae los archivos de auditoría del respaldo y continúa su cadena con un registro `storage_restore`. Con `--replace`, los archivos que había en el equipo quedan al lado como `audit-replaced-TIME`, y también terminan con un registro de la restauración.

El [registro de accesos](#registro-de-accesos) se conserva de la misma forma como `access-replaced-TIME`. Nada borra estos directorios: elimínelos cuando sus propias reglas lo permitan, porque el registro de accesos contiene números.

## Registro de accesos

Cada búsqueda, y cada llamada que se abre o se lee, deja un registro de quién lo hizo, desde dónde y qué pidió. Una búsqueda sin su registro no se realiza: si no puede escribirse, la solicitud se rechaza (AZ-1341). Revocar un token sigue funcionando en ese caso, porque los archivos de auditoría son aparte.

Los archivos son `state.dir/access/access-DÍA-NÚMERO.jsonl`, con un registro JSON por línea:

```bash
sudo jq -r 'select(.action == "search") | [.at, .who.name, .from, .object.query] | @tsv' /var/lib/aztarn/collector/access/access-*.jsonl
sudo jq -r 'select(.object.call == "CALL_UUID") | [.at, .who.name, .action] | @tsv' /var/lib/aztarn/collector/access/access-*.jsonl
```

| `action` | Cuándo |
|---|---|
| `search`, `transactions.search`, `live.search` | Una búsqueda. Sus páginas siguientes no dejan otro registro |
| `call.open` | Se abrió una llamada, sin su SIP sin procesar. Una vez por hora para cada persona y llamada |
| `call.read_raw` | Se leyeron los mensajes SIP de una llamada |
| `live.subscribe`, `live.end` | Empezó y terminó una transmisión en vivo |
| `deep_search.create`, `deep_search.cancel`, `deep_search.read_matches` | Búsquedas profundas |
| `correlation.pairs` | Un programa envió pares de Call-ID. De los pares solo queda cuántos eran |
| `finding.acknowledge`, `finding.undo` | Alguien [reconoció](../user-guide/findings.md) los hallazgos de una regla en una llamada, o los dejó pendientes otra vez |
| `alert.view` | Alguien abrió una alerta o el historial |
| `session.begin`, `session.end` | Alguien inició sesión en la interfaz web, y la sesión terminó. `object` tiene cómo inició sesión, el tipo de sesión y el motivo del fin |
| `audit.search` | Alguien leyó la auditoría, con los filtros |
| `sso.test` | Alguien consultó qué obtendría una persona de un proveedor |
| `records.expired` | Se borraron los registros más viejos por antigüedad o tamaño |
| `access.denied` | Un inicio de sesión que no se aceptó (AZ-1400), una solicitud sin un token válido, o sin el permiso. La primera de una dirección en un minuto tiene su propio registro; las otras son un solo registro con `count` y `until` |

| Campo | Contenido |
|---|---|
| `at`, `id` | Hora, UTC, e ID de la solicitud, que también está en la respuesta |
| `who` | Tipo (`user` o `token`), ID y nombre, y en `token` el token que usó una persona. Un token que no es válido nunca se escribe, ni en parte. Un nombre que se escribió para iniciar sesión solo queda cuando hay una cuenta con él |
| `from`, `client` | Dirección del cliente, y su navegador o programa |
| `object` | La consulta con su rango, la búsqueda guardada, el texto de una búsqueda profunda, o la llamada. De la lista de hallazgos, también el estado, la regla y la severidad; de un reconocimiento, la llamada y la regla, no la nota |
| `result`, `code`, `calls` | `ok`, `partial`, `refused` o `error`, con el código AZ, y cuántas llamadas se devolvieron |
| `prev_sha256` | SHA-256 del registro anterior |

**Contiene los números que se buscaron.** Dé acceso a él como lo daría a las llamadas. Los respaldos lo incluyen.
