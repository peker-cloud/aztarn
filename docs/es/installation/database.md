---
title: Base de datos
section: 4
status: complete
source_sha256: be8618b9972072cd132fb8ae55b3ab941ff3a8c3716ab40045b264f9476f2c69
---

# Base de datos

El colector guarda las llamadas cerradas en PostgreSQL 14 o más nuevo. No hace falta ninguna extensión. Para un solo equipo chico sin servidor de base de datos, vea [Modo autónomo](standalone.md).

## Roles

Aztarn usa tres roles, para que la conexión que guarda llamadas no pueda borrarlas:

| Rol | Puede | Lo usa |
|---|---|---|
| `aztarn_writer` | Agregar datos de llamadas. No puede leerlos, cambiarlos ni borrarlos | La cola de escritura del colector |
| `aztarn_reader` | Leer | Las lecturas de llamadas guardadas |
| `aztarn_maintenance` | Es dueño de la base: migraciones, preparar y eliminar días, archivo, respaldo y restauración | El mantenimiento diario |

Créelos una vez, como superusuario, en `psql`:

```sql
CREATE ROLE aztarn_maintenance LOGIN;
CREATE ROLE aztarn_writer LOGIN;
CREATE ROLE aztarn_reader LOGIN;
CREATE DATABASE aztarn OWNER aztarn_maintenance ENCODING 'UTF8' TEMPLATE template0;
REVOKE ALL ON DATABASE aztarn FROM PUBLIC;
GRANT CONNECT ON DATABASE aztarn TO aztarn_writer, aztarn_reader;
```

Después asigne una contraseña a cada rol con `\password`, que no la deja en el historial ni en el log del servidor:

```text
\password aztarn_maintenance
\password aztarn_writer
\password aztarn_reader
```

Las tablas y los permisos sobre ellas los crean las migraciones, cuando el colector inicia por primera vez. Con otros nombres de rol, configure `storage.postgres.roles.writer` y `storage.postgres.roles.reader`.

## Credenciales

Cada rol tiene su propia cadena de conexión, en un archivo con modo 0600 que pertenece al usuario del servicio, o en una variable de entorno:

```yaml
storage:
  postgres:
    writer: {dsn_file: /etc/aztarn/db-writer}
    reader: {dsn_file: /etc/aztarn/db-reader}
    maintenance: {dsn_file: /etc/aztarn/db-maintenance}
  disk:
    path: /var/lib/postgresql
```

```text
postgres://aztarn_writer:PASSWORD@127.0.0.1:5432/aztarn
```

Los archivos se leen de nuevo en cada conexión nueva, así que una contraseña puede cambiarse sin reiniciar. Las cadenas de conexión no aparecen en el log, el estado ni el paquete de diagnóstico.

`storage.disk.path` es cualquier ruta en el volumen de la base de datos que el colector pueda ver. Si la base está en otro equipo, configure `storage.disk.max_bytes` en su lugar. Una de las dos es obligatoria; vea [Retención y archivo](../administration/retention.md#el-límite-de-disco).

## Comprobar la conexión

```bash
sudo aztarn storage check
```

Se conecta con cada rol y compara sus permisos con los esperados, muestra la versión del esquema y los límites del disco. Termina con 0 cuando todas las comprobaciones pasaron.

## Una base de datos en otro equipo

- La conexión debe estar cifrada y verificar el servidor: agregue `sslmode=verify-full` y, con una autoridad privada, `sslrootcert=/etc/aztarn/db-ca.pem`. Sin eso la configuración se rechaza. `storage.postgres.allow_insecure_tls: true` acepta la conexión de todos modos; úselo solo en una red de confianza.
- Configure `storage.disk.max_bytes`, porque el colector no puede medir el espacio libre de ese equipo.
- Conéctese directamente, o a través de un pooler en modo de *sesión*. Un pooler en **modo de transacción no funciona** para la escritura: el bloqueo que impide un segundo colector pertenece a su sesión.
- El colector usa una conexión para escribir, hasta `storage.postgres.reader_connections` (4) para leer, y una para el mantenimiento mientras trabaja. Mientras trabaja una [búsqueda profunda](../user-guide/deep-search.md) usa una más, o hasta cuatro si `deep_search.cpu_cores` es mayor que uno.

## Mantener la credencial de mantenimiento fuera del servicio

Con las tres credenciales, el servicio hace su propio mantenimiento. Si un colector tomado por un atacante no debe poder borrar el historial, deje `storage.postgres.maintenance` fuera de su configuración y ejecute el mantenimiento con otro usuario:

```ini
# /etc/systemd/system/aztarn-maintain.service
[Unit]
Description=Aztarn storage maintenance
After=network-online.target

[Service]
Type=oneshot
User=aztarn-maintain
ExecStart=/usr/local/bin/aztarn storage maintain --config /etc/aztarn/collector.yaml --maintenance-dsn-file /etc/aztarn-maintain/dsn
NoNewPrivileges=true
```

```ini
# /etc/systemd/system/aztarn-maintain.timer
[Unit]
Description=Aztarn storage maintenance

[Timer]
OnCalendar=*-*-* 03:30
Persistent=true

[Install]
WantedBy=timers.target
```

- El usuario del timer debe poder leer la configuración y, con el archivo habilitado, también sus credenciales.
- Ejecútelo una vez antes del primer inicio: hasta entonces el colector se detiene con AZ-1203, porque las tablas no existen. Lo mismo vale después de una actualización con migraciones.
- El colector vigila el resultado. Si hay menos de 2 días preparados (AZ-1211), o un día vencido sigue ahí después de 48 horas (AZ-1216), registra un evento.
- La [eliminación anticipada](../administration/retention.md#eliminación-anticipada) ocurre entonces solo cuando corre el timer. Si la habilita, ejecute el timer cada hora (`OnCalendar=hourly`).

## Qué puede perderse en una caída

Por defecto un lote se confirma antes de que el servidor lo haya escrito en su disco (`storage.postgres.async_commit: true`):

| Qué se detiene | Qué se pierde |
|---|---|
| El colector, o su conexión | Nada de lo confirmado. Las llamadas en curso y las de la cola de escritura se pierden si el colector se mata; una detención normal las cierra y las guarda |
| El servidor de base de datos o su equipo, por una caída o un corte de energía | Hasta tres veces `wal_writer_delay` del servidor, 0,6 s por defecto |

La base queda consistente en todos los casos. Con `async_commit: false` cada lote espera al disco y no se pierde nada confirmado; cuesta una escritura forzada a disco por lote.

Mientras la base no responde, el colector sigue funcionando: las llamadas cerradas esperan en la cola de escritura (`writeq.max_bytes`) y se guardan una sola vez cuando vuelve.

## Restablecer los permisos

Si `aztarn storage check` informa una diferencia (AZ-1205), por ejemplo después de que alguien dio permisos a mano, conéctese a la base como `aztarn_maintenance` y ejecute:

```sql
GRANT USAGE ON SCHEMA calls, ops TO aztarn_writer, aztarn_reader;
REVOKE CREATE ON SCHEMA calls, ops FROM PUBLIC, aztarn_writer, aztarn_reader;
REVOKE ALL ON ALL TABLES IN SCHEMA calls, ops FROM PUBLIC, aztarn_writer, aztarn_reader;
GRANT INSERT ON calls.call, calls.call_detail, calls.call_addition, calls.minute_aggregate,
  calls.non_invite_aggregate, calls.non_invite_tx, calls.quality_minute, calls.quality_quarter,
  calls.finding_ack, calls.leg_link TO aztarn_writer;
GRANT SELECT ON ops.schema_version, ops.storage_day, ops.storage_job TO aztarn_writer;
GRANT UPDATE (min_start, max_start) ON ops.storage_day TO aztarn_writer;
GRANT SELECT ON calls.call, calls.call_detail, calls.call_addition, calls.minute_aggregate,
  calls.non_invite_aggregate, calls.non_invite_tx, calls.quality_minute, calls.quality_quarter,
  calls.finding_ack, calls.leg_link TO aztarn_reader;
GRANT SELECT ON ops.schema_version, ops.storage_day, ops.storage_job TO aztarn_reader;
```

## Vea también

- [Ajuste de la base de datos para equipos pequeños](../operations/database-tuning.md)
- [Respaldo y restauración](../operations/backup-and-restore.md)
- [Diagnóstico del almacenamiento](../operations/storage-troubleshooting.md)
