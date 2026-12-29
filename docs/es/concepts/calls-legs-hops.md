---
title: Llamadas, legs y saltos
section: 2
status: complete
source_sha256: 63b15076ca45867e155ac8995fedbf72445d4c628ebf3ab1766b27cdc7638947
---

# Llamadas, legs y saltos

Una llamada telefónica que pasa por una central casi nunca es una sola llamada para SIP. Esta página tiene las palabras que Aztarn usa para sus partes.

## Las partes

| Palabra | Qué es |
|---|---|
| **Salto** | Un mensaje visto por un nodo: un INVITE, un `200 OK`, un BYE. Cuando dos nodos ven el mismo mensaje, son dos observaciones de él |
| **Llamada**, o **leg** | Todo lo que tiene el mismo Call-ID: sus mensajes, su media y sus mediciones. La lista de la búsqueda tiene una fila por cada una |
| **Llamada completa** | Los legs que van juntos: lo que quien llamó nombraría como "mi llamada" |

Un equipo que solo pasa los mensajes, como un proxy SIP, conserva el Call-ID. La llamada sigue siendo un leg, visto en varios puntos. Un equipo que termina una llamada y empieza otra, como una central o un SBC, usa otro Call-ID del otro lado. Eso es un **B2BUA**, y crea legs.

```text
 quien llama     central           agente
   |   leg 1        |                |
   |--------------->|   leg 2        |
   |                |--------------->|  486 Busy Here
   |                |
   |                |   leg 3              operador
   |                |------------------------>|
```

Estos tres legs tienen tres Call-ID. Aztarn guarda tres llamadas y las vincula, para que pueda abrir cualquiera de ellas y ver las otras.

## Vínculos entre legs

Un vínculo dice que dos legs son parte de la misma llamada completa. Siempre dice cómo se sabe:

- **Determinístico**: lo dice un identificador en los mensajes, o la propia plataforma.
- **Probable, 82 %**: nada nombra al otro leg, y lo que se observó de ambos se parece: su audio, o sus números y sus tiempos. El porcentaje dice cuánto, y el vínculo nunca se muestra sin él.

Dos legs pueden estar vinculados a través de un tercero: cuando el leg 1 está vinculado con el 2, y el 2 con el 3, los tres son una llamada completa.

Cuando una llamada no tiene vínculos, su página dice qué observó cada método, o por qué no se pudo evaluar. "No se encontró un vínculo" y "nadie pudo comparar" son respuestas distintas.

## Dónde se observa

- Un **punto de captura** es una interfaz de red de un nodo donde el agente captura.
- Un **punto de observación** es un lugar del camino de un flujo donde se lo midió. Una llamada que pasa por dos nodos tiene dos puntos de observación, y así se puede saber qué ocurre entre ellos.

Los mensajes de un leg están en el orden en que ocurrieron las cosas: una respuesta nunca aparece antes que su pedido. Entre legs no existe esa regla, así que su orden es el de la [hora corregida](clocks-and-ordering.md).

## Qué puede ver

Una persona o un token puede estar limitado a algunos tenants, troncales o nodos. Entonces los legs que quedan fuera son un número, "2 legs más, fuera de lo que puede ver", sin ningún otro dato de ellos.

## Vea también

- [Detalle de llamada](../user-guide/call-detail.md#los-legs-de-una-llamada): los legs en la pantalla
- [Correlación](correlation.md): cómo vincula legs cada método
- [Glosario](../glossary/index.md)
