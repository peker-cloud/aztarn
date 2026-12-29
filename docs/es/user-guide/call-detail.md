---
title: Detalle de llamada y diagrama de flujo SIP
section: 6
status: complete
source_sha256: a4ed2cd1ab5b26b77ecf7ad27e156a0b7befc77cf18b7ef78a99ac03a13d8b98
---

# Detalle de llamada y diagrama de flujo SIP

Abra una llamada desde la lista de la [búsqueda](screens.md#búsqueda), con un clic o con `Enter`. La página muestra lo que los nodos observaron de ella: un resumen, los mensajes, los medios y las correcciones de reloj. Un guion (–) siempre significa **no observado o no medido**, nunca cero.

## Resumen

- **Estado** es en curso o terminada. **Cómo terminó** dice por qué el colector dio la llamada por terminada: un BYE, un estado final, o un tiempo sin mensajes ni medios.
- **Finalizada por** es quién liberó la llamada. Junto a eso están el estado final, el encabezado `Reason` y la causa Q.850, cuando un mensaje los tenía.
- **Primer emisor** y **Último receptor** son los dos extremos del camino que vieron los nodos. No siempre son los teléfonos.

**Copiar enlace** copia la dirección de la página. Quien la abra necesita poder ver la llamada. **Quién la abrió** es para quienes pueden leer la [auditoría](../security/audit-log.md).

## El diagrama

El tiempo va hacia abajo. Cada línea vertical es una dirección, bajo el nombre del primer nodo que la vio. Cada flecha es un mensaje, desde la dirección que lo envió hasta la que lo recibió. Una respuesta tiene el método al que responde: `200 (INVITE)`.

![El resumen y los mensajes de una llamada que vieron tres nodos](../images/call-detail.png)

El orden es aquel en que ocurrieron las cosas: una respuesta nunca va antes de su solicitud, aunque los relojes de los nodos difieran.

| Usted ve | Significa |
|---|---|
| `×2` junto a la hora | Dos nodos vieron el mismo mensaje. Ábralo para ver cada uno, con su propia hora |
| Una flecha punteada, *Retransmisión* | El mismo mensaje se envió otra vez |
| Una flecha roja | Una respuesta con un código de error de SIP, de 400 a 699. Incluye los de una llamada normal, como `401`, que pide una contraseña |
| *Tardío* | El mensaje llegó al colector después de otros posteriores |
| `+4 ms` | La hora se corrigió en esa cantidad, porque el reloj del nodo difiere. Apunte a la marca para ver el nodo |
| `+4 ms, estimado (66 %)` | Lo mismo, pero nadie midió la diferencia: se estimó con mensajes que vieron dos nodos, con esa confianza |

Un aviso sobre el diagrama dice cuándo no se observó el inicio de la llamada, cuándo hubo mensajes que superaron los límites de una llamada y cuándo las horas corregidas contradicen el orden de SIP.

### Leer un mensaje

Seleccione un mensaje para leerlo como se capturó. El texto se carga en ese momento, y eso deja una lectura en el [registro de accesos](../security/audit-log.md): una por cada vez que abre la llamada, sin importar cuántos mensajes seleccione. Abrir la llamada, o un enlace a uno de sus mensajes, no deja ninguna.

![Un mensaje como se capturó, junto al diagrama](../images/call-detail-raw.png)

- Los caracteres que no se pueden ver, y los bytes que no son texto, se escriben, por ejemplo `\xff`. **Bytes exactos** muestra cada byte.
- **Copiar** copia el mensaje. Si tiene bytes que no son texto, copia lo que usted ve.
- Los mensajes largos se muestran en parte; un botón muestra el resto.

Necesita el permiso `calls.view_raw`. Sin él verá el diagrama y las mediciones, y un aviso.

**Claves de medios**: los mensajes de una llamada cifrada pueden tener la clave de su audio (`a=crypto`, `a=key-mgmt` y `k=` en el SDP). Sin el permiso `audio.listen` se muestra como `[hidden]`, con un aviso, en todas las pantallas y en la API. La búsqueda profunda no busca en las claves para nadie. Lo almacenado no cambia.

### Teclas

| Tecla | Qué hace |
|---|---|
| `j` `k`, o las flechas abajo y arriba | Mensaje siguiente y anterior |
| `Av Pág`, `Re Pág`, `Inicio`, `Fin` | Moverse más lejos |
| Flechas derecha e izquierda | Mostrar y ocultar cada nodo de un mensaje que vieron varios |
| `Enter` | Leer el mensaje |
| `r` | Mostrar y ocultar el texto capturado |
| `Esc` | Cerrar el texto capturado; después, volver a la lista |

## Los legs de una llamada

Después del resumen están los otros [legs](../concepts/calls-legs-hops.md) de la misma llamada, cuando los hay, en el orden en que empezaron. El número de un leg lo abre.

![Los legs de una llamada, con cómo se conoce cada vínculo](../images/call-legs.png)

- **Vínculo** dice cómo se sabe que el leg es parte de esta llamada: *Determinístico*, o *Probable* con su puntaje. Debajo está el método y, cuando el vínculo no es con la llamada abierta, con qué leg es.
- **Cómo se conocen los vínculos** tiene en qué se basa cada vínculo: el encabezado y su valor, cuánto del audio es igual, o cada señal que se comparó.
- **Qué observó cada método** dice, de cada método, si vinculó la llamada, si la comparó sin vínculo o si no se pudo evaluar, con el motivo.
- Los legs que quedan fuera de lo que usted puede ver son solo un número.

En una llamada en curso, un leg aparece solo cuando se vincula.

### La llamada completa

**Abrir la llamada completa** pone los mensajes de todos los legs en un solo diagrama, y debajo la media de cada leg, uno tras otro, para que pueda ver en qué leg aparece una pérdida.

![Los mensajes de los cuatro legs de una llamada en un solo diagrama](../images/whole-call.png)

- El número junto a la hora de cada mensaje es el de su leg.
- Dentro de un leg el orden es el que tuvieron las cosas al ocurrir. Entre legs es por hora corregida. La página dice de cuánto fue la mayor corrección.
- Marque los legs que quiera y seleccione **Mostrar los legs marcados** para ver solo esos. El flujo tiene hasta 16 legs.
- Al seleccionar un mensaje se muestra su texto capturado, como en una llamada. Deja una lectura en el registro de accesos por cada leg que lee.

Para leer la confianza de un vínculo, y para confirmarlo o rechazarlo, vea [Legs vinculados](correlation.md).

## Diagnóstico

Luego está lo que encontraron las [reglas de análisis](../concepts/analysis.md) cuando terminó la llamada. Cada hallazgo tiene el valor medido, el umbral y si es predeterminado, cuándo y dónde fue, y enlaces a aquello en lo que se basa: un mensaje, un flujo o un momento del gráfico.

Debajo, en dos listas que se abren con un clic, están las reglas cuya condición no se cumplió, y las que no se pudieron evaluar, con el motivo. Así se sabe qué significa una llamada sin hallazgos.

![Un hallazgo de una llamada, y lo que se evaluó](../images/diagnostics.png)

**Evaluar de nuevo** mira la llamada con otro perfil y muestra el resultado junto al guardado, que no cambia.

Debajo de un hallazgo puede [reconocerlo](findings.md#reconocer-lo-que-revisó) o [suprimir su regla por un tiempo](findings.md#suprimir-una-regla-por-un-tiempo), si tiene los permisos.

Cuánto se muestra depende de su nivel de asistencia, en [Preferencias](screens.md). Con "Hallazgos con sugerencias" hay además causas posibles y qué mirar a continuación.

## Una llamada en curso

Los mensajes nuevos y los contadores de medios aparecen solos, y el mensaje que seleccionó sigue seleccionado. La página dice cuándo termina la llamada, y cuándo sus valores no están actualizados porque se perdió la conexión. Seguir una llamada no mantiene abierta su sesión.

## Camino de los medios

Hay una fila por cada flujo y cada nodo que lo midió, así puede comparar el mismo flujo en dos puntos de la red. Cuando la pérdida es 0 % en un nodo y 5 % en el siguiente, los paquetes se perdieron entre ellos.

![Los medios de una llamada y sus correcciones de reloj](../images/call-detail-media.png)

- **Sentido** es de quien llamó o de quien atendió. Debajo están el SSRC del flujo y, cuando los informes lo tienen, el CNAME de quien envía.
- **Direcciones** son desde dónde y hacia dónde fueron los paquetes. La línea **SDP** compara la dirección que se anunció con la observada. Difieren detrás de un NAT.
- **Paquetes, pérdida, jitter** y **pausa más larga** son lo que midió el nodo. Debajo de la pérdida está lo máximo que se perdió seguido.
- **MOS** es estimado, con el motivo cuando no se puede estimar. [Cómo se estima](../concepts/quality.md#mos) dice qué no sabe.
- Las columnas **RTCP** son lo que los dos extremos informaron sobre el mismo flujo: la pérdida, el jitter, la ida y vuelta y el MOS que el receptor dice que tuvo y, debajo de la pérdida, los paquetes que el emisor dice que envió. No todos los dispositivos envían informes: entonces dice "no informado".

Debajo de un valor está su umbral. `▲` marca un valor que está más allá. Un flujo que solo aparece en los informes tiene una fila sin mediciones.

Encima de la tabla están el MOS de lo que oyó cada lado y, cuando un valor cruzó su umbral, el **primer tramo** donde se observó:

> De quien llamó, Pérdida: el primer tramo observado sobre el umbral está entre edge-a y edge-b, con 4,8 % (umbral 3 %). El punto anterior midió 0 %.

Esto compara mediciones: lo que ocurrió está entre esos dos puntos, o antes del primero, o después del último cuando solo lo informó el receptor. Cuando no se conoce el orden de los nodos en el camino, no se indica ningún tramo y está escrito el motivo.

### A lo largo del tiempo

El gráfico tiene los paquetes por segundo, la pérdida y el jitter de cada flujo, en pasos de cinco segundos o más. El primer paso y el último casi nunca están completos, así que muestran menos paquetes por segundo. Las marcas de arriba son los mensajes de la llamada. Una línea de puntos es el umbral.

Pase por encima, o use las flechas del teclado, para leer los valores de un momento. Un clic, o `Enter`, va al mensaje más cercano. **Como tabla** tiene los mismos valores.

![Los paquetes, la pérdida y el jitter de una llamada a lo largo del tiempo](../images/call-detail-series.png)

## Correcciones de reloj

La última tabla tiene lo que se sumó a las horas de cada nodo, y de dónde sale: medido por el agente, estimado contra otro nodo, o desconocido. En el último caso las horas están como se capturaron. [Relojes y ordenamiento](../concepts/clocks-and-ordering.md) explica cómo funciona.

## Comparar dos llamadas

En la lista de la [búsqueda](screens.md#búsqueda), marque la casilla de dos llamadas y seleccione **Comparar**. La página las pone lado a lado: primero sus valores, como los códecs, los tiempos y cómo terminaron, y después sus mensajes.

![Dos llamadas lado a lado](../images/compare.png)

Cada mensaje está junto a su equivalente en la otra llamada, con el tiempo desde el inicio de su propia llamada. Debajo está lo que difiere: la primera línea, cada encabezado y cada línea del SDP. El orden de los encabezados no es una diferencia.

| Signo | Significa |
|---|---|
| `=` | Igual |
| `≠` | Distinto. En un encabezado o una línea de SDP, la parte que difiere está subrayada |
| `−` | Solo en la primera llamada |
| `+` | Solo en la segunda llamada |

Algunos valores nunca son iguales en dos llamadas: los momentos de la llamada, los tags, los branch, el Call-ID, los números de secuencia, la respuesta a un pedido de contraseña, la sesión y los puertos del SDP, y otros de ese tipo. Se omiten. **Mostrar también los valores propios de cada llamada** los muestra.

- El tiempo de cada mensaje se muestra y no se marca. Los tiempos hasta el timbre y hasta la respuesta, y la duración, se comparan con los demás valores.
- Se comparan los primeros 500 mensajes de cada llamada. La página dice cuándo una llamada tiene más.
- Sin el permiso `calls.view_raw` se comparan los valores y el orden de los mensajes, pero no los encabezados ni el SDP. La página lo dice.
- Una comparación con texto capturado deja dos lecturas en el [registro de accesos](../security/audit-log.md), una por cada llamada. Mostrar los valores propios de cada llamada, o intercambiar los lados, las lee de nuevo.

La dirección de la página se puede compartir: tiene los ID internos de las dos llamadas, y ningún número.

## Cuando solo está el resumen

Los mensajes y las mediciones de una llamada pueden no estar mientras su resumen se conserva. La página dice por qué:

- **Terminó su retención.** Vea [retención](../administration/retention.md).
- **Están solo en el archivo.** Un administrador puede [traerlos](../administration/archive.md) con el comando que muestra la página.
- **Eran demasiado grandes** para guardarse, o no se pueden leer.

Una llamada que no existe y una que usted no puede ver tienen la misma página.

## Sin JavaScript

Los mensajes son una tabla, en páginas de 200, y cada uno se abre en una página propia. Ahí, cada mensaje que abre es una lectura en el registro de accesos.

## Todavía no disponible

- Exportar a pcap, y audio: especificación 010.
