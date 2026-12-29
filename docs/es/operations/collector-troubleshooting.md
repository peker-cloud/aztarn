---
title: Diagnóstico del colector
section: 8
status: complete
source_sha256: 3395816cd1b379d529e9407dce5b23043b3442e4db766c3b386bb73dc3c92900
---

# Diagnóstico del colector

Empiece por la vista del propio colector, su log y sus contadores:

```bash
aztarn collector status
journalctl -u aztarn-collector --since "1 hour ago"
curl -s http://127.0.0.1:9062/metrics
```

Cada error lleva un código AZ, explicado en la [referencia de códigos de error](../reference/error-codes.md).

## El colector no inicia

- **AZ-1140, AZ-1141**: la configuración no es válida; se lista cada clave.
- **AZ-1101**: falta `state.dir`, o su modo es más amplio que 0700.
- **AZ-1102**: la CA o el certificado del servidor en `state.dir` no puede leerse o es inconsistente. Restaure el directorio desde una copia de respaldo en lugar de borrar archivos: con una CA nueva, todos los agentes tienen que enrolarse de nuevo.
- **Una dirección en uso**: otro proceso tiene el puerto de `agents.listen`, `observe.listen` o `hep.listen`; `ss -lntup` lo muestra.

## Un agente no aparece

`sudo aztarn collector agent list` muestra si está enrolado y conectado.

- No figura: nunca se enroló. Su token pudo vencer o ya haberse usado; `collector_enrollments_total` cuenta los intentos por resultado.
- Desconectado: mire la vista del agente, como se describe en [Diagnóstico del agente](agent-troubleshooting.md). `collector_agent_handshake_refused_total` cuenta las conexiones rechazadas por motivo.
- Su log muestra AZ-1020: los shards no tomaron sus datos en 5 segundos. El agente conserva los datos y los envía de nuevo. Mire `collector_shard_inbox_items` y la CPU del colector.

## HEP no llega

`collector_hep_refused_total` cuenta los paquetes rechazados por motivo. Ningún paquete se registra en el log.

| Motivo | Qué verificar |
|---|---|
| No se cuenta nada | Los paquetes no llegan al puerto: dirección, firewall, y que `hep.sources` tenga una entrada, porque sin ella no se abre ningún puerto |
| `hep_unknown_source` | La dirección del emisor no está en ningún `addresses`; busque traducción de direcciones en el camino |
| `hep_wrong_key` | La clave es distinta, o el emisor no envía ninguna |
| `hep_v2_needs_no_key` | El emisor usa HEP v2 y la fuente tiene clave: cambie el emisor a la versión 3 |
| `hep_unknown_node_id` | El ID de captura no está en `node_ids` |
| `hep_unsupported_type` | El contenido no es SIP ni RTCP; los logs y otros tipos no se usan |
| `hep_queue_full` | Los paquetes llegan más rápido de lo que se procesan |
| `hep_malformed`, `hep_rtcp_malformed`, `hep_stream_malformed` | El paquete o el flujo no pudo decodificarse |

## Mensajes en un orden inesperado

El colector ordena primero por las reglas de SIP y después por el tiempo corregido; vea [Orden](../overview/collector.md#orden). Mire las correcciones de los nodos de la llamada:

- **Sin corregir**: un nodo HEP sin suficientes mensajes en común con un agente. Sus mensajes se ordenan frente a otros nodos por su propio reloj. Sincronice ese reloj, o capture el mismo tráfico con un agente.
- **Estimado con confianza baja**: pocos mensajes en común, un solo sentido o tránsito variable.
- **Conflicto de orden**: las reglas se contradicen, por ejemplo cuando dos llamadas reutilizan un Call-ID y sus tags. `collector_drops_total{reason="order_conflicts"}` los cuenta.

## Faltan mensajes

1. **Una parte del camino no se capturó.** Compare los nodos que figuran en la llamada con los nodos de su camino.
2. **La llamada es parcial.** Comenzó antes de la captura, o su INVITE se descartó.
3. **El agente los descartó.** `collector_agent_drops_total` suma lo que reportan los agentes; `aztarn agent status` lo muestra para un nodo.
4. **El colector los descartó.** `collector_drops_total` tiene el motivo; vea [Límites del colector](collector-limits.md). Una llamada por encima de sus límites muestra cuántos mensajes de cada método no se conservaron.
5. **Llegaron tarde.** Los mensajes posteriores a `assembly.late_window` se cuentan como `late_dropped`. Un agente que estuvo desconectado envía su cola cuando vuelve: una ventana más larga acepta más de ella.

## El mismo mensaje aparece dos veces

- En **un** nodo es una retransmisión y se marca como tal.
- En **dos** nodos, las copias no se unen cuando sus tiempos corregidos difieren en más de `assembly.dedup_window`, lo que apunta a un nodo sin corrección, o cuando un proxy modificó el mensaje. Un mensaje reenviado tiene otro branch de Via y es un salto propio.

Si un host se captura dos veces, con un agente y con HEP, cuenta como dos nodos y sus mensajes muestran dos observaciones.

## Desfases y eventos de reloj

- **AZ-1170**: el desfase medido o estimado de un nodo supera `clock.offset_threshold`. Los tiempos se corrigen; el evento dice que el reloj del nodo difiere del reloj del colector. Si todos los nodos muestran un desfase parecido, mire el reloj del colector.
- **AZ-1171**: el desfase cambió de una vez más que `clock.step_threshold`, por ejemplo cuando un servicio de hora corrigió el reloj.

`collector_node_clock_offset_seconds` tiene el desfase actual de cada nodo.

## No está listo

`/readyz` y el estado nombran la condición:

- `sink`: el almacenamiento no acepta escrituras (AZ-1160). Las llamadas se siguen ensamblando y los eventos en vivo siguen llegando; las llamadas cerradas esperan en la cola de escritura.
- `write_queue`: la cola supera `observe.ready_queue_pct`. Cuando se llena, se descartan los registros más antiguos (AZ-1161).
- `agent_listener`: el puerto de agentes no está abierto.
- `storage_paused`: el espacio libre de `storage.disk.path` está por debajo de `storage.disk.min_free_pct`, o los datos guardados llegaron a `storage.disk.max_bytes` (AZ-1210). Las llamadas cerradas esperan en la cola de escritura y los eventos en vivo siguen llegando. Libere espacio, o acorte una retención y recargue: la escritura se reanuda en menos de un minuto. Con `storage.disk.early_drop` se eliminan en cambio los días más antiguos, hasta `storage.disk.early_drop_min_days`, cada uno con un evento (AZ-1214). El motivo `not_measured` significa que no se puede medir ningún límite: revise que el colector vea la ruta.

## Hallazgos y troncales

- **AZ-1510**: no se puede leer `definitions.json`. El colector trabaja con las reglas por defecto y sin troncales, deja el archivo como está y rechaza cambios (AZ-1507). Restaure el archivo desde un respaldo y reinicie, o empiece de nuevo con `aztarn collector definitions reset`.
- **AZ-1511**: un minuto tuvo más combinaciones de nodo, troncal y destino que `limits.quality_keys`. El resto se cuenta en `other`, y los totales están completos.
- **AZ-1512**: una regla falló en una llamada. La llamada se guarda con sus otros hallazgos, y esa regla figura como no evaluada.
- **AZ-1513**: la cola de escritura se está llenando, así que las llamadas se guardan sin evaluar las reglas. Abra una de ellas y use **Evaluar de nuevo** cuando el almacenamiento esté al día.
- **Una llamada no tiene troncal**: su dirección no está en ninguna red de una troncal habilitada. [Troncales](../administration/trunks.md) lista las direcciones con muchas llamadas y sin troncal. Las llamadas que terminaron antes de que la troncal existiera conservan lo que tenían.
- **Una regla nunca se evalúa**: abra **No evaluadas** en el diagnóstico de una llamada. Dice qué faltó, por ejemplo audio que ningún nodo capturó.

## Legs que no se vinculan

Abra una de las llamadas. **Qué observó cada método** dice por qué cada método no creó un vínculo; [los motivos](../concepts/correlation.md#cuando-no-hay-vínculo) explican qué hacer.

- **AZ-1610**: una plataforma rechazó la cuenta, o su certificado no es válido. Corrija `correlation.platforms` o `manager.conf` y recargue.
- **AZ-1611**: una plataforma no responde. El colector vuelve a intentarlo por sí solo, y los otros métodos siguen.
- **AZ-1612**: una plataforma envía eventos sin Call-ID. Agregue `channelvars = CHANNEL(pjsip,call-id)` a su `manager.conf`: vea [Asterisk](../integrations/correlation-sources.md#del-lado-de-asterisk).
- **AZ-1613**: llamadas sin relación tienen el mismo valor en un encabezado. No se usa, y sus vínculos se retiraron. La [configuración](../administration/correlation-settings.md#valores-de-encabezados-que-no-se-usan) muestra el valor.
- **AZ-1614**: se alcanzó `correlation.max_bytes` y se olvidaron los legs más antiguos. Si vuelve, auméntelo.

Si se vinculan legs que no van juntos, rechace el vínculo y mire en qué se basa: suele ser un encabezado.

## Obtener un paquete de diagnóstico

```bash
aztarn collector status --diag > collector-diag.json
```

El paquete contiene el estado, la configuración efectiva, los nodos, las métricas, los últimos 200 eventos, la verificación de los archivos de auditoría e información de compilación y ejecución. Las claves HEP aparecen como `<redacted>`; los tokens, las claves privadas y las contraseñas nunca están en él, ni los nombres de las personas y sus grupos. Sí contiene nombres de nodos y las direcciones de su configuración: léalo antes de compartirlo.
