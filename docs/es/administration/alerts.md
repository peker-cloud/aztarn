---
title: Alertas y destinos
section: 7
status: complete
source_sha256: 3685a5c31499dd958ca706bcbb7594d3ce920ea381df5951006d60385da40a73
---

# Alertas y destinos

Una alerta compara una medición con un umbral que usted define, y lo informa en la interfaz web y en las herramientas que ya usa: Alertmanager, Zabbix o cualquier programa que reciba un webhook. Informa qué se midió, sobre cuántas llamadas, y un vínculo a ellas. No nombra una causa y no cambia nada.

Después de la instalación no hay ninguna regla habilitada y no se envía nada a ninguna parte.

![Las alertas activas, con lo que midió cada una frente a su umbral](../images/alerts.png)

## Comience por las alertas sobre Aztarn

Estas reglas observan el colector y sus nodos: un nodo que no envía datos, un disco que se llena, datos que se descartaron. Sus umbrales no dependen de su tráfico, y por eso se habilitan juntas.

1. Abra **Alertas** y elija **Elegir las reglas sobre Aztarn**.
2. Cada regla muestra su umbral. Todas están elegidas: quite las que no quiera.
3. Elija los destinos, o ninguno. Sin destino, las alertas se muestran solo en estas páginas.
4. Elija **Habilitar las reglas elegidas**.

![Las reglas sobre Aztarn, antes de habilitarlas](../images/alerts-setup.png)

Después son reglas como cualquier otra. Cámbielas o deshabilítelas en **Reglas de alerta**.

Para esto hacen falta `alerts.manage`, que tiene el rol administrador, y una cuenta sin límites.

## Un ejemplo sobre llamadas

Usted quiere saber cuándo más del 3 % de las llamadas de una troncal tienen audio en un solo sentido.

1. Abra **Alertas**, **Reglas de alerta**, y en **Sobre las llamadas** elija la plantilla de audio en un solo sentido, o **Regla nueva**.
2. **Cuándo alerta**: una advertencia con 3 %, y crítica con 10 %.
3. **Ventana**: 5 minutos. El valor abarca las llamadas que terminaron en los últimos 5 minutos.
4. **Durante**: 5 minutos. El valor tiene que mantenerse por encima del umbral ese tiempo.
5. **Una alerta**: por troncal. Cada troncal tiene su propio valor y su propia alerta.
6. **Llamadas como mínimo**: 50. Con menos llamadas en la ventana, el valor no se compara.
7. Elija **Vista previa**. Lista las alertas que esta regla habría tenido en los últimos días. No se guarda ni se envía nada.
8. Elija los destinos y guarde.

![El formulario de una regla, con su vista previa](../images/alert-rule.png)

La alerta dice entonces:

```text
Audio en un solo sentido 4,8 % (umbral 3 %) en la troncal carrier-a, 6 de 125 llamadas en 5 min
```

**6** es un vínculo a esas seis llamadas. Quien puede verlas lee allí los números; la alerta no tiene ninguno.

Los valores de las plantillas son un punto de partida, no una recomendación. Una troncal hacia un centro de llamadas y otra hacia teléfonos móviles tienen valores habituales distintos: pruebe antes la regla con sus propias llamadas en la vista previa.

## Qué puede medir una regla

| Medición | Ejemplo | Base |
|---|---|---|
| Una métrica: ASR, NER, SER, SEER, ACD, MOS, intentos inefectivos, audio en un solo sentido, llamadas sin medios, pérdida de paquetes, tiempo de establecimiento, jitter | NER por debajo de 90 % por troncal | Llamadas terminadas |
| Intentos | Más de 500 intentos en 5 minutos desde una troncal | Intentos iniciados |
| Llamadas en curso | Más de 28 llamadas simultáneas en una troncal de 30 canales | Ahora |
| Códigos SIP, como número o como porcentaje | Más de 10 % de `5xx` por troncal | Llamadas terminadas |
| Hallazgos, de una regla del análisis o de cualquiera | Más de 5 llamadas con un hallazgo de severidad advertencia | Llamadas terminadas |
| Medios de las llamadas en curso | Más de 10 llamadas en curso con audio en un solo sentido | Ahora |
| Cambio respecto de la ventana anterior | Intentos 50 % por debajo de los de los 15 minutos anteriores | La del valor |
| Cambio respecto de las semanas anteriores | ASR 30 % por debajo del de la misma hora de las últimas cuatro semanas | La del valor |
| Intentos por encima de lo habitual a un grupo de destinos | Tres veces los intentos habituales a un grupo, y al menos 50 | Intentos iniciados |
| Sin llamadas donde suele haberlas | Ninguna en 15 minutos, donde las semanas anteriores tuvieron 20 | Intentos iniciados |

Y sobre el propio Aztarn:

| Medición | Alerta mientras |
|---|---|
| Nodo sin datos | Un agente o una fuente HEP no envió nada durante 5 minutos. Deje afuera los que suelen estar callados |
| Desfase del reloj de un nodo | Supera los 100 ms |
| Paquetes descartados por un agente, datos descartados por el colector | Se descartó algo en la ventana |
| Cola de escritura | Supera el 80 % |
| Almacenamiento sin escrituras, escrituras en pausa por el límite del disco | Es así |
| Espacio libre en disco | Está por debajo del 15 % |
| Mantenimiento del almacenamiento, días sin archivar | El último mantenimiento falló o está atrasado; un día no se pudo archivar |
| Certificado de la API | Vence en menos de 14 días, o no se puede usar |
| Conexión con una plataforma, proveedor de inicio de sesión, destino de alertas | Uno de ellos no responde |
| Registro de auditoría alterado | Se encontró uno alterado |

Lo que usted no usa, como un archivo de llamadas, se muestra como "No se aplica aquí".

### La base de un valor

Una regla sobre resultados o medios cuenta una llamada **cuando termina**. [Calidad](../user-guide/quality.md) la cuenta en el minuto en que **comenzó**. Las fórmulas son las mismas, pero los mismos cinco minutos pueden mostrar valores distintos. De los últimos minutos solo terminaron las llamadas cortas, que en su mayoría son las que nadie respondió; contar por el final evita una alerta cada vez que eso ocurre. Cada pantalla indica qué base usa.

### Cuándo no se compara

La página de las reglas indica por qué una regla no tiene un resultado ahora:

| Estado | Significado |
|---|---|
| Reuniendo datos | La regla, o el colector, comenzó hace menos de una ventana |
| Muy pocas llamadas para comparar | Menos que **Llamadas como mínimo**. Una llamada fallida de dos es 50 %, y dice poco |
| Fuera de su horario | Indica cuándo se evalúa otra vez |
| Sin evaluar | No existe una troncal o un nodo de la regla, no hay suficientes semanas anteriores, el almacenamiento no responde, o se alcanzó el límite de memoria |

Por eso una lista de alertas vacía también indica cuántas reglas se evaluaron y cuántas no.

![Las reglas con sus valores actuales y sus estados](../images/alert-rules.png)

## Umbrales y tiempos

- Un valor igual al umbral no lo cruza.
- Con dos umbrales, la alerta comienza con una severidad y puede subir o bajar.
- **Durante** es cuánto tiempo el valor tiene que mantenerse de ese lado antes de que comience la alerta, y **Termina después de**, cuánto tiempo tiene que haber vuelto antes de que termine. Los dos son 5 minutos si no los cambia. Evitan que un valor que se mueve alrededor del umbral inicie una alerta cada minuto.
- Con una ventana de 5 minutos y 5 minutos de **Durante**, una alerta comienza de 5 a 10 minutos después del cambio. Acorte los dos para saberlo antes, a cambio de más alertas que terminan solas.
- Los promedios, los porcentajes y los percentiles necesitan un mínimo de llamadas. Sin él, el ASR y el NER se mueven mucho de noche. Un **número** de llamadas no tiene mínimo.

## Solo para algunas llamadas

**Solo para** limita una regla a troncales, nodos, tenants o grupos de destinos. O dele una **búsqueda**, con las mismas palabras que en [Búsqueda](../user-guide/search.md):

```text
to:0800* node:edge-a
```

La regla conserva el texto: cambiar una búsqueda guardada no la cambia. La búsqueda se evalúa sobre cada llamada cuando termina, y por eso funciona con mediciones de llamadas terminadas, y no con semanas anteriores.

## Horario

Una regla sin horario se evalúa siempre. Con uno, solo en esas horas: por ejemplo, de lunes a viernes de 08:00 a 20:00 en `America/Montevideo`. Si el fin es anterior al comienzo, sigue hasta el día siguiente. Una alerta que está activa cuando termina el horario, termina con ese motivo.

Para la caída de llamadas de la noche, un horario suele ser más simple que un umbral más bajo.

## Vista previa

La vista previa calcula la regla sobre los últimos 7 días, o hasta 30, y lista las alertas que habría tenido. Usa el mínimo de llamadas, las dos duraciones y el horario, y no conoce los silencios.

Es una aproximación. Las estadísticas guardadas cuentan las llamadas por su comienzo, y con más de un día la vista previa avanza de a 15 minutos. Tres tipos de reglas no la tienen, porque las estadísticas no tienen lo que observan: las que tienen una búsqueda, las de llamadas en curso y las que son sobre el propio Aztarn.

## Silencios

Un silencio detiene las notificaciones durante un tiempo. Las alertas se siguen mostrando, aparte, y quedan en el historial. Úselo para un trabajo planificado.

![Un silencio para una troncal durante un trabajo planificado](../images/alerts-silences.png)

1. Elija **Silenciar…** en una alerta, o **Silencios**, **Silencio nuevo**.
2. Elija qué cubre: reglas, troncales, nodos, tenants, severidades. Una alerta tiene que coincidir con **todas** las listas en las que hay algo elegido.
3. Elija 1, 2, 4 u 8 horas, o escriba hasta cuándo. **Comenzar más tarde** lo planifica.
4. Escriba el motivo. Es obligatorio, y lo lee quien ve el silencio.

Un silencio dura como máximo 30 días y siempre termina solo. **Terminar ahora** lo termina antes. Si la alerta sigue activa cuando termina el silencio, se notifica en ese momento. Si terminó mientras tanto, a nadie se le informa de una alerta que no conocía.

Para esto hace falta `alerts.silence`, que tienen los roles operador, escucha y administrador. Alguien con [límites](tenants.md#qué-hace-un-límite) puede silenciar solo las alertas sobre sus propios tenants, troncales y nodos. Quién hizo un silencio, quién lo terminó y por qué está en la [auditoría](../security/audit-log.md).

## Recordatorios

Un destino recibe el comienzo de una alerta, un cambio de su severidad y su fin. Con **Recordar cada (horas)**, un webhook recibe además un recordatorio mientras la alerta sigue. Alertmanager y Zabbix repiten por sí mismos: configúrelo allí. Una alerta silenciada no tiene recordatorios.

## Historial

El **Historial de alertas** tiene las alertas terminadas, con su primer valor, el más alto y el último, el motivo por el que terminaron, los silencios que las cubrieron y lo que respondió cada destino. Se conserva 90 días (`storage.retention.alerts`) y como máximo 256 MiB (`alerts.history_max_bytes`). Una alerta que terminó y que un destino todavía no conoce también se muestra allí.

| Terminó porque | |
|---|---|
| El valor volvió a estar dentro del umbral | |
| Hubo muy pocas llamadas para medir | Durante al menos 30 minutos, o dos ventanas si es más |
| Su regla se cambió, se deshabilitó o se eliminó | Cambió lo que mide, sus umbrales o sus límites |
| Se eliminó aquello de lo que trataba | La troncal, el nodo o el tenant ya no existe |
| Terminó el horario de su regla | |
| Se restauró una copia de seguridad | |

Un reinicio del colector no repite notificaciones ni termina alertas. Las reglas sobre llamadas esperan una ventana completa e indican desde cuándo evalúan.

## Destinos

La dirección y el secreto de un destino están en la configuración del colector; las reglas que lo usan se eligen en la interfaz web. [Alertmanager, Zabbix y webhooks](../integrations/alerting.md) explica cada tipo.

```yaml
alerts:
  public_url: https://aztarn.example.com
  destinations:
    - name: chat
      kind: webhook
      url: https://hooks.example.com/aztarn
      secret_file: /etc/aztarn/webhook.secret
```

```bash
sudo systemctl reload aztarn-collector
sudo aztarn collector alerts test chat
```

`public_url` es la dirección que abren las personas: los vínculos de las notificaciones comienzan con ella. Sin ella, no tienen vínculo.

**Destinos** muestra si cada uno responde, su último error, lo que espera en su cola y las reglas que lo usan. **Enviar una prueba** envía un mensaje marcado como prueba.

- Un destino que no responde no demora a los demás ni la recepción de llamadas. Después de tres intentos fallidos se vacía su cola y se vuelve a intentar, como máximo cada 5 minutos. Cuando responde recibe el estado **actual**, no cada cambio que se perdió.
- Con la regla **Destino de alertas**, a los demás se les informa que uno no responde.
- Una regla que usa un destino que la configuración ya no tiene sigue funcionando, y la página lo indica.

### Reservado para algunos tenants

Con `tenants`, un destino recibe solo alertas sobre esos clientes:

```yaml
    - name: acme
      kind: webhook
      url: https://hooks.example.net/acme
      secret_file: /etc/aztarn/acme.secret
      tenants: [acme]
```

Una regla puede usarlo solo cuando está limitada a esos tenants, o a troncales suyas. Cualquier otra se rechaza al guardarla (AZ-1804), y también una con búsqueda, porque una búsqueda no puede decir de quién serán las llamadas que encuentre. Si más adelante la troncal pasa a otro cliente, el destino no recibe nada más sobre ella. Consulte [Tenants](tenants.md#alertas-de-cada-tenant).

## Saber cuándo se detiene Aztarn

El colector no puede informar que no está funcionando. Otra herramienta tiene que notar que algo dejó de llegar. Elija una:

| Con | Cómo |
|---|---|
| Cualquier destino | `running_signal: true` envía "Aztarn está en funcionamiento" cada minuto. Alerte en esa herramienta cuando falte durante 5 minutos |
| Zabbix | La plantilla tiene un disparador para 5 minutos sin datos, deshabilitado al principio: habilítelo |
| Prometheus | Una regla sobre `up == 0` del trabajo que lee las métricas |
| Un control de disponibilidad | `GET /healthz` en `observe.listen`, desde el mismo equipo |

[Monitoreo del propio Aztarn](../operations/monitoring.md#saber-que-funciona) tiene los ejemplos.

## Con comandos y la API

```bash
sudo aztarn collector alerts list
sudo aztarn collector alerts list --json
sudo aztarn collector alerts test chat
```

Todo lo que hay en estas páginas está también en la [API](../reference/api.md), en `/api/v1/alerts`. `aztarn collector status` muestra las reglas por estado, las alertas activas y los destinos.

## Límites

Puede haber 500 reglas, 50 de ellas con una búsqueda; 100 alertas activas de una regla, y 2.000 en total. Por encima, una alerta indica cuántas faltan. [Límites del colector](../operations/collector-limits.md) tiene la lista completa y [Capacidad](../operations/capacity.md#alertas-y-métricas), lo que consumen.
