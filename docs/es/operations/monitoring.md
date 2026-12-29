---
title: Monitoreo del propio Aztarn
section: 8
status: complete
source_sha256: 5c94ed48ff99a5ac934edaf87c933ffa9a6788b4d50783bdd32cb66760ac9572
---

# Monitoreo del propio Aztarn

El colector publica sus propias mediciones en `observe.listen`, por defecto `127.0.0.1:9062`, sin autenticación: `/healthz`, `/readyz` y `/metrics`. Desde otro equipo, los nombres de las troncales y los tenants necesitan un [token](../integrations/prometheus-grafana.md#prometheus-en-otro-equipo). [Diagnóstico del colector](collector-troubleshooting.md#no-está-listo) explica cada condición de `/readyz`, y la [referencia de métricas](../reference/metrics.md) lista todas las métricas. Los [tableros para Grafana](dashboards.md) las dibujan, y las [alertas sobre Aztarn](../administration/alerts.md#comience-por-las-alertas-sobre-aztarn) vigilan las más importantes sin otra herramienta.

## Saber que funciona

El colector no puede informar que se detuvo, así que otra herramienta tiene que notarlo. Basta con una de estas:

- **Prometheus**: una regla sobre `up{job="aztarn"} == 0`. La [página de Prometheus](../integrations/prometheus-grafana.md#reglas-de-alerta-de-prometheus) la tiene completa.
- **Zabbix**: habilite el disparador de la plantilla que indica que no llegó ningún valor durante 5 minutos. Consulte [Zabbix](../integrations/alerting.md#zabbix).
- **Alertmanager o un webhook**: con `running_signal: true` en el destino, recibe una señal cada minuto. En Alertmanager es la alerta `AztarnRunning` con `severity="none"`. Envíela a un servicio que le avise cuando una señal deja de llegar, y no a personas:

  ```yaml
  alerts:
    destinations:
      - name: watchdog
        kind: webhook
        url: https://watchdog.example.com/aztarn
        secret_file: /etc/aztarn/watchdog.secret
        running_signal: true
  ```

- **Un control del equipo**: `curl -fsS http://127.0.0.1:9062/healthz` termina con un error cuando el colector no responde.

Esto indica que el proceso funciona. Si llegan llamadas es otra pregunta: la responde la alerta **Nodo sin datos**.

## Las alertas

```bash
curl -s http://127.0.0.1:9062/metrics | grep collector_alert
```

| Métrica | Qué indica |
|---|---|
| `collector_alert_rules` | Reglas por estado. Las `not_evaluated` tienen su motivo en **Reglas de alerta** |
| `collector_alerts_active` | Alertas activas, por severidad y si las cubre un silencio |
| `collector_alert_evaluation_seconds` | Tiempo de una evaluación de todas las reglas |
| `collector_alert_evaluations_skipped_total` | Evaluaciones que no se hicieron porque la anterior no había terminado |
| `collector_alert_bytes` | Memoria de las reglas, hasta `alerts.max_bytes` |
| `collector_alert_destination_up` | 0 mientras un destino no responde |
| `collector_alert_deliveries_total` | Intentos por destino y resultado: `delivered`, `failed` o `refused` |
| `collector_alert_queue`, `collector_alert_dropped_total` | Lo que espera por cada destino, y lo que se descartó |
| `collector_metrics_series`, `collector_metrics_folded_total` | Series que se publican ahora, y nombres nuevos que se contaron en `other` por `observe.max_series` |

Las que tienen el nombre de un destino se muestran solo a quien puede ver los nombres.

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

Ninguna métrica tiene un número, el nombre de una persona ni un Call-ID. Las llamadas de cada troncal, nodo y tenant están en las métricas que comienzan con `aztarn_`: consulte [Prometheus y Grafana](../integrations/prometheus-grafana.md).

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
