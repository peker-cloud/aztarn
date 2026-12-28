---
title: Reglas de análisis, perfiles y hallazgos
section: 2
status: complete
source_sha256: 3457ef5adf363c613f0afefa9b7b9b01afe18591630847e1db1d3d3c03da3051
---

# Reglas de análisis, perfiles y hallazgos

Cuando termina una llamada, Aztarn la mira con un conjunto fijo de **reglas**. Una regla compara lo observado con un umbral. Cuando se cumple su condición hay un **hallazgo**: la regla, el valor medido, el umbral, el momento, y enlaces a aquello en lo que se basa.

Un hallazgo describe lo que se observó. No dice quién o qué lo causó, no inicia nada y no envía nada.

Funciona desde la primera llamada, sin configurar nada. Los umbrales tienen valores predeterminados, y se pueden [cambiar](../administration/analysis-rules.md).

## Tres resultados

| Resultado | Significa |
|---|---|
| Hallazgo | La condición se cumplió |
| Evaluada, condición no cumplida | Había datos suficientes, y la condición no se cumplió |
| No evaluada | No había datos suficientes, y está escrito el motivo |

Una llamada sin hallazgos no afirma que todo salió bien: dice qué se miró y qué no.

## Algo que está ausente

"No hubo media" solo lo puede decir un nodo que la habría visto. Los medios pueden ir directamente de un teléfono al otro, o por una ruta sin nodo. Por eso las reglas sobre medios ausentes preguntan primero si un nodo ve los dos sentidos entre esas dos direcciones:

- **Media unidireccional**: un nodo contó RTP en un sentido, y se sabe que ve el otro: porque contó medios en ambos sentidos entre estas direcciones en las últimas 24 horas (confianza 90 %), o porque la señalización entre ellas pasó por él en los dos sentidos en esta llamada (70 %).
- **Sin media**: un nodo contó medios entre estas dos direcciones antes. La señalización no alcanza. Por eso la primera llamada entre dos direcciones nunca da este hallazgo.

No cuentan el tiempo en espera ni los momentos en que un nodo descartó datos. Con supresión de silencios la duración mínima es mayor.

Estos porcentajes y el mínimo predeterminado de diez segundos son elecciones de Aztarn, no de un estándar.

## Mientras la llamada está en curso

Las dos reglas sobre medios ausentes también se evalúan durante la llamada, cada dos segundos, con el mismo cálculo que al final. Lo que encuentran se muestra "hasta ahora" en el [panel en vivo](../user-guide/screens.md#en-vivo) y en la llamada abierta, con la hora en que comenzó. Cuando los medios vuelven o la llamada pasa a espera, dice cuándo terminó, y permanece.

Cuando la llamada termina, todas las reglas se evalúan sobre la llamada completa, y sus hallazgos toman el lugar de los provisorios. Solo estos se guardan. Con carga alta, recibir llamadas va primero: la evaluación durante la llamada espera, y nada se pierde para el final.

## Severidad y color

Cada regla tiene una severidad: Información, Aviso, Advertencia o Crítica. Siempre está escrita.

**El color aparece solo cuando un administrador definió o confirmó el umbral.** Hasta entonces los hallazgos se muestran en colores neutros con la palabra "predeterminado", porque nadie dijo todavía que esos valores le van bien a esta red. El rojo de un código de error de SIP (400 a 699) es otra cosa: es parte del protocolo y no depende de ningún umbral.

## Perfiles

Un perfil es un conjunto de umbrales y severidades:

| Perfil | Para |
|---|---|
| `conservative` | El predeterminado. Solo las reglas con evidencia fuerte están por encima de Información |
| `standard` | Los valores habituales, con más severidades por encima de Información |
| `strict` | Umbrales más bajos, para mirar una red de cerca |

Se pueden copiar y cambiar la copia. Una llamada guardada se puede evaluar de nuevo con otro perfil, para comparar: nada de lo guardado cambia.

## Asistencia

Cada persona elige en [Preferencias](../user-guide/screens.md) cuánto dicen las pantallas además de las mediciones:

| Nivel | Muestra |
|---|---|
| Desactivada | Solo las mediciones |
| Solo métricas | Las mediciones con sus umbrales |
| Hallazgos | También los hallazgos, y el primer tramo del camino que cruzó un umbral. El predeterminado |
| Hallazgos con sugerencias | También causas posibles y qué mirar a continuación, aparte de los hallazgos |

Las sugerencias son posibilidades generales para una regla. Están escritas a mano, son las mismas para todas las llamadas, y ningún dato sale del colector.

![Un hallazgo con las sugerencias aparte](../images/diagnostics-suggestions.png)

## Qué se guarda

Los hallazgos se guardan con la llamada y viven tanto como ella. Aquello en lo que se basan vive tanto como el detalle. Después, los hallazgos quedan sin sus enlaces.

Cada hallazgo conserva la versión de su regla, y cada llamada el perfil y la versión de las definiciones con que se analizó. Cambiar un umbral no cambia las llamadas anteriores.

Cuando el colector no alcanza a escribir las llamadas, omite las reglas y lo dice ("no evaluada"). Las mediciones nunca se omiten. Los mensajes que llegan después del análisis se muestran y se cuentan, y los hallazgos no los incluyen.
