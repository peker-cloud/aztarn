---
title: Métodos de correlación
section: 2
status: complete
source_sha256: 5362345a434baf2a7042ea4aa7f86b0b71c1c8d0cd65e7be45b3f32c1bf9c8a8
---

# Métodos de correlación

Un equipo que termina una llamada y empieza otra, como una PBX, divide una llamada en [legs](calls-legs-hops.md) con distintos Call-ID. La correlación encuentra qué legs van juntos. Funciona por sí sola en una instalación nueva, mientras las llamadas están en curso, y nunca cambia una llamada guardada: un vínculo se guarda aparte.

Hay seis métodos. Cada vínculo dice cuál lo encontró y en qué se basa.

| Método | Certeza | Al principio | Necesita | No puede unir |
|---|---|---|---|---|
| Encabezado | Determinístico | Activado, para `X-CID` y `Session-ID` | El mismo valor en el INVITE de ambos legs, o el Call-ID de uno en el encabezado del otro | Equipos que quitan el encabezado o nunca lo agregan |
| Replaces | Determinístico | Activado | Un INVITE con `Replaces`, y el diálogo que nombra | Transferencias ciegas |
| Plataforma | Determinístico | Activado cuando hay una configurada | Un Asterisk que diga el Call-ID de sus canales | Canales anteriores a la conexión |
| Externo | Determinístico | Activado cuando un token envía pares | Un programa que conozca ambos Call-ID | Llamadas que Aztarn no observó |
| Media | Probable | Activado | Media de ambos legs a través de un mismo host, con el mismo códec y sin cifrado | Transcodificación, SRTP, media directa, solo silencio |
| Similitud | Probable | Desactivado | El 60 por ciento de sus señales | Dos llamadas que se parecen por igual |

**El primer consejo** es que la PBX escriba un identificador de la llamada que recibe en la llamada que hace. Entonces no hay que estimar nada. Vea [cómo hacerlo](../administration/correlation-settings.md#que-la-pbx-lleve-un-identificador).

## Métodos determinísticos

### Encabezado

```mermaid
sequenceDiagram
  participant A as Quien llama
  participant P as PBX
  participant B as Agente
  A->>P: INVITE, Call-ID first@example.com
  P->>B: INVITE, Call-ID second@example.com, X-CID: first@example.com
  Note over A,B: El encabezado nombra al primer leg: una llamada completa
```

Dos legs se vinculan cuando ambos tienen el mismo valor, o cuando el valor en uno es el Call-ID del otro. Las mayúsculas y las minúsculas son distintas, y los espacios alrededor del valor no cuentan. `Session-ID` tiene dos identificadores, como dice la RFC 7989, y basta con que uno sea común.

Algunos equipos ponen el mismo valor en todas las llamadas. Un valor que tienen más legs de los que puede tener una llamada, o que vuelve después de que terminaron sus llamadas, **se aparta**: no vincula nada, y lo que había vinculado se retira. La [configuración](../administration/correlation-settings.md#valores-de-encabezados-que-no-se-usan) muestra estos valores.

### Replaces

En una transferencia atendida, el INVITE nuevo nombra el diálogo que reemplaza. Eso une la llamada nueva con la anterior, y el vínculo se marca como transferencia.

### Plataforma y externo

Una plataforma sabe qué canales unió. Aztarn puede [preguntarle a un Asterisk](../integrations/correlation-sources.md#asterisk), con una cuenta que solo puede leer, o [recibir pares](../integrations/correlation-sources.md#enviar-pares) de Call-ID de cualquier otro programa.

## Media

Una PBX que reenvía el audio sin convertirlo envía las mismas cargas. El agente calcula un hash de las primeras de cada flujo, y el colector busca hashes iguales que entran a un host en un leg y salen de él en otro.

```mermaid
flowchart LR
  A[Quien llama] -- "leg 1: hashes 7 3 9 4" --> P[PBX]
  P -- "leg 2: hashes 7 3 9 4" --> B[Agente]
```

- **Una llamada que esperó en una cola** empezó mucho antes que su segundo leg. Cuando empieza un flujo, el agente mira además durante un segundo los flujos en curso del otro lado del host, y compara el audio de ese momento.
- **El silencio** no dice nada, porque todo silencio es igual. La comparación espera a que haya audio.
- **La misma grabación** en varias llamadas a la vez da varios candidatos igual de cercanos. Entonces no se crea ningún vínculo.
- El vínculo es *probable*, con la proporción de cargas iguales. No se guarda ni se envía ninguna carga, solo sus hashes: vea [Cómo funciona el agente](../overview/agent.md#la-excepción-acotada-del-payload).

Los hashes vienen de los agentes de Aztarn. Las fuentes HEP no los envían.

## Similitud

Compara lo que hacen dos legs: sus números, cuándo empezó, timbró, se contestó y terminó cada uno, los puertos del host y los silencios. Está desactivada hasta que un administrador la active, porque es una estimación. Solo se comparan legs que se encuentran en un mismo host y que se contestaron o terminaron con 3 segundos de diferencia como máximo.

| Señal | Peso al principio |
|---|---|
| Números | 25 |
| Fin | 20 |
| Inicio | 15 |
| Respuesta | 15 |
| Timbre | 10 |
| Silencios | 10 |
| Puertos | 5 |

Cada señal da de 0 a 1, y el **puntaje** es su media con estos pesos. Una señal que no se observó no cuenta, y con menos del 60 por ciento del peso no hay puntaje. Un vínculo necesita un puntaje de 75 %, y 10 puntos sobre el siguiente candidato. Dos personas que llaman al mismo número en el mismo momento se parecen entre sí: entonces no hay vínculo.

**El puntaje no es una probabilidad.** Un puntaje de 80 % no significa que 80 de cada 100 vínculos así sean correctos. [Cómo leerlo](../user-guide/correlation.md#leer-la-confianza) lo explica mejor.

### Qué precisión tiene

Medido con los valores iniciales en 10.000 pares de legs generados, a través de una PBX que no conserva ningún identificador: se vinculó el 83 % de los pares, y 1 de 8.337 vínculos unió dos llamadas distintas. El conjunto tiene esperas en una cola, menús, números que la PBX cambia, llamadas simultáneas a un mismo número y mensajes perdidos.

**El conjunto es sintético.** Su tráfico puede dar otras cifras. Revise los vínculos que crea, y [recalibre](../user-guide/correlation.md#recalibrar) con ellos.

Un vínculo encontrado mientras las llamadas seguían puede retirarse cuando lo que se observa después lo hace dudoso, por ejemplo cuando otro leg se parece tanto. La página de la llamada lo conserva, con el motivo.

## Cuándo se comparan dos legs

- Un leg se compara mientras está en curso y hasta 5 minutos después de cerrarse (`correlation.window`). Los pares de otro programa alcanzan a llamadas de las últimas 24 horas.
- Un vínculo aparece en los 5 segundos siguientes a su evidencia.
- Dos legs pueden estar vinculados a través de un tercero. Cuando una parte de ese camino es solo probable, el leg se muestra como probable, con la confianza más baja del camino.

## Cuando no hay vínculo

La página de una llamada dice, para cada método, si comparó la llamada sin encontrar un vínculo o si no pudo evaluarla:

| Motivo | Qué significa |
|---|---|
| el método está desactivado | Se desactivó, o no tiene ninguna fuente |
| varios candidatos se parecen por igual | Ninguno superó al siguiente por el margen |
| muchas llamadas tienen el mismo valor | El valor del encabezado se apartó |
| el códec cambia entre los legs | La PBX convierte el audio, así que sus cargas son distintas |
| los medios están cifrados | SRTP: las cargas no se pueden comparar |
| no se observaron medios | La media no pasó por un nodo con agente |
| ningún nodo observó los medios de dos legs por un mismo equipo | Se observó la media de un solo lado |
| todos los medios observados fueron silencio | No hubo audio para comparar |
| se observaron muy pocas señales | Menos del 60 por ciento del peso de la similitud |
| el reloj de un nodo no tiene una corrección conocida | No se pueden comparar los tiempos de los legs |
| la fuente no estaba conectada | La plataforma no respondió durante la llamada |
| se alcanzó un límite | Más candidatos de los que se pueden comparar |
| el colector tenía demasiado trabajo en ese momento | Recibir y guardar llamadas está primero |

## Vea también

- [Revisar los legs vinculados](../user-guide/correlation.md)
- [Configuración de la correlación](../administration/correlation-settings.md)
- [Plataformas y pares](../integrations/correlation-sources.md)
