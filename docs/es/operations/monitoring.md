---
title: Monitoreo del propio Aztarn
section: 8
status: stub
source_sha256: 4048289653234f16f5e47a3e1418d94af33c798eceaf9462490a10248fec63cd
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
| `collector_access_log_records_total` | Registros del registro de accesos. Cuando crece `failed`, se están rechazando búsquedas |
| `collector_access_log_deleted_total` | Archivos borrados. Con la razón del tamaño, se perdieron registros antes de su retención |

## La interfaz web

```bash
curl -s http://127.0.0.1:9062/metrics | grep collector_ui_
```

| Métrica | Qué dice |
|---|---|
| `collector_ui_request_seconds` | Tiempo de respuesta, por página |
| `collector_ui_requests_total` | Páginas por estado. Un estado de 500 o más tiene su causa en el log, con el número de la solicitud |
| `collector_ui_sessions` | Sesiones abiertas; `kind="monitoring"` son las pantallas de monitoreo |
| `collector_ui_sign_ins_total` | Intentos de inicio de sesión, por resultado. Los que se rechazaron están también en el [registro de accesos](../security/audit-log.md#registro-de-accesos), con su dirección |
| `collector_ui_sessions_ended_total` | Por qué terminaron las sesiones: las cerró la persona, nadie las usó, llegaron a su tiempo máximo, terminaron con su token o su cuenta, por un cambio de contraseña o de segundo factor, o por el límite |
| `collector_ui_panels`, `collector_ui_boards` | Paneles en vivo abiertos, y los tableros que los preparan. Los paneles con el mismo filtro y los mismos nodos comparten un tablero, así que el segundo número es lo que cuesta |
| `collector_ui_board_seconds` | Tiempo para preparar una actualización de un tablero |

| `collector_sign_ins_total` | Ingresos con una cuenta, por método (contraseña, `oidc`, `ldap`) y resultado. Muchos `refused` pueden ser alguien que prueba contraseñas |
| `collector_users` | Cuentas por estado |
| `collector_sso_up` | 1 mientras un proveedor responde. Una alerta en 0 avisa que las personas de la organización no pueden ingresar; las cuentas locales sí pueden |

`aztarn collector status` también muestra las sesiones abiertas. La pantalla **Sistema** tiene el estado del colector para quien puede verlo: vea [Nodos y enrolamiento](../administration/nodes.md#el-estado-del-sistema).

## El análisis de las llamadas

```bash
curl -s http://127.0.0.1:9062/metrics | grep -E 'collector_(analysis|findings|series|quality|definitions)_'
```

| Métrica | Qué dice |
|---|---|
| `collector_analysis_seconds` | Tiempo para analizar una llamada. `when="close"` es al terminar, y `live` mientras está en curso |
| `collector_analysis_outcomes_total` | Reglas por resultado: un hallazgo, nada encontrado, o no evaluada |
| `collector_analysis_not_evaluated_total` | Por qué no se evaluaron reglas, por ejemplo porque no se capturó audio. Muchas con la misma razón indican lo que los nodos no ven |
| `collector_findings_total` | Hallazgos guardados, por regla y severidad |
| `collector_analysis_live_paused` | 1 mientras no se analizan las llamadas en curso, porque la cola de escritura se está llenando. Se analizan al terminar |
| `collector_series_bytes`, `collector_series_refused_total` | Memoria de la pérdida y el jitter a lo largo del tiempo de los flujos en curso, y los flujos que no los tienen porque se alcanzó `analysis.series_max_bytes` |
| `collector_quality_keys`, `collector_quality_folded_total` | Combinaciones de nodo, troncal y destino en el minuto actual, y cuántas se juntaron en `other` por `limits.quality_keys` |
| `collector_definitions_version` | Versión de las troncales y reglas en uso. 0 son los valores por defecto |

Ninguna métrica tiene un número, un nombre ni un Call-ID. Las troncales tampoco son etiquetas; sus valores están en [Calidad](../user-guide/quality.md) y en la [API](../integrations/api-guide.md#calidad-y-hallazgos).

## Los legs de las llamadas

```bash
curl -s http://127.0.0.1:9062/metrics | grep -E 'collector_(links|correlation|platform|pairs)_'
```

| Métrica | Qué dice |
|---|---|
| `collector_links_total` | Vínculos encontrados, por método |
| `collector_links_withdrawn_total`, `collector_links_rejected_total` | Vínculos retirados porque el valor de un encabezado era compartido, y los que las personas rechazaron |
| `collector_links_pending` | Vínculos probables de las últimas 24 horas sin revisar, contados cada 5 minutos |
| `collector_correlation_not_evaluated_total` | Legs que un método no pudo comparar, por motivo. Muchos `transcoded` o `encrypted` significan que solo un [identificador](../administration/correlation-settings.md#que-la-pbx-lleve-un-identificador) puede unir esas llamadas |
| `collector_correlation_seconds` | Tiempo de comparar un leg |
| `collector_correlation_bytes`, `collector_correlation_legs` | Memoria en uso, y los legs que hay en ella |
| `collector_correlation_dropped_total` | Lo que no se comparó, porque se alcanzó la cola u otro límite. Las llamadas se guardan igual |
| `collector_correlation_values_set_aside` | Valores de encabezados que no se usan |
| `collector_platform_up`, `collector_platform_last_event_seconds` | Si cada plataforma está conectada, y el tiempo desde su último evento |
| `collector_platform_errors_total` | Errores de cada plataforma, por motivo |
| `collector_pairs_total` | Pares de Call-ID de otros programas, por resultado |

Ninguna métrica tiene un número, un Call-ID ni el valor de un encabezado.

## Conteos por nodo

Los conteos por minuto de `/aggregates/calls` cuentan cada llamada una vez, en el nodo que la observó **primero**. Una búsqueda por nodo encuentra todas las llamadas que ese nodo observó. Con dos nodos en el camino de las mismas llamadas, el segundo muestra entonces menos llamadas en los conteos que en una búsqueda. La respuesta lo dice con `counted_by`. Compare los conteos de un nodo a lo largo del tiempo, y use una búsqueda para saber qué observó un nodo.
