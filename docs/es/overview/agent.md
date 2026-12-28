---
title: Cómo funciona el agente
section: 1
status: complete
source_sha256: 74b83f31bdd071198f41066b1370b24844d4f17006445f120ca4344dd58910bd
---

# Cómo funciona el agente

El agente de captura se ejecuta en cada nodo que transporta SIP y RTP. Lee paquetes de las interfaces de red, sigue las llamadas y su media, y envía al colector lotes compactos de mediciones y señalización por una única conexión TLS saliente. Nunca abre un puerto de escucha en la red.

```mermaid
flowchart LR
  NIC[Interfaz] --> BPF[Filtro del kernel]
  BPF --> RING[Anillo de paquetes]
  RING --> PIPE[Pipeline]
  PIPE --> BATCH[Lotes]
  BATCH --> QUEUE[Cola]
  QUEUE --> TLS[Conexión TLS]
  TLS --> COLLECTOR[Colector]
  PIPE --> HEP[Salidas HEP opcionales]
```

## En el kernel

Un filtro generado por el agente se ejecuta en el kernel para cada paquete, antes de copiar nada:

- SIP en los puertos configurados (UDP y TCP, más los puertos WebSocket) se conserva completo.
- UDP en los rangos de puertos RTP configurados se clasifica por sus primeros bytes. RTCP se conserva completo. RTP se corta justo después de su cabecera, incluidas las cabeceras CSRC y de extensión hasta `capture.rtp.max_header_bytes`. STUN y DTLS se descartan.
- Los fragmentos se conservan completos cuando `capture.fragments` está activo, porque sus puertos no pueden verificarse en el kernel; el agente los reensambla.
- Las reglas de inclusión y exclusión de la configuración (dirección, puerto, VLAN) se compilan en el mismo filtro.

Todo lo demás nunca sale del kernel. Los paquetes aceptados van a un anillo mapeado en memoria por interfaz (`TPACKET_V3`), que el agente lee por bloques.

## La excepción acotada del payload

El payload RTP se queda en el kernel, con tres excepciones que el filtro selecciona y que están limitadas en cantidad y en tiempo:

- **Huellas del payload.** Para los primeros paquetes de cada flujo de media nuevo (20 por defecto), el agente calcula un hash del payload para que el colector pueda asociar los legs de una misma llamada vistos en distintos nodos. El extremo receptor anunciado en SDP se agrega a un conjunto de longitud completa en el filtro, y se quita después de calcular el hash de esos paquetes o a los 3 segundos. El payload se procesa en su lugar y nunca se copia, guarda ni envía. Como máximo `limits.full_length_fingerprint` extremos (128 por defecto) están en el conjunto con este fin; cuando está lleno, las huellas nuevas se omiten y se cuentan.
- **Huellas de flujos en curso.** Una llamada que esperó en una cola empezó mucho antes que su segundo leg, así que sus primeros paquetes no son los mismos. Cuando empieza un flujo, el agente calcula además durante un segundo el hash del payload de hasta `rtp.in_progress.streams` (64) flujos en curso del otro lado del host. Solo envía los que comparten al menos cuatro payloads con el flujo nuevo. Usan como máximo tres cuartos del mismo conjunto, así los flujos nuevos conservan sus lugares. `rtp.in_progress.enabled: false` lo desactiva.
- **Captura y escucha en vivo.** Cuando el operador las habilita y el colector envía una instrucción para una llamada, los extremos de media de esa llamada se agregan al conjunto de longitud completa hasta que la instrucción termina.

## El pipeline

Una sola goroutine es dueña de todas las tablas, así el camino de los paquetes no necesita bloqueos ni reserva memoria por paquete:

- **SIP**: los mensajes se analizan en su lugar. Un flujo TCP se reensambla y se divide en mensajes, también sobre WebSocket. Un INVITE crea un diálogo; cada mensaje de un diálogo seguido se reenvía en crudo y sin cambios. Las demás solicitudes fuera de diálogos se cuentan en un resumen por origen, método y transporte, salvo que `sip.non_invite.mode` pida reenviarlas.
- **SDP**: las ofertas y respuestas anuncian los extremos de media. El agente espera media allí y sigue los flujos que ve, incluidos los flujos cuya dirección difiere de la del SDP (NAT).
- **RTP**: por flujo y dirección, el agente mide paquetes, pérdida, jitter, cambios de secuencia y de SSRC, y períodos de silencio, y envía instantáneas acumuladas.
- **RTCP**: los reportes se analizan y se reenvían con el flujo y la llamada a los que pertenecen.
- **Los diálogos** terminan con BYE, CANCEL, una respuesta final de error o un timeout, y se registra el motivo. El fin se informa de inmediato. Después de un BYE, un CANCEL o una respuesta de error, el agente sigue reconociendo el diálogo hasta 5 s después de su último mensaje (32 s como máximo), así el último ACK, 487 o 200 se reenvía con la llamada.

## Lotes, cola y conexión

Cada `batch.interval` (1 s por defecto), o antes si un lote alcanza `batch.max_bytes`, el pipeline cierra un lote: mensajes SIP, instantáneas de flujos, reportes RTCP, huellas, cierres de diálogos, el resumen de no-INVITE, registros de descarte y el estado del reloj. Los lotes se comprimen y se guardan en una cola en memoria hasta que el colector los confirma. Cuando la cola está llena, se descarta el lote más antiguo y su contenido se cuenta en los registros de descarte del lote siguiente, así los totales del colector siguen siendo exactos.

La conexión usa TLS 1.3 con el certificado de cliente obtenido en el enrolamiento. `collector.addresses` es una lista ordenada: el agente usa la primera dirección que responde y vuelve a la primera cuando esta regresa.

## Reloj

El agente nunca cambia las marcas de tiempo de los paquetes. Informa el estado del reloj del host leído del kernel, los saltos del reloj del host y el desfase respecto del colector, medido con sondas por la misma conexión. El colector los usa para ordenar eventos entre nodos.

## Salidas HEP opcionales

`hep.destinations` envía cada mensaje SIP analizado y cada reporte RTCP como HEP v3 a otros sistemas, cada destino con su propia cola y sus contadores. Un destino caído nunca frena el pipeline ni la conexión con el colector.
