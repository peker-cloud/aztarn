---
title: Nodos y enrolamiento
section: 7
status: complete
source_sha256: 7b882af74076160a3d7b60bcadbf529200155f1595075fd86b39d1f0eddf50b3
---

# Nodos y enrolamiento

Un nodo es un agente o una fuente HEP que envía datos al colector. La pantalla **Nodos** los lista, los agrega y los revoca. La pantalla **Sistema** muestra el estado del colector. Los comandos en el servidor hacen lo mismo: vea [Agentes: enrolamiento y estado](../operations/collector-agents.md).

## Quién puede hacerlo

| Acción | Permiso |
|---|---|
| Ver los nodos | `calls.view`. Con un [límite](tenants.md#qué-hace-un-límite) por nodos, solo esos |
| Agregar un agente, preparar una fuente HEP, revocar | `nodes.manage`, sin límite a nodos |
| Ver el estado del sistema y sus avisos | `settings.manage`, sin límite a nodos |

Lo que una persona no puede hacer no se ofrece, y el colector lo rechaza cuando se pide directamente. Una pantalla de monitoreo no tiene ninguna de estas páginas.

## La lista

![Dos agentes y una fuente HEP en la lista de nodos](../images/nodes.png)

| Columna | Significado |
|---|---|
| Entrada | Agente o HEP, y cómo se autentica el nodo: un certificado, una clave o nada |
| Estado | Un agente está conectado, desconectado o revocado. Una fuente HEP está recibiendo, o inactiva tras cinco minutos sin paquetes |
| Últimos datos | Cuándo llegaron los últimos datos |
| Desfase del reloj | Cuánto se aparta el reloj del nodo, y si lo midió el agente o lo estimó el colector. Vea [Corrección de reloj](../overview/collector.md#corrección-de-reloj) |
| Descartado por el nodo | Lo que el agente descartó desde que inició, por motivo, con los nombres de sus [métricas](../reference/metrics.md) |
| Certificado válido hasta | Los agentes lo renuevan solos |

## Agregar un agente

1. [Instale el paquete](../installation/agent.md) en el servidor del agente.
2. En **Nodos**, abra **Agregar un agente**. El nombre del nodo es opcional: con uno, solo ese nombre puede usar el token.
3. Revise la dirección del colector. Es la primera de `agents.server_names`, y el servidor del agente debe alcanzarla.
4. Elija por cuánto tiempo vale el token, y créelo.
5. Ejecute el comando de la página en el servidor del agente:

```bash
sudo aztarn agent enroll --collector collector.example.com:9060 --token TOKEN
```

El token se muestra solo esta vez, y un agente puede usarlo una vez. Si lo pierde, cree otro: el primero vence solo. La auditoría tiene el ID del token y quién lo creó, no el token.

## Preparar una fuente HEP

Las fuentes HEP están en la configuración del colector, así que la página no crea nada. **Preparar una fuente HEP** escribe qué hacer, en orden:

![Los pasos para una fuente HEP, con su clave](../images/hep-source.png)

1. El comando que guarda la clave en el colector.
2. Las líneas para `collector.yaml`, y si necesitan una recarga o un reinicio.
3. El comando de heplify para la fuente, o los valores para otro programa.

La clave la genera su navegador. No se envía al colector ni está en la dirección de la página, así que se muestra solo mientras la página está abierta. Recargar genera otra clave: copie los dos comandos de la misma página. Sin JavaScript la página tiene `KEY` donde usted escribe una.

[Fuentes HEP](../installation/hep-sources.md) explica cada valor, los transportes y las fuentes sin clave.

## Revocar un agente

**Revocar** pregunta primero, con el nombre del nodo. Después su sesión termina, su certificado se rechaza y la auditoría registra quién lo hizo. Lo que el nodo envió sigue almacenado. Para conectarlo otra vez, enrólelo con un token nuevo.

Para terminar una fuente HEP, quite su entrada de `hep.sources` y recargue el colector.

## El estado del sistema

**Sistema** muestra el colector, su almacenamiento y los últimos 200 eventos: lo que se midió, junto a su umbral y con su [código](../reference/error-codes.md). Los eventos se guardan en memoria desde que inició el colector; el log los tiene todos.

![El estado del colector y sus últimos eventos](../images/system.png)

Estos avisos aparecen en todas las pantallas de una persona con `settings.manage`, con un enlace al detalle:

| Aviso | Mientras |
|---|---|
| Las escrituras en el almacenamiento están en pausa | Se alcanzó un límite de `storage.disk` |
| El almacenamiento no acepta escrituras | La última escritura falló; las llamadas que terminan esperan en la cola de escritura |
| Fin del certificado de la API | Desde 14 días antes |
| Los archivos nuevos del certificado no se pueden usar | Sigue en uso el certificado anterior |
| Se descartaron datos, o se eliminaron antes de tiempo | 24 horas tras el último evento |

[Diagnóstico del colector](../operations/collector-troubleshooting.md) tiene los pasos para cada uno.
