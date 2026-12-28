---
title: Legs vinculados
section: 6
status: complete
source_sha256: 767a1c915f0f0fdde4d1d07684061a1e972f9fb0c3e0670015ccbc5b857fddf1
---

# Legs vinculados

Una llamada que pasa por una PBX es varias llamadas para la red, sus [legs](../concepts/calls-legs-hops.md). Aztarn los vincula, y dice cómo lo sabe. Esta guía trata de los vínculos que solo son probables: cómo leerlos, y cómo decir si son correctos.

## Encontrar una llamada completa

- En el panel en vivo y en los resultados de una búsqueda, una llamada con legs vinculados tiene una marca como *3 legs*. Selecciónela para abrir la llamada completa.
- `group:` en la [búsqueda](search.md#los-legs-de-una-llamada-completa) encuentra todos los legs de una llamada, y se puede combinar con otras condiciones.
- La página de una llamada tiene [sus legs](call-detail.md#los-legs-de-una-llamada), y lleva a la llamada completa.

## Leer la confianza

| Dice | Significa |
|---|---|
| Determinístico | Un identificador une los legs: un encabezado, una transferencia, una plataforma u otro programa |
| Probable, 97 %, por los medios | El 97 % de las cargas que se podían comparar son iguales, y ningún otro leg se acercó tanto |
| Probable, 82 %, por similitud | El puntaje de sus números y tiempos es 82, y el siguiente candidato tenía al menos 10 puntos menos |

El porcentaje dice cuán fuerte es la evidencia. **No es la probabilidad de que el vínculo sea correcto**, y los de dos métodos no se pueden comparar. Debajo del vínculo está en qué se basa: ábralo antes de confiar en un vínculo probable.

## Revisar vínculos

**Legs vinculados**, en la lista de pantallas, tiene los vínculos probables que nadie revisó, los más nuevos primero. Elija arriba el tiempo, el estado, el método y la confianza por debajo de la cual listarlos. Conviene empezar por los más bajos.

![Un vínculo probable con sus dos legs, en qué se basa, y los botones para confirmarlo o rechazarlo](../images/linked-legs.png)

Cada vínculo tiene ambos legs lado a lado, en qué se basa, y **Ambos legs en un solo flujo**. Para decidir, mire si:

- el segundo leg empieza y termina cuando lo hace el primero,
- los números son los mismos, o uno que la PBX usa en su lugar,
- los mensajes de uno siguen a los del otro en el flujo.

Después seleccione **Confirmar** o **Rechazar**, con una nota si quiere:

- **Confirmado**: el vínculo queda, con su nombre y la hora.
- **Rechazado**: el vínculo deja de unir los legs, para todos. Sigue en la lista, y ni los medios ni la similitud vuelven a vincular esos dos legs.
- **Deshacer la revisión** devuelve el vínculo a como se encontró.

Vale lo que dijo la última persona. Cada revisión está en el [registro de auditoría](../security/audit-log.md). Necesita el permiso `correlation.manage`; quien puede ver ambos legs puede leer las revisiones. Ambas llamadas tienen que haber terminado.

Un vínculo determinístico también se puede rechazar. Si un encabezado une llamadas que no van juntas, cambie la [configuración](../administration/correlation-settings.md): así las corrige todas.

## Similitud

La similitud es para equipos que no conservan ningún identificador y convierten o cifran el audio, donde ningún otro método llega. Un administrador la activa en la [configuración](../administration/correlation-settings.md).

1. Actívela, y déjela trabajar algunos días.
2. Revise sus vínculos: confirme y rechace. No alcanza con revisar solo los incorrectos.
3. Recalibre.

### Recalibrar

**Pesos de la similitud**, desde la configuración, propone valores a partir de sus revisiones. Necesita al menos 50 vínculos confirmados y 50 rechazados.

Seleccione **Proponer valores**. La página tiene, para los valores en uso y para los propuestos:

- **Precisión**: de los vínculos que crearían, cuántos confirmaron las personas.
- **Encontrados**: de los vínculos confirmados, cuántos crearían.

Siete de cada diez vínculos revisados sirven para proponer, y los otros tres para medir, así que las cifras no son de los mismos vínculos de los que sale la propuesta. Un vínculo incorrecto pesa tanto como cuatro correctos que faltan.

Nada cambia hasta que seleccione **Aplicar la propuesta**. Vale para las próximas llamadas; los vínculos que existen quedan. **Valores iniciales y anteriores** permite volver a los últimos diez, o a los de una instalación nueva.

Solo se proponen los pesos y el puntaje. El margen no: cámbielo a mano si faltan vínculos porque dos candidatos están cerca uno del otro.

Los vínculos revisados son los que crearon los valores en uso. Un par que quedó fuera nunca estuvo en la lista, así que la propuesta no puede aprender de él, y *encontrados* no lo cuenta.

## Con la API

`GET /correlation/links` lista los vínculos, `PUT /calls/{uuid}/links/{other}/review` revisa uno, y `POST /correlation/recalibration` propone valores. Vea la [referencia de la API](../reference/api.md).

## Vea también

- [Métodos de correlación](../concepts/correlation.md): qué necesita cada uno, y qué no puede unir
- [Configuración de la correlación](../administration/correlation-settings.md)
