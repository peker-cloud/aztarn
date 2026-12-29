---
title: Lenguaje de búsqueda
section: 6
status: complete
source_sha256: 4377b2f5e38efa27c9d3af3cac042ab16526d7591305584b46cadf4ce6612d14
---

# Lenguaje de búsqueda

Una línea de texto encuentra llamadas: condiciones de la forma `campo:valor`, una al lado de la otra. El mismo lenguaje sirve para las llamadas guardadas, las llamadas en curso y las solicitudes fuera de llamadas. Esta página lo explica; la [guía de la API](../integrations/api-guide.md) muestra cómo enviarlo, y [Pantallas](screens.md#búsqueda) cómo buscar con el navegador.

## Para empezar

| Para encontrar | Escriba |
|---|---|
| Llamadas a un número, por sus últimos dígitos | `to:*0142` |
| Llamadas desde o hacia un número, completo | `number:1155550142` |
| Llamadas que terminaron con un error de un servidor | `code:>=500` |
| Llamadas que pasaron por un nodo | `node:edge-a` |
| Llamadas desde una dirección o una red | `src:192.0.2.0/24` |
| Llamadas por una [troncal](../administration/trunks.md), de cualquiera de los dos lados | `trunk:carrier-a` |
| Llamadas que no tuvieron troncal | `trunk:none` |
| Llamadas de un [tenant](../administration/tenants.md) | `tenant:acme` |
| Llamadas a un grupo de destinos | `destination:mobile` |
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

Un texto sin campo se rechaza, porque adivinar el campo ocultaría qué se buscó. La [pantalla de búsqueda](screens.md#búsqueda) agrega el campo a un texto que es solo un número o un Call-ID, y lo muestra.

## Valores

**Los números** se comparan por sus dígitos, así que los espacios, los guiones y el `+` no importan. `*` representa cualquier serie de dígitos, al principio, al final o en ambos lados:

```text
from:54115555*
to:*0142
number:*5550*
to:"+54 11 5555-0142"
```

Cuando hay [reglas para la forma de los números](../administration/trunks.md#escribir-los-números-en-una-sola-forma), un número completo encuentra las llamadas en las dos formas: como usted lo escribe y como lo escriben las reglas generales. Un número con `*` se busca solo como usted lo escribe, así que use la forma que dan las reglas.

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

**El fin de una llamada** tiene un campo propio. El período de una búsqueda es sobre cuándo comenzaron las llamadas; `ended` encuentra las que terminaron en un período, sin importar cuándo comenzaron. Lo usan los vínculos de las [alertas](../administration/alerts.md):

```text
ended:2026-01-05T10:00:00Z..2026-01-05T10:05:00Z
```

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

## Los legs de una llamada completa

`group:` con el identificador de cualquier leg, como está en la dirección de su página, encuentra todos los [legs](../concepts/calls-legs-hops.md) vinculados con él, también los que están en curso. Se puede combinar con otras condiciones, y abarcar varios días:

```text
group:0198c2de-7a10-7b31-9f6e-2d1f6a3b5c40 code:>=500
```

Cuando su token no puede ver el leg que nombra, no se encuentra nada, como si no existiera. `group:none` se rechaza: para saber que una llamada no tiene vínculos habría que leer todas las del intervalo.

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

Un índice responde por sí solo a estas, sobre cualquier cantidad de llamadas: `from`, `to` y `number`, completos o con un `*`; un `callid` completo; `src`, `dst` e `ip`; `code`; y `trunk`, `trunk.in` y `trunk.out`. Las demás condiciones leen las llamadas del rango una tras otra. Al lado de una rápida cuestan poco:

```text
to:*0142 ua:"Example PBX"
```

Para acelerar una búsqueda, acorte el rango o agregue una condición rápida. La respuesta es la misma en ambos casos.

Un texto dentro de los mensajes, como el contenido de un encabezado, lo encuentra una [búsqueda profunda](deep-search.md).

## Guardar una búsqueda

Una búsqueda que repite se puede guardar con un nombre.

### Con la pantalla

Ejecute la búsqueda, seleccione **Guardar esta búsqueda** y póngale un nombre. Elija si su período cuenta hacia atrás desde el momento en que alguien la ejecuta, o es siempre el que está en pantalla. Si no marca **La ven todos los que pueden ver llamadas**, solo usted la ve.

Aparece en la barra lateral de todas las pantallas, primero las suyas y después las que otros comparten, con su propietario. La barra tiene hasta 20; la pantalla de búsqueda sin una búsqueda las tiene todas, con su consulta y su período.

Para cambiar una, ábrala, cambie las condiciones o el período, busque, y seleccione **Cambiar**: guarda lo que está en pantalla. La página avisa cuando eso no es lo que está guardado. Si mientras tanto cambió la búsqueda en otra ventana, nada se sobrescribe: la página muestra cómo está guardada ahora y pregunta de nuevo.

### Con la API

Los ejemplos usan el comando `api` de la [guía de la API](../integrations/api-guide.md#crear-un-token):

```bash
api http://127.0.0.1:9063/api/v1/saved-searches -H 'Content-Type: application/json' -d '{"name": "Busy, last day", "query": "code:486", "last": "24h", "shared": true}'
```

```json
{
  "id": "0198…", "name": "Busy, last day", "query": "code:486", "range": {"last": "24h", "from": null, "to": null},
  "owner": {"kind": "token", "id": "5f0c…", "name": "dashboard"}, "shared": true, "version": 1, "error": null
}
```

`last` se calcula cada vez que la ejecuta. Para un rango fijo use `from` y `to`. Ejecútela con su `id`:

```bash
api http://127.0.0.1:9063/api/v1/saved-searches
api -G http://127.0.0.1:9063/api/v1/calls -d saved=SAVED_ID
```

Todos los que pueden ver llamadas ven y ejecutan una búsqueda compartida. Los resultados siguen a quien la ejecuta, no al dueño: cada uno recibe solo las llamadas que puede ver. Sin `shared` solo la ve su dueño.

Solo el dueño la cambia o la borra. Un cambio reemplaza todos los valores y nombra la `version` que leyó, para que dos personas no se pisen los cambios:

```bash
api -X PUT http://127.0.0.1:9063/api/v1/saved-searches/SAVED_ID -H 'Content-Type: application/json' -d '{"name": "Busy, last hour", "query": "code:486", "last": "1h", "shared": true, "version": 1}'
api -X DELETE http://127.0.0.1:9063/api/v1/saved-searches/SAVED_ID
```

- Una persona o un token puede tener 100 (`saved_searches.max_per_owner`).
- **Cuando se elimina una cuenta, sus búsquedas privadas se borran**, y las compartidas pasan al administrador que la elimina. Mientras está deshabilitada, quedan todas.
- **Cuando se revoca un token sin titular, sus búsquedas privadas se borran.** Cuando vence quedan por 90 días, y vuelven a estar cuando se lo [renueva](../administration/sso-and-tokens.md#renovar-un-token). Las compartidas quedan, y quien tiene `settings.manage` puede borrarlas. Antes de reemplazar un token, comparta lo que quiere conservar, o guárdelo de nuevo con el nuevo.
- Cuando una versión posterior no puede leer una consulta guardada, la búsqueda queda como está y `error` dice por qué.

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
