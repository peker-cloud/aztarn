---
title: Revisar los hallazgos
section: 6
status: complete
source_sha256: 6994aeac82c5c756ba5c11a08a6663b41565710ede725e6cb9318e93022d81a5
---

# Revisar los hallazgos

Una [regla](../concepts/analysis.md) que encuentra algo en una llamada deja un hallazgo: qué se midió, el umbral, cuándo y dónde. **Hallazgos** lista las llamadas que tienen uno, primero las más nuevas, para no tener que abrir las llamadas una por una. Muestra y guarda lo que se encontró; no se bloquea, no se cambia ni se envía nada por eso.

![La lista de hallazgos](../images/findings.png)

Seleccione **Hallazgos**, o presione `g` y después `f`. Empieza con lo pendiente de la última hora. Elija arriba:

| Opción | Qué hace |
|---|---|
| Estado | Vea [más abajo](#reconocer-lo-que-revisó). Sin elegir, lo pendiente |
| Regla | Llamadas con un hallazgo de esa regla |
| Severidad | Esa o una mayor |
| Otras condiciones | El [lenguaje de búsqueda](search.md), como `trunk:carrier-a` o `node:edge-a` |
| Período | Las últimas horas o días, o entre dos horas |

Un mismo hallazgo tiene que tener el estado, la regla y la severidad. La llamada aparece entonces con todos sus hallazgos, también los que no pidió.

La búsqueda encuentra las mismas llamadas con `finding:media.loss` y `severity:warning`, pero no sabe quién las revisó.

Una severidad tiene color solo cuando un administrador [definió o confirmó](../administration/analysis-rules.md#confirmar-los-umbrales) el umbral. Los códigos de error SIP siempre están en rojo.

## Reconocer lo que revisó

En la llamada, **Reconocer** debajo de un hallazgo indica a todos que alguien lo revisó, con una nota si quiere, de hasta 500 caracteres.

- Vale para todos los hallazgos de esa regla en esa llamada.
- Salen de la lista de pendientes de todos. La llamada y la lista muestran quién lo hizo, cuándo, y la nota.
- El hallazgo no cambia, y las estadísticas tampoco.
- **Volver a dejar pendiente** lo deshace. Si dos personas lo hacen al mismo tiempo, vale lo último.

| Estado | Qué hallazgos |
|---|---|
| Pendientes | Nadie los reconoció, y no están suprimidos |
| Reconocidos | Alguien lo hizo |
| Suprimidos | Terminaron durante una [supresión](#suprimir-una-regla-por-un-tiempo) |
| Todos | Cualquiera |

Necesita el permiso `findings.acknowledge` ([tokens](../administration/sso-and-tokens.md)). Deja un [registro de accesos](../security/audit-log.md#registro-de-accesos), sin la nota. Una llamada que se trajo del archivo no puede reconocerse: es una copia para leer.

Un reconocimiento se guarda con su llamada y se borra con ella.

## Suprimir una regla por un tiempo

Cuando espera hallazgos, como los de una troncal en mantenimiento, suprima la regla durante ese tiempo. En la llamada, **Suprimir por un tiempo** debajo del hallazgo ofrece los nodos y las troncales de la llamada. En **Reglas**, la lista **Supresiones** tiene todos los nodos y troncales.

| Campo | Qué escribir |
|---|---|
| Se aplica a | Toda la instalación, un nodo o una troncal |
| Desde | Vacío para empezar ahora. Una hora posterior la planifica |
| Durante | De una hora a un año. Siempre termina sola |
| Motivo | Opcional. Lo lee cualquiera que vea las reglas |

Mientras dura, las llamadas que terminan se analizan como siempre. Los hallazgos de esa regla se guardan marcados con la supresión, no están pendientes y no dan severidad a la llamada. Los hallazgos hasta ahora de las llamadas en curso también se marcan. Las llamadas que ya habían terminado no cambian, y tampoco las estadísticas, que no dependen de las reglas.

La regla dice que está suprimida, dónde y hasta cuándo. **Terminar ahora** la termina antes de tiempo. Una supresión queda en la lista 30 días después de terminar, y puede haber 500 en ella.

Necesita el permiso `rules.manage` en un token sin límite de nodos. Crear y terminar una dejan un registro en el [registro de auditoría](../security/audit-log.md).

Para deshabilitar una regla de forma permanente en un nodo o una troncal, [cambie la regla](../administration/analysis-rules.md#valores-para-un-tenant-un-nodo-una-troncal-o-un-perfil) ahí.

## Con la API

`GET /findings`, `PUT` y `DELETE /calls/{uuid}/findings/{rule}/acknowledgement`, y `GET` y `POST /suppressions` hacen lo mismo desde un programa. Vea la [referencia](../reference/api.md).
