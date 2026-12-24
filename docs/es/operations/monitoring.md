---
title: Monitoreo del propio Aztarn
section: 8
status: stub
source_sha256: 3d37d194d447c68d901487d4840346e7b40151537754acdf9911d2db100b6912
---

# Monitoreo del propio Aztarn

El colector publica sus propias mediciones en `observe.listen`, por defecto `127.0.0.1:9062`, sin autenticación: `/healthz`, `/readyz` y `/metrics`. [Diagnóstico del colector](collector-troubleshooting.md#no-está-listo) explica cada condición de `/readyz`, y la [referencia de métricas](../reference/metrics.md) lista todas las métricas. Los tableros y las reglas de alerta se escriben con la especificación 009.

## La API y las búsquedas

```bash
curl -s http://127.0.0.1:9062/metrics | grep -E 'collector_(api|search|deep_search|access_log)_'
```

| Métrica | Qué dice |
|---|---|
| `collector_search_seconds` | Tiempo de las búsquedas. `kind="indexed"` son las que guía un índice |
| `collector_search_total` | Búsquedas por resultado. `partial` llegó al límite de tiempo o perdió un día mientras leía; `refused` tenía una consulta no válida, o encontró el límite de búsquedas simultáneas |
| `collector_api_request_seconds` | Tiempo de respuesta, por endpoint |
| `collector_api_refused_total` | Solicitudes rechazadas: `unauthenticated`, `permission`, `scope`, `rate`, `streams`, `connections`, `size`, `site` (un cambio enviado desde otro sitio) y `monitoring` (no disponible para una pantalla de monitoreo) |
| `collector_api_certificate_expiry_timestamp_seconds` | Fin del certificado |
| `collector_deep_search_jobs`, `collector_deep_search_busy_seconds_total` | Búsquedas profundas por estado, y el tiempo de procesador que usaron |
| `collector_access_log_records_total` | Registros del registro de acceso. Cuando crece `failed`, se están rechazando búsquedas |
| `collector_access_log_deleted_total` | Archivos borrados. Con la razón del tamaño, se perdieron registros antes de su retención |

## Conteos por nodo

Los conteos por minuto de `/aggregates/calls` cuentan cada llamada una vez, en el nodo que la observó **primero**. Una búsqueda por nodo encuentra todas las llamadas que ese nodo observó. Con dos nodos en el camino de las mismas llamadas, el segundo muestra entonces menos llamadas en los conteos que en una búsqueda. La respuesta lo dice con `counted_by`. Compare los conteos de un nodo a lo largo del tiempo, y use una búsqueda para saber qué observó un nodo.
