---
title: Cómo funciona el colector
section: 1
status: complete
source_sha256: e19190b3c015a801073d53dc7ead4b72ac9129cf384b4de311f6c0b17382cd47
---

# Cómo funciona el colector

El colector recibe señalización y mediciones de agentes y fuentes HEP, une lo que cada nodo vio de una llamada en una única escalera ordenada y la publica en vivo. Las llamadas en curso permanecen en memoria; una llamada se escribe una sola vez, después de cerrarse.

```mermaid
flowchart LR
  A[Agentes, TLS] --> R[Enrutador]
  H[Fuentes HEP] --> R
  R --> S1[Shard]
  R --> S2[Shard]
  S1 --> L[Eventos en vivo]
  S1 --> C[Cierre]
  S2 --> L
  S2 --> C
  C --> Q[Cola de escritura]
  Q --> ST[Almacenamiento]
```

Las llamadas cerradas van a PostgreSQL, o a archivos locales en el [modo autónomo](../installation/standalone.md). Mientras el almacenamiento no responde, esperan en la cola de escritura y los eventos en vivo continúan. Cuánto se conservan se describe en [Retención y archivo](../administration/retention.md).

## Ensamblado

Cada mensaje se dirige por su Call-ID a uno de los `assembly.shards` shards. Un shard es una goroutine dueña de sus llamadas, así los mensajes de una llamada los procesa siempre el mismo shard y no hacen falta bloqueos. Los reportes RTCP sin Call-ID encuentran su llamada por las direcciones de media anunciadas en SDP.

Una llamada comienza con su INVITE. Un mensaje de una llamada desconocida que no es un INVITE inicial comienza una llamada *parcial*: el colector se inició, o el nodo se agregó, a mitad de la llamada. Una llamada se cierra por uno de estos motivos:

| Situación | Se cierra después de |
|---|---|
| BYE, CANCEL o una respuesta final de error | `timeouts.close_grace` (32 s), así las retransmisiones todavía se le unen |
| Temporizador de sesión negociado y no renovado | Session-Expires más `timeouts.session_timer_extra` |
| Contestada, sin que llegue señalización ni media | `timeouts.no_media` (5 min) |
| INVITE sin respuesta final | `timeouts.unanswered` (3 min) desde su último mensaje |
| Cualquier llamada | `timeouts.max_duration` (24 h) |

Un mensaje que llega hasta `assembly.late_window` (5 min) después del cierre se guarda como una adición a esa llamada; la llamada guardada nunca se reescribe.

## Deduplicación

El mismo mensaje suelen verlo dos nodos: el proxy que lo envía y la PBX que lo recibe. Dos observaciones son un mismo salto cuando el Call-ID, el CSeq, el método o estado, el branch del Via superior, el To tag y el cuerpo son iguales, los nodos son distintos y sus tiempos corregidos difieren como máximo en `assembly.dedup_window` (2 s). El salto conserva cada observación, con su nodo y su tiempo.

| Visto | Resultado |
|---|---|
| INVITE, branch `z9hG4bK-1`, en `edge-1` y 2 ms después en `pbx-1` | Un salto con dos observaciones |
| El mismo INVITE otra vez en `edge-1`, 500 ms después | Un salto nuevo marcado como retransmisión |
| El INVITE que reenvía el proxy, branch `z9hG4bK-2` | Un salto nuevo: otra parte del camino |

## Corrección de reloj

Cada nodo marca los mensajes con su propio reloj. El colector muestra los tiempos en el suyo: tiempo corregido = tiempo de captura − desfase del nodo.

- **Agentes: medido.** El agente mide su desfase con el colector por su conexión. Entre dos mediciones el colector interpola, así sigue a un reloj que deriva.
- **Nodos HEP: estimado.** HEP no intercambia relojes. Cuando un nodo HEP y un agente ven los mismos mensajes, el colector estima el desfase a partir del tránsito más corto en cada sentido. La estimación lleva una confianza de 0 a 1 y se aplica a partir de `clock.min_confidence` (0,3).
- **Sin desfase.** Sin mensajes en común con un agente, los tiempos se muestran como se capturaron y marcados como no corregidos.

Por ejemplo, `pbx-1` está adelantado 40 ms. Marca a las 10:00:00.042 un INVITE que `edge-1` envió a las 10:00:00.000. Con su desfase de +40 ms, el tiempo corregido es 10:00:00.002: 2 ms de tránsito.

El tiempo capturado nunca se modifica: una llamada muestra ambos y la corrección aplicada. Un desfase o un salto de reloj por encima de `clock.offset_threshold` o `clock.step_threshold` (50 ms) se registra como evento (AZ-1170, AZ-1171).

## Orden

El tiempo por sí solo no puede ordenar mensajes de varios relojes. El colector ordena una llamada por lo que SIP implica, y usa los tiempos corregidos solo entre mensajes que no tienen otra relación:

1. una solicitud va antes que sus respuestas;
2. un INVITE va antes que su CANCEL;
3. un 200 OK va antes que su ACK;
4. la respuesta que establece un diálogo va antes que las solicitudes posteriores de ese diálogo;
5. los mensajes capturados por un nodo conservan el orden de ese nodo.

Así un 180 Ringing nunca aparece encima de su INVITE, digan lo que digan los relojes. Si estas reglas se contradicen, algo que requiere una entrada corrupta, la llamada se marca con un conflicto de orden y el conflicto se cuenta.

## Eventos en vivo

Los suscriptores reciben `call_started` y `call_closed` de inmediato, y los cambios de una llamada como máximo una vez por segundo. Cada suscriptor tiene un anillo acotado de `live.ring` eventos; el que lee demasiado lento pierde los más antiguos y recibe un evento `gap` con la cantidad perdida, y nunca frena a los shards.

## Llamadas cerradas y agregados

Cuando una llamada se cierra, el colector arma un resumen y un detalle comprimido con cada salto, observación, instantánea de flujo y reporte RTCP. Los registros esperan en una cola de escritura acotada por `writeq.max_bytes`. Una escritura fallida se reintenta; cada registro tiene un identificador, así un reintento nunca lo guarda dos veces.

El SIP fuera de llamadas (OPTIONS, REGISTER y otros) se cuenta por minuto, nodo, dirección de origen y método. Las llamadas se cuentan del mismo modo por resultado.

## Bajo carga

Cada tabla tiene un límite; vea [Límites del colector](../operations/collector-limits.md). En `limits.active_calls`, una llamada nueva desaloja la más antigua sin respuesta, y después la más antigua que no esté establecida. Las llamadas establecidas permanecen. Los agentes esperan cuando un shard está ocupado y conservan sus lotes, mientras que HEP sobre UDP, que no puede esperar, descarta y cuenta.
