---
title: Límites del colector
section: 8
status: complete
source_sha256: bb9c5acfb716f0193c41bdaeef6bb91c570e892a05ac7478c8e8ab0b5ee99ed4
---

# Límites del colector

Cada tabla y cada cola del colector tiene un límite, así su memoria se mantiene acotada llegue lo que llegue. Cuando se alcanza un límite, el colector desaloja, rechaza o descarta, y cuenta lo que hizo. Los motivos de la tabla son etiquetas de `collector_drops_total`, o de `collector_hep_refused_total` los que comienzan con `hep_`.

| Límite | Por defecto | Clave | Al alcanzarse |
|---|---|---|---|
| Llamadas activas | 20.000 | `limits.active_calls` | Desaloja en el orden de abajo; `collector_evicted_total` |
| Saltos por llamada | 1.000 | `limits.hops_per_call` | Los mensajes siguientes se cuentan por método en la llamada (`hops_cap`) |
| SIP crudo por llamada | 1 MiB | `limits.raw_bytes_per_call` | Igual que los saltos |
| Flujos de media por llamada | 32 | `limits.flows_per_call` | `flows_cap` |
| Reportes RTCP por llamada | 2.000 | `limits.rtcp_per_call` | `rtcp_cap` |
| Diálogos por llamada | 16 | `limits.dialogs_per_call` | `dialogs_cap` |
| Observaciones por salto | 8 | fijo | `observations_cap` |
| Registros de cierre de diálogo por llamada | 64 | fijo | `closes_cap` |
| Huellas por llamada | 64 | fijo | `fingerprints_cap` |
| Correlación de legs | 64 MiB | `correlation.max_bytes` | Primero se olvidan las huellas más antiguas, después los legs que se cerraron primero (AZ-1614) |
| Legs que esperan ser comparados | 65.536 | `correlation.queue` | El leg no se compara en ese momento; `collector_correlation_dropped_total` |
| Legs de una llamada completa | 64 | fijo | Los legs siguientes no se vinculan |
| Candidatos de un leg para la similitud | 1.024 | fijo | El leg no se evalúa (`limit`). Hacen falta cientos de llamadas que empiecen o terminen en un host en 3 segundos |
| Valores de encabezados | 65.536 | fijo | Se olvida el que se vio hace más tiempo |
| Pares que esperan sus llamadas | 10.000 | fijo | La solicitud se rechaza (AZ-1604) |
| Longitud del Call-ID | 1.024 bytes | fijo | El mensaje se rechaza (`call_id_too_long`) |
| Bandeja de entrada por shard | 16.384 elementos | `assembly.inbox` | Los agentes y HEP sobre TCP esperan; HEP sobre UDP llena su cola |
| Cola HEP UDP | 65.536 paquetes | `hep.queue` | El paquete se descarta (`hep_queue_full`) |
| Tamaño de paquete HEP | 64 KiB | fijo | `hep_too_large` |
| Conexiones HEP | 256 | fijo | La conexión nueva se cierra (`hep_connection_limit`) |
| Conexiones de agentes | 2.000 | `agents.max_connections` | La conexión nueva se rechaza |
| Trama del agente | 4 MiB | fijo | La sesión se cierra con AZ-1022 |
| Cola de escritura | 256 MiB | `writeq.max_bytes` | Se descarta el registro más antiguo (`write_queue_full`, AZ-1161) |
| Índice de llamadas tardías | 200.000 llamadas | `limits.late_index` | Se desaloja la entrada más antigua; sus mensajes posteriores se descartan (`late_dropped`) |
| Claves de agregados por minuto | 100.000 | `limits.aggregate_keys` | Las claves siguientes se cuentan en `other` (`aggregate_keys_cap`) |
| Suscriptores en vivo | 256 | `live.max_subscribers` | El suscriptor nuevo se rechaza (AZ-1163) |
| Eventos por suscriptor | 8.192 | `live.ring` | Se descarta el más antiguo; un evento `gap` indica cuántos |
| Filas de una consulta en vivo | 1.000 | fijo | La respuesta indica que hay más |
| Eventos del colector | 1.000 | fijo | Se sobrescribe el más antiguo |
| Tokens sin usar | 1.000 | fijo | Un token nuevo se rechaza (AZ-1112) |
| Nodos con métricas propias | 1.000 | fijo | El resto se suma como `other` |
| Solicitud de administración | 64 KiB | fijo | La conexión se cierra |
| Archivos de auditoría | 256 MiB, y 365 días | `audit.max_bytes`, `storage.retention.audit` | Se borra el archivo más antiguo, y un registro lo dice (AZ-1722) |
| Registros que esperan al servidor syslog | 10.000 | fijo | Se descarta el más antiguo (`collector_audit_forward_dropped_total`); los archivos lo tienen |
| Cuentas | 2.000 | fijo | Una nueva se rechaza (AZ-1711) |
| Roles propios, asignaciones de grupos | 100, 500 | fijo | Uno nuevo se rechaza (AZ-1711) |
| Roles de una persona, y límites de cada clase | 16, 100 | fijo | El cambio se rechaza |
| Proveedores de inicio de sesión único | 8 | fijo | La configuración se rechaza |
| Reglas de alerta | 500, de ellas 50 habilitadas con una búsqueda | fijo | Se rechaza una nueva (AZ-1803) |
| Alertas activas de una regla | 100 | `alerts.max_per_rule` | Una alerta más indica cuántas faltan |
| Alertas activas en total | 2.000 | fijo | Lo mismo |
| Troncales, nodos, tenants o grupos de una regla | 1.000 | fijo | Los que llegan después son uno solo, `other` |
| Memoria de las reglas de alerta | 64 MiB | `alerts.max_bytes` | La regla se muestra como sin evaluar |
| Silencios vigentes o planificados | 1.000 | fijo | Se rechaza uno nuevo |
| Historial de alertas | 256 MiB, y 90 días | `alerts.history_max_bytes`, `storage.retention.alerts` | Se eliminan los días más antiguos |
| Destinos de alertas | 16 | fijo | Se rechaza la configuración |
| Notificaciones que esperan por un destino | 1.000 | fijo | Recibe el estado actual cuando responde; `collector_alert_dropped_total` |
| Series de las métricas de llamadas | 25.000 | `observe.max_series` | Los nombres nuevos se cuentan en `other` |
| Contraseñas que se verifican a la vez | 2 | fijo | Las siguientes esperan, y después de 5 segundos se rechazan (AZ-1702) |

## Desalojo en el límite de llamadas activas

Una llamada nueva en `limits.active_calls` desaloja otra, en este orden:

1. la más antigua sin respuesta posterior a 100 Trying. No se guarda, solo se cuenta en los agregados por minuto con resultado `evicted`;
2. la más antigua que no esté establecida: timbrando, fallida, terminando o parcial. Se cierra con motivo `evicted` y se guarda.

Una llamada nueva nunca desaloja una establecida. Cuando solo quedan llamadas establecidas, la nueva se descarta y se cuenta (`active_calls_cap`). Se registra un evento AZ-1162 como máximo una vez por minuto y shard.

El límite se divide en partes iguales entre los shards, y las llamadas se reparten por un hash de su Call-ID. Por eso un shard puede alcanzar su parte un poco antes de que el total llegue al límite.

Bajar el límite con una recarga desaloja en el mismo orden, y las llamadas establecidas al final.

## Leer los conteos

```bash
curl -s http://127.0.0.1:9062/metrics | grep -E 'collector_(drops|evicted|hep_refused)_total'
```

Un conteo que crece es una medición de dimensionamiento: compárelo con el tráfico. Los desalojos de llamadas sin respuesta suelen venir de un escaneo o una inundación, y no requieren un límite mayor. Los desalojos de llamadas guardadas (`stored="true"`) o `active_calls_cap` significan que el tráfico tiene más llamadas simultáneas que el límite. Los límites se recargan con `SIGHUP`, excepto `assembly.inbox` y `hep.queue`. Vea [Configuración del colector](../installation/collector-configuration.md#recargar).
