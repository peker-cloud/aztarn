---
title: Tenants
section: 7
status: complete
source_sha256: 9f30173f59352ad22cc8d71bc21461c79715ba36dccd5441f5a03958866d3d3e
---

# Tenants

Un tenant es un cliente cuyas llamadas se mantienen separadas de las de los demás. Defina tenants cuando varios clientes usan la misma instalación y sus personas inician sesión en ella. Sin ellos, Aztarn funciona igual y no los menciona.

![Los tenants con sus troncales, sus nodos y sus llamadas en curso](../images/tenants.png)

## Un ejemplo con dos clientes

Una instalación lleva las llamadas de Acme y de Globex. Las de cada uno llegan por una troncal propia, `acme-in` y `globex-in`.

1. Defina las dos [troncales](trunks.md).
2. Abra **Acceso**, **Tenants**, y elija **Definir un tenant**. Nómbrelo `acme` y elija la troncal `acme-in`.
3. Elija **Vista previa**. Indica cuántas de las llamadas recientes serían de cada tenant, y cuántas de ninguno. Todavía no se guarda nada.
4. Elija **Guardar**, y haga lo mismo para `globex`.
5. En **Acceso**, abra la cuenta de cada persona de Acme y, en **Límites**, elija el tenant Acme.

Desde entonces ven solo las llamadas de Acme, en todas las pantallas y en la API. Una llamada de Globex responde lo mismo que una que no existe, y los nombres de Globex y de sus troncales no aparecen en ninguna parte.

Para esto hacen falta `users.manage` y una cuenta sin límites.

## Qué tenant recibe una llamada

- El de su **troncal entrante** y el de su **troncal saliente**. Cuando son distintos, la llamada pertenece a los dos.
- Cuando ninguna de las dos troncales pertenece a un tenant, el del **nodo** que observó primero la llamada.
- Si no, ninguno. Solo las personas sin límites ven esas llamadas. La última fila de la página, **Sin tenant**, las lista: úsela para encontrar lo que falta definir.

Una troncal o un nodo pertenece como máximo a un tenant. La búsqueda encuentra las llamadas de uno con `tenant:acme`, y las de ninguno con `tenant:none`.

Las llamadas conservan el tenant que tenían cuando terminaron. Un tenant que se define hoy tiene las llamadas desde hoy; a quien está limitado a él y pide un período anterior se le indica desde cuándo hay datos.

## Llamadas entre dos tenants

Cuando una llamada llega de Acme y sale hacia Globex, los dos participaron en ella. **Las personas de ambos la ven completa**, con sus números, direcciones, mensajes y mediciones. Cada una lee "Otra troncal" en lugar del nombre de la troncal del otro.

## Qué hace un límite

| Límite | La persona ve | Separa a los clientes |
|---|---|---|
| Tenants | Las llamadas de esos tenants | Sí |
| Troncales | Las llamadas que vinieron de esas troncales o fueron a ellas | Sí, por troncal |
| Nodos | Las llamadas que observó al menos uno de esos nodos | **No** |

Varios límites se suman: con un tenant y un nodo, la persona ve las llamadas del tenant y también las del nodo. Sin ningún límite, ve todo.

Un límite por nodos es para equipos que atienden algunos hosts. Una llamada que pasa por uno de esos nodos se ve completa, sea de quien sea, y no se oculta ningún nombre.

Con cualquier límite, una persona tiene además estas diferencias:

- Los legs de una llamada completa que quedan fuera de los límites son solo un número.
- Las solicitudes fuera de llamadas, como los registros, no tienen troncal ni tenant. Solo las da un límite por nodos.
- No se pueden dar los permisos que actúan sobre toda la instalación (AZ-1707). La tabla de [Usuarios y roles](users-and-roles.md#permisos) indica cuáles son.
- Una búsqueda guardada que comparte llega solo a quienes ven al menos lo mismo. Una que nombra una troncal, un tenant o un nodo que alguien no puede conocer no llega a esa persona, la comparta quien la comparta.

## Estadísticas de cada tenant

[La calidad y las llamadas simultáneas](../user-guide/quality.md) se pueden dividir **por tenant**, y las personas de uno ven sus cifras en las mismas páginas: total, por troncal, por destino y por nodo. Las estadísticas por tenant empiezan cuando se define, y cada período conserva el tenant que tenían sus llamadas, aunque una troncal sea ahora de otro.

- Una llamada entre dos tenants cuenta en los dos, así que su suma puede superar el total. La página lo dice.
- Quien tiene **varios** límites, o un límite por varias troncales, puede contar una llamada más de una vez en una cifra. La página lo dice debajo. Con un solo tenant, cada llamada cuenta una vez.
- **Llamadas de hoy** y las llamadas por minuto del panel en vivo cuentan cada llamada una vez, sean cuales sean los límites. En un minuto con más combinaciones de origen y troncal que `limits.aggregate_keys`, el resto se cuenta sin decir de quién es: el panel avisa a las personas con límites que allí faltan llamadas.
- Un límite por troncales no tiene cifras por destino, porque no se guardan para los dos a la vez.

Las reglas de análisis pueden tener otros valores para un tenant: vea [Reglas de análisis](analysis-rules.md#valores-para-un-tenant-un-nodo-una-troncal-o-un-perfil).

## Alertas de cada tenant

Las [reglas de alerta](alerts.md) pueden ser por tenant, o solo para algunos. Las personas con límites ven las alertas sobre sus tenants, troncales y nodos, también en el historial, y el número junto a **Alertas** cuenta solo esas. Nada indica que haya otras. No ven las reglas, y con `alerts.silence` pueden silenciar solo lo suyo.

Para enviar a un cliente sus propias alertas, [reserve un destino](alerts.md#reservado-para-algunos-tenants) para él. Lo que recibe nunca tiene el nombre de otro cliente ni de sus troncales.

En Prometheus y Grafana los nombres de todos los tenants están juntos, y los tableros no tienen límites por persona: no dé acceso a ellos a los clientes.

## Cambiar o eliminar un tenant

Un cambio se aplica a las llamadas que empiezan desde entonces, y a las que están en curso a medida que avanzan. Quienes tienen límites y el panel en vivo abierto se conectan de nuevo por sí solos.

Si elimina un tenant, sus personas conservan el límite: ven las llamadas que se guardaron con su nombre, y ninguna nueva. Nadie ve más por eso. Lo mismo ocurre cuando se elimina una troncal que tiene un tenant.

Si crea otro tenant con un nombre que ya se usó, sus personas ven las llamadas anteriores que tienen ese nombre.
