---
title: Ajuste de la base de datos para equipos pequeños
section: 8
status: complete
source_sha256: 65c27dc29f5f6b4b98bacebb98c4356f8184ab779448bd736e317c6aa7956b74
---

# Ajuste de la base de datos para equipos pequeños

PostgreSQL funciona con su configuración por defecto: los números de [Planificación de capacidad](capacity.md) se midieron con ella. Esta página lista lo que ayuda en un equipo de 2 vCPU y 4 GB que además ejecuta el colector.

## Valores iniciales

Estos valores salen de cómo Aztarn usa la base: una conexión que agrega lotes, pocas lecturas, y días que no cambian más una vez completos. Son un punto de partida, no una medición; compare `collector_write_seconds` antes y después.

```ini
# /etc/postgresql/17/main/conf.d/aztarn.conf
shared_buffers = 512MB
effective_cache_size = 2GB
maintenance_work_mem = 128MB
max_connections = 30

checkpoint_timeout = 30min
max_wal_size = 4GB
wal_compression = on

random_page_cost = 1.1
jit = off
```

| Parámetro | Por qué |
|---|---|
| `shared_buffers`, `effective_cache_size` | Dejan memoria para el colector, cuya unidad tiene su propio límite |
| `maintenance_work_mem` | Se usa al congelar un día, una sola vez |
| `max_connections` | El colector usa 7 como máximo, o 10 si `deep_search.cpu_cores` es mayor que uno; el resto es para usted y sus herramientas |
| `checkpoint_timeout`, `max_wal_size` | El parámetro de mayor efecto. Los números y las direcciones llegan en orden aleatorio, y después de cada checkpoint PostgreSQL escribe completa en el log de escritura anticipada cada página de índice que toca. Con 30 minutos en lugar de 5 esto ocurre seis veces menos. La estimación para un día completo de 2,4 millones de llamadas baja de 6 MB/s a 2 MB/s. El costo es una recuperación más larga después de una caída, y hasta `max_wal_size` más de disco |
| `wal_compression` | Achica esas páginas completas, por un poco de CPU |
| `random_page_cost` | Para discos SSD y NVMe. Deje el valor por defecto en discos rotativos |
| `jit` | Las lecturas aquí son cortas; compilarlas cuesta más de lo que ahorra |

`shared_buffers` y `max_connections` necesitan un reinicio de PostgreSQL.

## Lo que no hace falta configurar

- **Autovacuum** puede quedar con sus valores por defecto. Ninguna fila se modifica ni se borra, y cada día completo se congela una vez, a la hora de `storage.maintenance.at`. No lo desactive: protege las tablas operativas chicas y el día en curso.
- **`synchronous_commit`** lo define el colector para su propia conexión, con `storage.postgres.async_commit`. La base puede mantener `on` para todo lo demás.
- **`fsync` y `full_page_writes`** deben quedar activados. Sin ellos, un corte de energía puede dañar la base.
- **Los índices** son fijos. Un índice propio en `calls.call` hace más lenta cada escritura; use un [archivo](../administration/archive.md) para otras preguntas.

## El disco

- El log de escritura anticipada y las tablas comparten el volumen por defecto. `storage.disk.min_free_pct` debe dejar lugar para `max_wal_size`: el 10 % de un volumen de 60 GB alcanza.
- Los slots de replicación y los logs archivados que nadie lee retienen log de escritura anticipada para siempre. No forman parte de `collector_storage_bytes`; mire `pg_wal` si el espacio libre baja y el tamaño guardado no crece.

## Qué observar

| Medición | Significado |
|---|---|
| `collector_write_seconds` | Tiempo de un lote, con la red |
| `collector_write_queue_bytes` | Se mantiene cerca de 0. Si crece durante varios minutos, la base es más lenta que las llamadas que se cierran |
| `collector_storage_job_seconds{kind="freeze"}` | Duración del trabajo diario |
| `collector_storage_read_seconds` | Duración de las lecturas |
