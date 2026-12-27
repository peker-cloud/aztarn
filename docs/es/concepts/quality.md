---
title: Fuentes de calidad y métricas estándar
section: 2
status: complete
source_sha256: a7348e429dd0c18dc6333068403ac84820a9043686cc091fd580c25c1f9cca15
---

# Fuentes de calidad y métricas estándar

Aztarn mide los medios de una llamada desde dos lados, y los mantiene separados:

- **Lo que llevó la red**: cada nodo cuenta los paquetes RTP que pasan por él. No necesita nada de los teléfonos.
- **Lo que informaron los extremos**: los teléfonos y servidores pueden enviar informes RTCP con lo que recibieron. Aztarn los lee y no los corrige.

Responden preguntas distintas. Un nodo entre los extremos no puede saber qué se perdió después de él; un receptor no puede decir dónde. Una raya (–), "no informado" o "sin estimar" significa que no hay valor. Nunca se escribe como 0.

Los medios cifrados (SRTP) también se miden, porque sus encabezados no están cifrados. El RTCP cifrado (SRTCP) no se puede leer, y el detalle de la llamada lo dice.

## Mediciones de cada flujo

| Medición | Cómo se obtiene | Precisión |
|---|---|---|
| Paquetes | Los cuenta el nodo, por SSRC | Exacta, salvo lo que el propio nodo descartó |
| Pérdida | Números de secuencia que faltan, sobre los esperados (RFC 3550) | Exacta en ese punto. Un paquete que llega tarde no está perdido |
| Máximo perdido seguido | La serie más larga de paquetes que faltan | Exacta |
| Jitter | Jitter entre llegadas de RFC 3550, sección 6.4.1 | Su media es la de los valores cada cinco segundos o más; el máximo es el mayor de ellos |
| Pausa más larga | El tiempo más largo sin un paquete | Exacta |

Lo anterior a la respuesta (medios tempranos) se separa con una precisión de un segundo aproximadamente, porque los nodos envían sus contadores una vez por segundo. Los umbrales miran solo lo que vino después de la respuesta.

## Informes de los extremos

| Valor | De dónde viene |
|---|---|
| Paquetes enviados | Informe de emisor (SR) del emisor |
| Pérdida y jitter | Informes de receptor, un bloque por cada fuente |
| Ida y vuelta | Los tiempos que vuelven en los informes (LSR y DLSR de RFC 3550), o RTCP-XR |
| MOS | RTCP-XR, bloque de métricas VoIP (RFC 3611), cuando el receptor lo envía |

Un informe fuera de rango, o sobre una fuente que nadie vio, no se usa.

## MOS

El MOS va de 1 a 5 y dice cómo suena una conversación. Cuando el receptor informa uno, Aztarn lo muestra como informado. Si no, **estima** uno con el modelo E (ITU-T G.107, 06/2015) a partir del códec, la pérdida y el retardo, y dice que es una estimación.

| Códec | Tiene estimación |
|---|---|
| G.711 (PCMU, PCMA), G.729, G.723.1, GSM-EFR | Sí, con los valores de ITU-T G.113, tabla I.4 |
| G.722, Opus, AMR-WB y otros códecs de banda ancha | No. Pertenecen a otra escala |
| Un códec que Aztarn no conoce | No |

Lea una estimación teniendo presentes sus límites:

- El mejor valor de la escala es 4,4 con G.711 y 4,1 con G.729.
- **Retardo**: con informes de los dos extremos está medido. Con los de uno solo cubre esa parte, y sin informes el retardo de la red se toma como 0. La página dice cuál de los casos es. Se suman el tiempo de paquete y 40 ms del búfer de jitter.
- Supone que las pérdidas están repartidas. Varios paquetes perdidos seguidos suenan peor de lo que dice la estimación.
- No sabe del eco, el volumen, el ruido ni los teléfonos.
- Con G.711 supone que el teléfono disimula las pérdidas, lo que hacen casi todos.

Cada lado oyó algo distinto, así que hay dos valores: lo que oyó quien atendió y lo que oyó quien llamó. La lista y la búsqueda tienen el menor.

## A lo largo del tiempo

Mientras dura una llamada, cada flujo guarda sus paquetes, pérdidas y jitter en pasos de cinco segundos. En las llamadas largas los pasos crecen, así que nunca hay más de 240. Vea [el camino de los medios de una llamada](../user-guide/call-detail.md#camino-de-los-medios).

Todas las series juntas tienen un límite de memoria (`analysis.series_max_bytes`). Por encima, los flujos nuevos no tienen serie, y el detalle de la llamada dice que no se guardó. Todo lo demás se mide como siempre.

## Métricas de la sesión

| Métrica | Es |
|---|---|
| SRD (tiempo de establecimiento) | Desde el INVITE hasta la primera respuesta distinta de 100 (RFC 6076, sección 4.3.1) |
| Tiempo hasta el timbre | Desde el INVITE hasta la primera respuesta 18x |
| Tiempo hasta la respuesta | Desde el INVITE hasta el 200 |
| SDD | Desde el BYE hasta su respuesta |
| Duración | Desde la respuesta hasta el fin |

Están ausentes cuando no se observó alguno de sus mensajes.

## Páginas relacionadas

- [Reglas de análisis, perfiles y hallazgos](analysis.md): qué se dice sobre estas mediciones.
- [Relojes y ordenamiento](clocks-and-ordering.md): por qué se pueden comparar los tiempos de varios nodos.
