---
title: Lenguaje de búsqueda
section: 6
status: complete
source_sha256: 9ae55790ff0def5c22a9382fc953070751e822a984fe89d5ec22d40f160cfe73
---

# Lenguaje de búsqueda

Una línea de texto encuentra llamadas: condiciones de la forma `campo:valor`, una al lado de la otra. El mismo lenguaje sirve para las llamadas guardadas, las llamadas en curso y las solicitudes fuera de llamadas. Esta página lo explica; la [guía de la API](../integrations/api-guide.md) muestra cómo enviarlo. La interfaz web, que llega con la especificación 005, también lo usa.

## Para empezar

| Para encontrar | Escriba |
|---|---|
| Llamadas a un número, por sus últimos dígitos | `to:*0142` |
| Llamadas desde o hacia un número, completo | `number:1155550142` |
| Llamadas que terminaron con un error de un servidor | `code:>=500` |
| Llamadas que pasaron por un nodo | `node:edge-a` |
| Llamadas desde una dirección o una red | `src:192.0.2.0/24` |
| Una llamada por su Call-ID | `callid:first@example.com` |
| Llamadas contestadas de menos de 5 segundos | `duration:<5s` |
| Llamadas que tardaron en sonar | `srd:>3s` |

Una consulta vacía encuentra todas las llamadas del rango de tiempo.

## Combinar condiciones

```text
to:*0142 code:486
from:1155* -node:edge-b
code:486 OR code:603
(src:192.0.2.0/24 OR dst:192.0.2.0/24) release:network
from:1155* code:>=500 duration:<3s -ua:"probe"
```

- Una al lado de la otra: se tienen que cumplir todas.
- `OR`, en mayúsculas: alcanza con una. Une menos que la cercanía, así que agrupe con paréntesis.
- `-` antes de una condición o de un paréntesis: no se tiene que cumplir.
- Un valor con espacios va entre comillas: `ua:"Example PBX"`. Dentro de las comillas, escriba `\"` para una comilla y `\\` para una barra invertida.

Un texto sin campo se rechaza, porque adivinar el campo ocultaría qué se buscó.

## Valores

**Los números** se comparan por sus dígitos, así que los espacios, los guiones y el `+` no importan. `*` representa cualquier serie de dígitos, al principio, al final o en ambos lados:

```text
from:54115555*
to:*0142
number:*5550*
to:"+54 11 5555-0142"
```

Para la parte de usuario exactamente como se capturó, con letras y sus mayúsculas, use `from.raw` y `to.raw`.

**Los textos** ignoran las mayúsculas de las letras A a Z, salvo en `callid`, `from.raw` y `to.raw`. El valor completo tiene que ser igual, a menos que haya un `*`. `ua` es distinto: alcanza con una parte del User-Agent.

**Las comparaciones** sirven para números enteros, decimales y duraciones. Un rango incluye sus dos extremos:

```text
code:400..499
loss:>1.5
duration:1m..5m
srd:>=250ms
```

Las duraciones se escriben con `ms`, `s`, `m` o `h`. Sin unidad son segundos.

**Las direcciones** pueden ser una sola o un bloque, de IPv4 o IPv6:

```text
src:192.0.2.10
ip:198.51.100.0/24
dst:2001:db8::/32
```

## Lo que no se midió

Una llamada puede no tener un valor: una llamada sin RTP no tiene pérdida, y una que nadie contestó no tiene duración. Esa llamada nunca cumple una condición sobre ese campo, ni siquiera negada. `none` la encuentra:

```text
number:none
-loss:none
code:200 codec:none
```

Algunos campos están definidos y esta versión no los mide, como `mos`. Un filtro sobre ellos no encuentra nada, y la respuesta los nombra en `not_measured`, para que un resultado vacío no se tome por una ausencia de llamadas.

## Solicitudes fuera de llamadas

Los registros SIP y otras solicitudes fuera de llamadas tienen su propia búsqueda, con menos campos y con `method`. Encuentra lo que el colector guardó completo: solicitudes de fuentes HEP, con `non_invite.store_full`. Las solicitudes que observan los agentes se cuentan y no se guardan.

```text
method:REGISTER code:403
method:OPTIONS src:192.0.2.0/24
```

## Rango de tiempo

Una búsqueda cubre un rango de tiempo. Si no lo indica, es la última hora (`search.default_range`), y como máximo 7 días (`search.max_range`). Una búsqueda que exige un número completo o un Call-ID completo, como `number:1155550142`, puede cubrir todo lo guardado.

Los resultados son las llamadas más nuevas primero. Una búsqueda tiene un límite de tiempo (`search.timeout`, 10 segundos). Cuando se alcanza, recibe lo que se encontró, marcado como parcial, con la hora desde la cual están todas las coincidencias. La búsqueda se puede continuar desde ese punto.

## Qué es rápido

Un índice responde por sí solo a estas, sobre cualquier cantidad de llamadas: `from`, `to` y `number`, completos o con un `*`; un `callid` completo; `src`, `dst` e `ip`; y `code`. Las demás condiciones leen las llamadas del rango una tras otra. Al lado de una rápida cuestan poco:

```text
to:*0142 ua:"Example PBX"
```

Para acelerar una búsqueda, acorte el rango o agregue una condición rápida. La respuesta es la misma en ambos casos.

Un texto dentro de los mensajes, como el contenido de un encabezado, lo encuentra una [búsqueda profunda](deep-search.md).

## Cuando una consulta no es válida

El error da la posición de la primera parte que no es válida, y qué lo sería:

| Consulta | Motivo |
|---|---|
| `to:` | Falta el valor |
| `1155550142` | No hay un campo. Escriba `number:1155550142` |
| `too:*0142` | Campo desconocido; se listan los nombres más parecidos |
| `method:REGISTER` en una búsqueda de llamadas | El campo pertenece a otra búsqueda |

Las llamadas en curso responden al mismo lenguaje, vea [Seguir llamadas en vivo](../integrations/api-guide.md#seguir-llamadas-en-vivo).

Todos los campos, con su tipo, sus operadores y dónde funcionan, están en la [referencia de la API](../reference/api.md#campos-de-búsqueda).
