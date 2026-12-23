---
title: Archivo en S3
section: 7
status: complete
source_sha256: f9c5919fb99d6651b18d1059fee915b815ce921c0a8e8c0ce4f9dc9572d764b6
---

# Archivo en S3

Aztarn puede subir cada día completo a un bucket compatible con S3, como archivos Parquet que otros programas pueden leer. El archivo está desactivado por defecto, y no se envía nada a ningún lado hasta que usted lo habilite.

## Preparar el bucket

1. Cree un bucket que no sea público. Los archivos contienen números de teléfono, direcciones y mensajes SIP.
2. Cree credenciales que solo puedan escribir debajo del prefijo:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [{
       "Effect": "Allow",
       "Action": ["s3:PutObject", "s3:AbortMultipartUpload"],
       "Resource": "arn:aws:s3:::example-archive/aztarn/*"
     }]
   }
   ```

   Agregue `s3:PutObjectTagging` si usa `object_tags`. Aztarn nunca lista ni borra, y no necesita permiso para hacerlo.

3. Agregue una regla de ciclo de vida que quite las subidas sin terminar, que puede dejar una conexión cortada, y otra que borre o mueva los días viejos si lo desea:

   ```json
   {
     "Rules": [
       {"ID": "unfinished", "Status": "Enabled", "Filter": {"Prefix": "aztarn/"},
        "AbortIncompleteMultipartUpload": {"DaysAfterInitiation": 3}},
       {"ID": "expire", "Status": "Enabled", "Filter": {"Prefix": "aztarn/v1/"},
        "Expiration": {"Days": 730}}
     ]
   }
   ```

## Habilitarlo

```yaml
storage:
  archive:
    enabled: true
    endpoint: https://s3.example.com
    region: eu-example-1
    bucket: example-archive
    prefix: aztarn
    access_key_file: /etc/aztarn/s3-access-key
    secret_key_file: /etc/aztarn/s3-secret-key
```

Recargue el colector. El próximo mantenimiento diario sube todos los días completos que siguen guardados, del más antiguo al más nuevo. Para empezar de inmediato con una credencial de mantenimiento aparte, ejecute `aztarn storage maintain`.

- **`path_style: true`** lo necesitan los servicios que no usan el bucket como nombre de host.
- **`types`** elige qué se sube: por defecto `calls`, `details` y `minute_aggregates`.
- **`before_drop`** (activado por defecto) conserva un día, aun pasada su retención, hasta que su subida esté confirmada. Por eso, subidas que fallan durante semanas llenan el disco; el estado muestra cuántos días esperan, y se registra AZ-1213 por cada uno que falla.
- **`object_tags`** pone etiquetas, para reglas de ciclo de vida que eligen por etiqueta.
- **Memoria**: unos 32 MiB de partes de subida y un grupo de filas. Con `spool_dir`, las partes esperan en ese directorio.

`collector_archive_pending_age_seconds` es la antigüedad del día completo más viejo que no se subió; ponga una alerta sobre ella si depende del archivo.

## Qué hay en el bucket

```text
aztarn/v1/calls/day=2026-12-20/part-0000.parquet
aztarn/v1/details/day=2026-12-20/part-0000.parquet
aztarn/v1/additions/day=2026-12-20/part-0000.parquet
aztarn/v1/minute_aggregates/day=2026-12-20/part-0000.parquet
aztarn/v1/manifest/day=2026-12-20.json
aztarn/v1/schema/call.v1.proto
```

- El manifiesto se escribe al final. **Un día sin manifiesto no está completo**: no lo lea.
- Tiene la cantidad de filas, y el tamaño y el SHA-256 de cada archivo.
- Un tipo sin filas ese día no tiene archivos.
- Las horas son UTC, las direcciones son texto, y un valor ausente es nulo.
- `details` y `additions` contienen los mensajes SIP y las mediciones de una llamada como un mensaje Protobuf, descrito por `call.v1.proto`. No hace falta ninguna clave ni diccionario de Aztarn.

La disposición es un formato público. Un cambio que impida funcionar a los lectores usa otro directorio que `v1`.

## Consultarlo con otro programa

Sirve cualquier motor que lea Parquet. Con DuckDB, por ejemplo, llamadas por día y estado final:

```sql
SELECT day, final_status, count(*) AS calls
FROM read_parquet('s3://example-archive/aztarn/v1/calls/day=*/*.parquet', hive_partitioning = true)
WHERE day BETWEEN '2026-12-01' AND '2026-12-31'
GROUP BY day, final_status
ORDER BY day, calls DESC;
```

La condición sobre `day` evita que el motor lea los otros días. El programa necesita credenciales que puedan leer y listar; use otras que las de Aztarn.

## Traer un día de vuelta

Para volver a ver en Aztarn un día archivado, con sus escaleras, cárguelo por un tiempo. Esto necesita credenciales que puedan leer (`s3:GetObject`), que el archivo diario no usa:

```yaml
storage:
  archive:
    read_access_key_file: /etc/aztarn/s3-read-access-key
    read_secret_key_file: /etc/aztarn/s3-read-secret-key
```

```bash
sudo aztarn storage rehydrate 2026-11-03
sudo aztarn storage rehydrate 2026-11-03 --types calls,details --ttl 48h
```

- Funciona mientras el colector está en marcha, con PostgreSQL y con SQLite.
- Cada archivo se compara con el manifiesto, y las filas cargadas con la suma de verificación hecha al subirlas. No puede leerse nada antes de que pasen todas las comprobaciones.
- Los tipos que siguen guardados quedan como están; solo se cargan los que faltan.
- El día se elimina otra vez después de `--ttl`, por defecto `storage.retention.rehydrated` (7 días).
- Primero se escribe en los [archivos de auditoría](../security/audit-log.md).

| Código de salida | Significado |
|---|---|
| 0 | El día puede leerse |
| 1 | No se pudo cargar; un archivo alterado es AZ-1231 |
| 8 | El día no está en el archivo, o no hay credenciales de lectura (AZ-1230) |
| 9 | No se pudo escribir el registro de auditoría; no se hizo nada |
| 11 | No hay espacio suficiente (AZ-1232): elija menos tipos |

Puede dejar las credenciales de lectura fuera del equipo y poner los archivos ahí solo durante el comando.
