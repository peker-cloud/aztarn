---
title: Límites del agente
section: 8
status: complete
source_sha256: efbb95c5b32ee876da84e17f821a32750c5112ffe84040e0f714b8cc3f4bfe11
---

# Límites del agente

Cada tabla y cada búfer del agente tiene un límite, así su memoria se mantiene fija sea cual sea el tráfico. Cuando se alcanza un límite, el agente nunca se bloquea ni crece: descarta, desaloja o rechaza, y cuenta lo que hizo. Los conteos llegan al colector como registros de descarte en el lote siguiente y como métricas del agente, y `aztarn agent status` los muestra.

| Límite | Por defecto | Clave | Al alcanzarse |
|---|---|---|---|
| Anillo de paquetes por interfaz | 4 × 1 MiB | `capture.ring.blocks`, `capture.ring.block_bytes` | El kernel descarta paquetes; se cuentan en `kernel_drops_total` |
| Diálogos activos | 5.000 | `limits.dialogs` | Se desaloja el diálogo inactivo más antiguo; si no hay, se rechaza el nuevo (`table_full`) |
| Diálogos terminados que aún se reconocen | 1.024, dentro de `limits.dialogs` | fijo | El que terminó primero cede su lugar; sus mensajes posteriores se cuentan como tráfico fuera de diálogos |
| Flujos de media seguidos | 20.000 | `limits.flows` | Se desaloja el flujo inactivo más antiguo; si no hay, se rechaza el nuevo |
| Candidatos de flujo | 1.024, durante 2 s | `limits.candidates` | Los candidatos nuevos se descartan y se cuentan |
| Conjunto de longitud completa | 512 extremos, 128 para huellas | `limits.full_length`, `limits.full_length_fingerprint` | Las huellas se omiten; las instrucciones de captura y escucha se rechazan |
| Flujos en curso que se comparan con uno nuevo | 64, durante 1 s | `rtp.in_progress.streams` | Los demás quedan fuera; se cuentan en `fingerprints_in_progress_total` con el resultado `not_looked_at` |
| Tamaño de mensaje SIP | 65.535 bytes | `sip.max_message_bytes` | El mensaje se cuenta y no se reenvía |
| Flujos TCP | 1.024 | `sip.tcp.max_streams` | Los flujos nuevos se descartan |
| Búfer por flujo TCP | 64 KiB | `sip.tcp.max_buffer_bytes` | El flujo se resincroniza en el próximo inicio de mensaje; se cuenta |
| Tabla de fragmentos | 256 datagramas, durante 2 s | `capture.fragment_table` | Los fragmentos se descartan y se cuentan |
| Filas del resumen no-INVITE | 4.096 por lote | `sip.non_invite.max_rows` | Las filas siguientes van a una fila `other`; se cuentan en `non_invite_overflow_total` |
| Tamaño del lote | 256 KiB | `batch.max_bytes` | El lote se cierra antes |
| Cola | 8 MiB | `queue.max_bytes` | Se descarta el lote más antiguo; su contenido se cuenta (`queue_full`) |
| Cola HEP por destino | 1 MiB | `hep.destinations[].queue_bytes` | Se descartan los paquetes HEP más antiguos; se cuentan en `hep_dropped_total` |
| Búfer de escucha en vivo | 1 MiB | `instructions.live.buffer_bytes` | Los fragmentos de media se descartan y se cuentan |
| Instrucciones activas | 16 de captura, 4 en vivo | `instructions.capture.max_active`, `instructions.live.max_active` | Las instrucciones nuevas se rechazan |
| Conexiones de estado | 4 | fijo | Las conexiones adicionales se cierran |
| Líneas de log de diagnóstico | 100 | fijo | Se sobrescribe la línea más antigua |
| Límite blando del heap de Go | 20 MiB | `limits.memory_soft` | La recolección de basura corre más seguido; la memoria se mantiene cerca del límite |

## Leer los conteos

Los registros de descarte llevan un motivo y un tipo, por ejemplo `table_full` de tipo `dialog`, o `queue_full` de tipo `sip_message`. Los motivos son `kernel_ring`, `queue_full`, `table_full`, `evicted`, `message_too_large`, `tcp_buffer`, `tcp_streams`, `fragments`, `candidates`, `full_length_set`, `hep_queue`, `live_buffer` y `parse_error`.

Un límite que se alcanza seguido es una medición de dimensionamiento: compare los conteos con el tráfico del nodo y aumente el límite si el nodo tiene la memoria para hacerlo. La mayoría de los tamaños de tabla necesitan un reinicio; los tamaños de cola, lote y HEP se recargan con `SIGHUP`. Vea [Configuración del agente](../installation/agent-configuration.md#recargar).
