---
title: Diagnóstico del almacenamiento
section: 8
status: complete
source_sha256: e172a4618afea55faeb3901fbd32e93036dc2333f69ae72afd5dfd92b814689e
---

# Diagnóstico del almacenamiento

Empiece por estos tres:

```bash
sudo aztarn storage check
sudo aztarn collector status
journalctl -u aztarn-collector --since "1 hour ago" | grep AZ-12
```

`storage check` se conecta como lo hace el colector y funciona también mientras está detenido. Sus mensajes nombran el rol, el equipo y el motivo, nunca una contraseña.

## El colector no inicia

| Código | Qué se encontró | Qué hacer |
|---|---|---|
| AZ-1201 | El almacenamiento no responde o no puede usarse | Lea el motivo en el mensaje: sin conexión, una contraseña rechazada, un equipo sin `sslmode=verify-full`, o un directorio de datos que falta o tiene otro modo que 0700. El servicio lo intenta de nuevo solo |
| AZ-1202 | El esquema es más nuevo que el binario | Aquí se ejecutó una versión más nueva. Instálela otra vez, o vea [Volver a la versión anterior](upgrade.md#volver-a-la-versión-anterior) |
| AZ-1203 | Hay migraciones pendientes y el servicio no puede aplicarlas | Ejecute `aztarn storage maintain` con la credencial de mantenimiento |
| AZ-1204 | Otro colector escribe en este almacenamiento | Detenga el otro. Después de una conexión perdida, la base puede tardar hasta un minuto en notar que la sesión anterior terminó |
| AZ-1205 | Los permisos de un rol son distintos | El mensaje los lista. Ejecute el script de [Restablecer los permisos](../installation/database.md#restablecer-los-permisos) |
| AZ-1206 | Falló una migración | No se aplicó nada de ella. El mensaje tiene la causa, a menudo un disco lleno o un bloqueo de una consulta larga |

## No se guardan llamadas

| Código o señal | Qué se encontró | Qué hacer |
|---|---|---|
| AZ-1210 | La escritura está en pausa: el espacio libre o el tamaño guardado llegó a su límite | Libere espacio, o acorte una retención y recargue. La escritura se reanuda en menos de un minuto. Vea [El límite de disco](../administration/retention.md#el-límite-de-disco) |
| AZ-1210 con el motivo `not_measured` | No puede medirse ningún límite, así que nada protegería el disco | Compruebe que el usuario del servicio pueda ver `storage.disk.path` |
| AZ-1160 | La base no responde; las llamadas esperan en la cola de escritura | Mire la base de datos. Las llamadas se guardan una sola vez cuando vuelve |
| AZ-1161 | La cola de escritura se llenó y se descartaron los registros más antiguos | `collector_drops_total` tiene el número. Compare `collector_write_seconds` con las llamadas por segundo; suba `writeq.max_bytes` para interrupciones más largas |
| `collector_storage_redirected_total` crece | Hay llamadas guardadas bajo otro día que aquel en que empezaron | Con `implausible_time`, mire el reloj del nodo. Los otros motivos son llamadas que llegaron muy tarde |

## No se preparan, eliminan o archivan días

| Código | Qué se encontró | Qué hacer |
|---|---|---|
| AZ-1211 | Hay menos de 2 días próximos preparados | Compruebe la credencial de mantenimiento, o el timer de `aztarn storage maintain`. Sin un día preparado, sus llamadas no pueden guardarse |
| AZ-1212 | Falló un paso; el mensaje lo nombra, con el día | La próxima ejecución lo intenta de nuevo. Si se repite, busque una consulta abierta desde hace horas: un día no puede eliminarse mientras se lee |
| AZ-1213 | Falló la subida de un día | El log tiene la respuesta del servicio: `AccessDenied` es un permiso que falta, `SignatureDoesNotMatch` una clave incorrecta o un reloj con minutos de diferencia. El día sigue guardado y se intenta de nuevo |
| AZ-1214 | Un día se eliminó antes de su retención | La eliminación anticipada está activada y se llegó al límite de disco. Acorte la retención o agregue disco |
| AZ-1215 | Un día se eliminó sin una subida confirmada | `storage.archive.before_drop` está desactivado. Actívelo para conservar los días hasta que se suban |
| AZ-1216 | El mantenimiento está atrasado | El timer del comando aparte no corre o falla: `systemctl status aztarn-maintain.service` |

`aztarn storage days` muestra el estado de cada día. Los días "en espera" pasaron su retención y esperan su subida.

## Una llamada se abre sin sus mensajes

| Qué se ve | Significado |
|---|---|
| Detalle vencido | La retención de `details` terminó antes que la de `calls`. Si el día se archivó, [tráigalo de vuelta](../administration/archive.md#traer-un-día-de-vuelta) |
| Detalle no guardado por su tamaño | La llamada tenía más de 16 MiB de detalle comprimido; `collector_drops_total{reason="detail_too_large"}` las cuenta |
| AZ-1220 | El detalle está dañado, o lo escribió una versión más nueva. El resumen se abre igual |

## Archivo, respaldo y restauración

| Código | Qué se encontró | Qué hacer |
|---|---|---|
| AZ-1230 | El día no está en el archivo, o no hay credenciales para leerlo | Compruebe el día con `aztarn storage days`, y las claves `read_*` de `storage.archive` |
| AZ-1231 | Un archivo guardado no coincide con su manifiesto | No se cargó nada. Si el bucket conserva versiones, restaure la anterior |
| AZ-1232 | No hay espacio suficiente para traer el día de vuelta | Libere espacio, o elija menos tipos con `--types` |
| AZ-1240 | El respaldo no pudo completarse | No quedó ningún archivo. A menudo el destino está lleno, o falta la credencial de mantenimiento |
| AZ-1241 | El destino de la restauración tiene datos | Use una instalación vacía, o `--replace` |
| AZ-1242 | El respaldo está dañado o incompleto, o la clave no corresponde | No se cambió nada. Pruebe la clave correcta, y después otra copia |
| AZ-1243 | El respaldo es de una versión más nueva | Restaure con esa versión o una posterior |

## Las lecturas son lentas o terminan por tiempo

Una lectura termina después de `storage.read_timeout` (5 s). Compare `collector_storage_read_seconds` con la carga del disco, y vea [Ajuste de la base de datos](database-tuning.md).
