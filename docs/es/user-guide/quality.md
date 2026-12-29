---
title: Calidad en el tiempo
section: 6
status: complete
source_sha256: c51f88621775c4af475293c5d72ce2bd0b1bdfc0bf1654da7115085b39119412
---

# Calidad en el tiempo

El panel en vivo dice qué pasa ahora, y la búsqueda encuentra llamadas. **Calidad** dice cómo le fue a una troncal, un destino o un nodo durante horas, días o meses, y cada valor lleva a las llamadas que hay detrás. Lee [estadísticas](../concepts/aggregates.md) que se guardan a medida que terminan las llamadas, así que una vista de un mes es igual de rápida con mil llamadas que con millones.

Funciona desde la primera llamada. Sin troncales, las llamadas se dividen por nodo; para ver sus operadores, [defina troncales](../administration/trunks.md).

## El mapa

![El mapa de calidad con una fila por cada troncal](../images/quality.png)

Seleccione **Calidad**, o presione `g` y después `q`. Hay una fila por cada troncal, destino o nodo, y una columna por cada intervalo de tiempo. Arriba se elige:

| Elección | Qué hace |
|---|---|
| Métrica | Lo que muestran las celdas. [Qué es cada una](../concepts/quality.md#métricas-de-muchas-llamadas) |
| Período | Las últimas horas o días, o entre dos momentos |
| Intervalo | Cuánto dura cada celda. Sin una elección, 30 minutos hasta dos días, 1 hora hasta 14 días, y después 1 día |
| Comparar con | La misma hora de las semanas anteriores |

Cada celda tiene:

- **El valor**. Selecciónelo para buscar sus llamadas, en el [lenguaje de búsqueda](search.md): allí puede cambiar las condiciones.
- **En cuántas llamadas** se midió, o de cuántas es una parte. Una parte de 3 llamadas dice poco, así que con menos de 20 llamadas la celda dice *pocas*, y no se compara con un umbral. El número se puede cambiar en [las reglas](../administration/analysis-rules.md).
- **▲ y un contorno** cuando el valor pasa su umbral. Solo hay color cuando un administrador definió o confirmó el umbral. ASR no tiene ninguno de forma predeterminada, porque su valor habitual depende del tráfico: compárelo con las semanas anteriores.
- **∆**, la diferencia con la misma hora de las semanas anteriores, juntas; debajo, su valor y cuántas semanas tenían datos. La diferencia entre dos porcentajes está en puntos (pp).

Lo que una celda puede decir en lugar de un valor:

| Dice | Porque |
|---|---|
| – y *0 llamadas* | El colector estaba en marcha y no comenzó ninguna llamada |
| – y un número | Hubo llamadas, y ninguna tiene este valor. Por ejemplo, su media no pasó por un nodo |
| *sin datos* | El colector no estaba en marcha, o las estadísticas vencieron |
| ◐ | El colector estuvo en marcha solo una parte de ese tiempo |
| *llamadas vencidas* | Quedan las estadísticas, y no hay una lista de llamadas a la cual ir |

La última celda todavía está en curso. Con las flechas se va de celda en celda, y `Enter` abre la búsqueda.

**Una llamada con dos troncales**, que vino por una y salió por otra, cuenta en las dos. Entonces las filas pueden sumar más llamadas que las que hubo, y la página lo dice. Donde hay [tenants](../administration/tenants.md#estadísticas-de-cada-tenant), el mapa también se puede dividir por ellos.

Una persona o un token con [límites](../administration/tenants.md#qué-hace-un-límite) obtiene las cifras de las llamadas que puede ver. Con un límite por nodos, son las llamadas que esos nodos vieron primero.

## Una troncal en el tiempo

![Todas las métricas de una troncal durante un día](../images/quality-trend.png)

Seleccione el nombre de una fila. Hay un gráfico por cada métrica, con el valor de todo el período arriba. La línea de trazos es la misma hora de las semanas anteriores, las líneas de puntos son los umbrales, y un fondo gris es tiempo sin datos. Mueva el puntero sobre un gráfico para leer el mismo momento en todos, y selecciónelo para buscar sus llamadas. **Los valores de cada intervalo, como tabla** tiene los mismos números.

Debajo están las partes de lo que pasó, y cada número también es una búsqueda:

- **Fallas por código**: cómo terminaron los intentos que no se atendieron.
- **Hallazgos por regla**: cuántas llamadas tienen cada [hallazgo](../concepts/analysis.md).
- **Tiempo hasta la respuesta a la llamada**: cuántas llamadas tardaron cuánto, según si se atendieron.

## Llamadas simultáneas

![Las llamadas en curso durante un día](../images/concurrency.png)

**Llamadas simultáneas**, en el mapa y en la página de una troncal o un nodo, muestra cuántas llamadas estuvieron en curso en el tiempo: de todas, por troncal, por nodo, o de uno de ellos. Hasta 6 horas va minuto a minuto.

- **La línea** es el máximo: la mayor cantidad de llamadas en curso a la vez en cada intervalo. Es exacto, porque se cuenta cuando empieza una llamada. El número sobre el gráfico es el más alto del período, con su hora.
- **El área rellena** es la media de cada intervalo.
- **La línea de trazos** es el máximo a la misma hora local una semana antes.
- **Con hallazgos** cuenta las llamadas que tenían un [hallazgo](findings.md) mientras estaban en curso. Un hallazgo que solo se conoce cuando termina la llamada no está en esta línea; está en el mapa y en la lista de hallazgos.
- **Un fondo gris** es tiempo en que el colector no estaba en marcha, por ejemplo durante un reinicio. No tiene valor, y no es un cero.

En intervalos de 15 minutos o más, la hora de un máximo es su cuarto de hora. Elija un período más corto para ver el minuto.

**Como mucho**: quien tiene un límite por varios nodos, troncales o tenants obtiene la suma de sus máximos, que pueden ser de momentos distintos, así que pudo haber menos llamadas a la vez. Con uno solo, o sin límite, el máximo es exacto.

No se guarda por destino. Para dimensionar una troncal con esto, vea [Planificación de capacidad](../operations/capacity.md#dimensionar-una-troncal).

## En el panel en vivo

El [panel en vivo](screens.md#en-vivo) tiene NER, ASR y media unidireccional de la última hora, y una fila por cada troncal con sus llamadas en curso y el NER de cada una de las últimas 12 horas. Se lee una vez por minuto, sea cual sea la cantidad de personas que lo miran.

## Páginas relacionadas

- [Métricas de muchas llamadas](../concepts/quality.md#métricas-de-muchas-llamadas): qué cuenta como atendida, rechazada o inefectiva.
- [Troncales y números](../administration/trunks.md)
- [Agregados](../concepts/aggregates.md): cómo se guardan las estadísticas, y qué pasa después de una detención.
