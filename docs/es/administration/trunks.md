---
title: Troncales y normalización
section: 7
status: complete
source_sha256: 4be851e9c7b3b71aaa63743e8b50b1c61eec5c28666805b8efea56f09607c18d
---

# Troncales y normalización

Una troncal es una conexión con un operador o un cliente. Con troncales definidas, las llamadas dicen de cuál vinieron y a cuál fueron, y las vistas las muestran por troncal.

Aztarn funciona sin ninguna. Las vistas muestran las llamadas por nodo, y la pantalla **Troncales** (`g` `t`) lista las direcciones con más llamadas, para elegir cuáles definir. Nada se convierte solo en troncal.

Quien puede ver llamadas ve las troncales, salvo quienes están limitados a algunos [tenants](tenants.md) o troncales, que ven solo las suyas. Definirlas necesita el permiso `settings.manage`, sin límites.

![Las troncales con sus llamadas en curso y su última hora](../images/trunks.png)

Cada troncal tiene sus llamadas en curso y el NER, ASR y media unidireccional de la última hora, que llevan a [su calidad en el tiempo](../user-guide/quality.md#una-troncal-en-el-tiempo).

## Definir una troncal

1. Abra **Troncales** y elija **Definir una troncal**, o **Definir** al lado de una dirección.
2. Escriba un nombre, como `carrier-a`. Lo usan las búsquedas y no se puede cambiar después. La etiqueta es lo que muestran las pantallas, y esa sí se puede cambiar.
3. Escriba las direcciones, una línea para cada una.
4. Elija **Vista previa**. Muestra qué haría la troncal con las llamadas del último día, sin guardar nada.
5. Elija **Guardar**.

Una línea empieza con una dirección o una red. El resto es opcional, y tiene que coincidir todo. Basta una línea para que una llamada coincida:

```text
198.51.100.0/24
203.0.113.7 port=5060,5080-5090
192.0.2.0/24 node=edge-a
192.0.2.0/24 header=X-Tenant:acme
192.0.2.0/24 header=X-Tenant:acme*
```

El encabezado es uno del INVITE. Con `*` al final, su valor empieza así. Es la última parte de la línea, porque su valor puede tener espacios.

## Qué troncal recibe una llamada

Cada lado de una llamada tiene como máximo una:

- **Entrante**: la primera dirección que envió el INVITE y coincide con una troncal.
- **Saliente**: la dirección de la rama que respondió o, sin respuesta, de la última que se intentó.

Las direcciones de sus propios servidores no coinciden con nada, y no molestan. Una llamada que vino de una troncal y fue a otra cuenta en las dos, y una vez en los totales.

Cuando varias troncales coinciden con la misma dirección, recibe la llamada la de **prioridad** más alta; después la de la red más larga, y después por el nombre. La vista previa lista las llamadas con las que coinciden varias. Para una troncal que tome lo que dejan las demás, use una prioridad de 1.

Una troncal que no está habilitada no recibe llamadas y conserva su definición.

## Escribir los números en una sola forma

El mismo número puede venir como `01144448888`, `1144448888` o `+541144448888`. Las reglas escriben sus dígitos en una sola forma, para que una búsqueda los encuentre todos:

```text
callee prefix=0 length=11 remove=1 add=54
callee length=10 add=54
both prefix=00 remove=2
```

| Parte | Significado |
|---|---|
| `caller`, `callee` o `both` | Qué número: el que llama, el llamado o ambos. Va primero |
| `prefix` | Cómo empiezan sus dígitos |
| `length` | Cuántos dígitos tiene: `10`, `8-12`, `8-` o `-12` |
| `remove` | Cuántos dígitos quitar del principio |
| `add` | Dígitos que poner delante |

Para cada número se usa la primera regla que corresponde, y solo esa: primero las de la troncal entrante, después las de la saliente, y después las generales de **Números y destinos**.

Lo que se capturó nunca cambia: la llamada muestra el número como vino, y `from.raw` y `to.raw` lo buscan.

## Grupos de destinos

En **Números y destinos**, un grupo tiene un nombre y cómo empiezan sus números llamados, en la forma que les dan las reglas:

```text
national: 54
mobile: 549
abroad: 1, 44, 55
```

Gana el comienzo más largo: `5491155550142` es `mobile`. La vista de calidad compara los grupos, y `destination:mobile` encuentra las llamadas.

## Cuándo se usa un cambio

Se usa antes de 5 segundos, en las llamadas que empiezan desde entonces. Una llamada en curso puede tomar su troncal saliente con su próxima respuesta. **Las llamadas almacenadas conservan las troncales, los números y los grupos que tenían**: un cambio no las reescribe. Para eso está la vista previa.

Si alguien más guardó mientras tanto, no se pierde nada: la página muestra lo que está guardado ahora debajo de lo que usted escribió. Cada cambio deja un [registro de auditoría](../security/audit-log.md) con los valores de antes y de después.

**Eliminar la troncal** también elimina sus valores propios de las [reglas](analysis-rules.md), lo que necesita el permiso `rules.manage`. Su nombre queda en las llamadas almacenadas, y las búsquedas las siguen encontrando.

## Buscar por troncal

| Para encontrar | Escriba |
|---|---|
| Llamadas por una troncal, de cualquiera de los dos lados | `trunk:carrier-a` |
| Llamadas que vinieron de ella | `trunk.in:carrier-a` |
| Llamadas que fueron a ella | `trunk.out:carrier-a` |
| Llamadas sin ninguna troncal | `trunk:none` |

## Qué no sabe la vista previa

Mira las 1000 llamadas almacenadas más nuevas del tiempo que usted elige, y las que están en curso. De una llamada almacenada usa el primer emisor y el último receptor, así que una troncal nueva puede tener más llamadas salientes de las que dice cuando las llamadas prueban varios operadores. Una línea con un encabezado necesita los mensajes de la llamada; lee los de 200 llamadas como máximo, y dice cuántas no pudo comparar.

## Con la API

`GET /trunks`, `GET /trunks/candidates`, `POST /definitions/preview` y `PUT /definitions` hacen lo mismo. Están en la [referencia de la API](../reference/api.md).
