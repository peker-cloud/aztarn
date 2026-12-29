---
title: Tableros de Grafana
section: 8
status: complete
source_sha256: 617a70fed60bd2993f6ac4a743a9e83873a9ef34b56b7db514e141b47e9e7eb6
---

# Tableros de Grafana

Cuatro tableros vienen con Aztarn, en inglés y en español. Leen las métricas desde Prometheus, así que primero [haga que Prometheus las recopile](../integrations/prometheus-grafana.md). Necesitan Grafana 10 o posterior, ningún complemento, y no hay que cambiar nada a mano.

## Importarlos

1. Obtenga los archivos en **Alertas**, **Destinos**, en **Archivos para Grafana y Zabbix**. O con un comando, en cualquier equipo que tenga el binario:

   ```bash
   aztarn collector integration-file
   aztarn collector integration-file grafana-traffic.json --url https://aztarn.example.com > grafana-traffic.json
   ```

   Sin un nombre los lista. `--url` es la dirección de Aztarn que abren las personas. Los archivos de la interfaz web ya la tienen cuando está configurado `alerts.public_url`.

2. En Grafana, abra **Dashboards**, **New**, **Import**, y elija el archivo.
3. En la parte superior del tablero, elija la fuente de datos si tiene más de un Prometheus.

Arriba están también la troncal, el tenant o el nodo; la **Ventana** sobre la que se calcula cada punto (15 minutos al principio); y la **Dirección de Aztarn**, para los vínculos.

## De un punto a sus llamadas

En un panel dividido por troncal, elija un punto y después **Llamadas en Aztarn**. La búsqueda se abre con esa troncal y el período del tablero. Quien la abre inicia sesión, y ve solo las llamadas que puede ver.

## Qué muestran

| Tablero | Para |
|---|---|
| Tráfico | Cuántas llamadas hay y cómo terminan: todo, y por troncal, tenant y nodo |
| Calidad de una troncal | Una o varias troncales: resultados, tiempo de establecimiento, duración y medios |
| Recepción | Si el colector recibe, conserva y almacena lo que llega, y lo que consume |
| Nodos | Lo que captura y consume cada agente |

### Tráfico y calidad

| Panel | Qué mide |
|---|---|
| Llamadas en curso | Las llamadas en curso en ese momento |
| Intentos en la ventana | Las llamadas que comenzaron en la ventana |
| Intentos terminados, por resultado | `answered`, la clase del código SIP, o `none`: terminó sin una respuesta final |
| ASR | Las respondidas, de todos los intentos terminados |
| NER | Los intentos que llegaron a la persona llamada: también ocupado, sin respuesta y rechazado |
| SRD | El tiempo desde el INVITE hasta la primera respuesta distinta de 100, de las llamadas respondidas. `p50` es la mediana; una de cada diez llamadas tardó más que `p90` |
| ACD | La duración media de las llamadas respondidas |
| Medios en un solo sentido, Sin medios | De las llamadas respondidas cuyos medios se pudieron observar en ambos sentidos |
| Pérdida de paquetes | Los perdidos de los paquetes RTP esperados, de todas las llamadas juntas |
| Jitter, promedio; MOS estimado, promedio | El promedio de las llamadas terminadas |

[Cómo se mide la calidad](../concepts/quality.md) tiene las definiciones exactas, y [Por qué un valor difiere del de Calidad](../integrations/prometheus-grafana.md#por-qué-un-valor-difiere-del-de-calidad), lo que aquí es distinto.

### Recepción

| Panel | Qué mirar |
|---|---|
| Mensajes recibidos | Por tipo, y de agentes o HEP |
| Descartes, por motivo | Está vacío mientras no se descarta nada. [Límites del colector](collector-limits.md) explica cada motivo |
| Agentes conectados, Llamadas en seguimiento | Un escalón hacia abajo es un nodo o una fuente que se detuvo |
| En espera de escritura | Crece mientras el almacenamiento está lento o no responde. El límite es `writeq.max_bytes` |
| Tiempo de escritura | Cuánto tarda el almacenamiento con un lote |
| Espacio libre del almacenamiento, Almacenado, por tipo | Cuánto dura el disco: consulte [Capacidad](capacity.md#disco) |
| Escrituras pausadas por el disco | 1 mientras no se almacena nada nuevo por el límite del disco |
| CPU, Memoria | Del colector, sin el servidor de base de datos |
| Alertas activas, sin silenciar | Por severidad |

### Nodos

| Panel | Qué mirar |
|---|---|
| Paquetes capturados | Por tipo, de cada nodo |
| Descartes, por motivo | Los paquetes que el agente o el kernel no conservaron |
| Diálogos en seguimiento, Flujos de medios en seguimiento | Lo que el agente tiene en memoria |
| CPU, Memoria | La carga en el equipo de la PBX |
| En espera de envío al colector | Crece mientras no se puede llegar al colector |
| Desfase del reloj | Respecto del colector. [Corrección de reloj y orden causal](../concepts/clocks-and-ordering.md) explica por qué importa |

Un nodo que no informa nada durante 5 minutos desaparece de estos paneles, para que sus últimos valores no se tomen por actuales.

## Colores

Los paneles no tienen umbrales, y por eso ningún valor se ve distinto de otro. Solo los resultados con un código de error (4xx, 5xx, 6xx) son rojos, como en las páginas de Aztarn. Para dar color a un panel según un valor que le importa, edítelo en Grafana y defina sus umbrales.

Para conservar sus cambios después de una actualización, guarde el tablero con otro nombre: importar un archivo otra vez reemplaza el que tiene el mismo identificador.
