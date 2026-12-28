---
title: Fuentes de calidad y métricas estándar
section: 2
status: complete
source_sha256: 51c6ac263e2a2cc13d12f1a86c82ff244761914886d3b0c469efb3058641ed8c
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

## Métricas de muchas llamadas

[Calidad en el tiempo](../user-guide/quality.md) calcula estas para cada troncal, destino y nodo. Un **intento** es una llamada cuyo inicio se observó. Cuenta una vez, aunque el servidor pidiera autenticación y el INVITE se repitiera, o la vieran varios nodos. Una llamada que el colector tuvo que dejar antes de conocer su resultado no lo es.

| Métrica | Es | Viene de |
|---|---|---|
| ASR | Atendidas / intentos | ITU-T E.411 |
| NER | (Atendidas + terminadas por el lado llamado + no atendidas después de sonar) / intentos | ITU-T E.425. Los códigos SIP son elección de Aztarn: E.425 no nombra ninguno |
| SER | Atendidas / (intentos − redirigidos) | RFC 6076, sección 4.6 |
| SEER | (Atendidas + terminadas por el lado llamado) / (intentos − redirigidos) | RFC 6076, sección 4.7 |
| Intentos inefectivos | Los que algo en el camino no llevó / intentos | RFC 6076, sección 4.8 |
| ACD | Duración media de las llamadas atendidas | ITU-T E.411 |
| Tiempo de establecimiento, percentil 95 | 95 de cada 100 llamadas atendidas tuvieron un SRD menor | RFC 6076, sección 4.3.1 |
| Media unidireccional, sin media | Parte de las llamadas atendidas cuya media se pudo observar | Los [hallazgos](analysis.md) dicen cómo se sabe |
| Pérdida de paquetes | Paquetes perdidos / paquetes esperados, de todas las llamadas | RFC 3550 |
| Jitter, percentil 95; MOS, mediana | Sobre las llamadas que tienen uno | El sentido con más jitter, o con el MOS menor |

Cómo cuenta cada respuesta final:

| Respuesta final | En palabras | NER | SER | SEER | Inefectivo |
|---|---|---|---|---|---|
| 2xx | Atendida | sí | sí | sí | no |
| 480, 486, 600, 603 | Terminada por el lado llamado: no disponible, ocupado o rechazada | sí | no | sí | no |
| 487, 408 o ninguna, después de 180 o 183 | Sonó y nadie atendió, o quien llamaba desistió | sí | no | no | solo 408 |
| 487 o ninguna, antes de 180 o 183 | Quien llamaba desistió antes de que sonara | no | no | no | no |
| 408 antes de 180 o 183, y 500, 503, 504 | La red o un servidor no la llevó | no | no | no | sí |
| 3xx | Redirigida | no | no cuenta | no cuenta | no |
| Cualquier otra de 400 a 699 | | no | no | no | no |

Los percentiles salen de distribuciones con intervalos de hasta un quinto del valor, así que son cercanos y no exactos.

## Páginas relacionadas

- [Reglas de análisis, perfiles y hallazgos](analysis.md): qué se dice sobre estas mediciones.
- [Relojes y ordenamiento](clocks-and-ordering.md): por qué se pueden comparar los tiempos de varios nodos.
