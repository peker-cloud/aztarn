---
title: Retención y archivo
section: 7
status: complete
source_sha256: 89cd6c74761b4c5631b32483890ede11d99ee6f3d7673d9988a9231e736ee1b5
---

# Retención y archivo

Aztarn conserva cada tipo de dato durante su propio tiempo y después elimina días completos. Eliminar un día descarta una tabla, o borra un archivo con SQLite; no borra filas una por una, así que casi no cuesta nada.

## Cuánto se conserva cada tipo

| Dato | Clave bajo `storage.retention` | Por defecto | Autónomo |
|---|---|---|---|
| Resúmenes de llamadas: una fila por llamada, lo que usa una búsqueda | `calls` | 30 d | 7 d |
| Detalles de llamadas: mensajes SIP, mediciones RTP y RTCP | `details` | 15 d | 7 d |
| Cantidades de llamadas por minuto | `minute_aggregates` | 396 d | 90 d |
| Calidad y llamadas en curso, por minuto | `quality_minute` | 30 d | 30 d |
| Lo mismo por cuarto de hora | `minute_aggregates` | 396 d | 90 d |
| Cantidades de mensajes fuera de llamadas | `non_invite_aggregates` | 7 d | 7 d |
| Transacciones fuera de llamadas, guardadas completas | `non_invite_tx` | 3 d | 3 d |
| Días traídos de vuelta del archivo | `rehydrated` | 7 d | 7 d |

```yaml
storage:
  retention:
    calls: 60d
    details: 10d
```

- Cuando termina `details`, la llamada sigue apareciendo con su resumen, e indica que su detalle venció.
- `details` no puede ser mayor que `calls`.
- Los días son días UTC. Una llamada pertenece al día en que empezó.
- Un día se elimina solo cuando está **completo**: ninguna llamada que empezó en él puede cerrarse todavía. Eso es unas 25 horas después de su fin, así que con una retención de 1 día los datos quedan un poco más.
- `storage.retention.audit` es cuánto se conserva el [registro administrativo](../security/audit-log.md#cuánto-se-conservan).

Cambie las claves y recargue con `systemctl reload aztarn-collector`. **Una retención más corta elimina de inmediato los días vencidos.** El cambio se escribe primero en los [archivos de auditoría](../security/audit-log.md); si eso falla, la recarga se rechaza.

## Ver qué está guardado

```bash
sudo aztarn storage days
sudo aztarn storage days --json
```

Lista cada día y tipo con su estado, filas, tamaño y archivo. `aztarn collector status` tiene el resumen.

| Estado | Significado |
|---|---|
| `prepared` | Un día próximo, listo para recibir llamadas |
| `open` | Todavía se guardan llamadas de este día |
| `complete` | Ya no pueden llegar llamadas; el próximo mantenimiento lo congela |
| `frozen` | El día ya no cambia, y sus filas están contadas |
| `archived` | Su subida está confirmada |
| `dropped` | Ya no está. La entrada queda 13 meses, para distinguir "venció" de "nunca se guardó" |

## Mantenimiento

El servicio prepara los próximos 7 días y elimina lo vencido, cada 10 minutos cuando hay algo pendiente. A la hora de `storage.maintenance.at` (03:30, hora local) también congela los días completos y los sube si el [archivo](archive.md) está habilitado. Elija una hora con pocas llamadas.

El mismo trabajo puede hacerlo un comando aparte con otro usuario, para que el servicio no tenga permiso de borrar: vea [Mantener la credencial de mantenimiento fuera del servicio](../installation/database.md#mantener-la-credencial-de-mantenimiento-fuera-del-servicio).

```bash
aztarn storage maintain --maintenance-dsn-file /etc/aztarn-maintain/dsn
```

Termina con 0 cuando hizo todo lo pendiente, con 1 cuando falló un paso (la próxima ejecución lo intenta de nuevo), y con 10 cuando hay otra ejecución en curso. Con SQLite el servicio siempre hace su propio mantenimiento, y el comando funciona solo mientras está detenido.

## El límite de disco

Aztarn deja de guardar llamadas antes de que el disco se llene. Con PostgreSQL uno de estos límites es obligatorio; con SQLite siempre se vigila el volumen del directorio de datos:

| Clave | Límite |
|---|---|
| `storage.disk.path` con `storage.disk.min_free_pct` (10) | Espacio libre del volumen que contiene esa ruta |
| `storage.disk.max_bytes` | Tamaño de los datos guardados, para una base en otro equipo |

Al llegar al límite, la escritura se pausa y se registra AZ-1210 con el valor medido y el límite. Las llamadas en vivo continúan, y las cerradas esperan en la cola de escritura. Cuando la cola se llena, las más antiguas se descartan y se cuentan. La escritura se reanuda sola en menos de un minuto cuando hay espacio.

Para hacer espacio, acorte una retención y recargue.

### Eliminación anticipada

Con `storage.disk.early_drop: true`, al llegar al límite se elimina el día más antiguo en lugar de pausar: primero los detalles, después los resúmenes, hasta que haya espacio o queden solo `storage.disk.early_drop_min_days` (3). Cada eliminación se registra (AZ-1214). Está desactivada por defecto, porque quita datos antes del tiempo que usted configuró.

Si el archivo está habilitado, un día que todavía no se subió tampoco se elimina de forma anticipada.

## Conservar más que la retención

- El [archivo](archive.md) sube los días completos a un bucket compatible con S3, y puede traer uno de vuelta.
- [`aztarn backup --with-calls`](../operations/backup-and-restore.md) copia todo lo guardado en ese momento.
