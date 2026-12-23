---
title: Registro de auditoría
section: 9
status: complete
source_sha256: ab8e210dbf1c682ba9471431ff6cf01a0af328b521dae76549ac347f70df6d92
---

# Registro de auditoría

El colector escribe un registro de cada acción que cambia quién puede conectarse o qué datos se conservan. Los registros están en archivos de su directorio de estado, para que existan también cuando la base de datos no responde. El registro de auditoría de los usuarios y de lo que consultaron se agrega con la especificación 008.

## Qué se registra

| `action` | Cuándo | `target` |
|---|---|---|
| `token_create` | Se creó un token de enrolamiento | El ID del token, nunca su secreto |
| `agent_revoke` | Se revocó un agente | El ID del nodo |
| `config_reload` | Se volvió a leer la configuración. `changes` lista cada retención que cambió, con su valor anterior y el nuevo | El archivo de configuración |
| `storage_rehydrate` | Se trajo un día de vuelta del archivo | El día |
| `storage_restore` | Se restauró un respaldo | El almacenamiento y la hora del respaldo |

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
| `actor` | ID y nombre de usuario del proceso que lo pidió |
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

El registro de acceso de la API, que dice quién buscó y leyó llamadas, se conserva de la misma forma como `access-replaced-TIME`. Nada borra estos directorios: elimínelos cuando sus propias reglas lo permitan, porque el registro de acceso contiene números.
