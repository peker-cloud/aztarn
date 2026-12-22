---
title: Configuración del agente
section: 4
status: complete
source_sha256: bd30144bc9a8465be74fb8823978f6b7e13ed914f46c4df5933c860aa9824157
---

# Configuración del agente

El agente lee un archivo YAML, por defecto `/etc/aztarn/agent.yaml`. Las claves desconocidas se rechazan, así un error de tipeo se reporta en lugar de ignorarse. La lista completa de claves, con tipos, valores por defecto y comportamiento de recarga, se genera desde el código en la [referencia de configuración](../reference/configuration.md).

## Variables de entorno

Cada clave puede definirse con una variable de entorno: `AZTARN_AGENT_` seguido de la ruta de la clave en mayúsculas, con los puntos reemplazados por guiones bajos. El entorno tiene prioridad sobre el archivo. Úselo para los secretos, así quedan fuera del archivo:

```bash
AZTARN_AGENT_ENROLLMENT_TOKEN=<token>
AZTARN_AGENT_HEP_DESTINATIONS_HOMER_PASSWORD=<password>
```

## Verificar un archivo

```bash
aztarn agent --check-config --config /etc/aztarn/agent.yaml
```

El comando termina con 0 cuando el archivo es válido, y con 2 en caso contrario, listando cada error con la ruta de su clave (AZ-1040 inválido, AZ-1041 fuera de rango). `--no-system` omite las verificaciones que miran el host, como la existencia de las interfaces.

## Qué configurar

- **Adónde enviar**: `collector.addresses` es una lista ordenada de conmutación por error. El agente se conecta a la primera que responde.
- **Qué capturar**: `capture.interfaces`, `capture.sip.ports`, `capture.sip.ws_ports` y `capture.rtp.port_ranges`. Los puertos fuera de estas listas se filtran en el kernel y nunca llegan al agente.
- **Qué dejar afuera**: `capture.exclude` y `capture.include` aceptan reglas con `cidr`, `port` y `vlan`:

```yaml
capture:
  exclude:
    - {cidr: 192.0.2.0/24}
    - {port: 5080}
```

- **SIP fuera de llamadas**: `sip.non_invite.mode` es `summary` (contar por origen, método y transporte), `sample` (reenviar un mensaje de cada `sample_every`) o `full` (reenviar todos).
- **Timeouts**: `dialog.timeouts.*` cierran diálogos que no reciben media, exceden un temporizador de sesión, duran demasiado o nunca se contestan.
- **Instrucciones**: la captura a pedido y la escucha en vivo están desactivadas hasta que se configura `instructions.capture.enabled` o `instructions.live.enabled`, con sus propios límites de duración, tamaño y cantidad.
- **Salidas HEP**: `hep.destinations` lista destinos HEP v3 opcionales, cada uno con `name`, `address`, `transport` (`udp`, `tcp` o `tls`), `node_id`, `password`, `ca_file`, `queue_bytes` y `send` (`sip`, `rtcp`).
- **Límites**: `limits.*`, `queue.max_bytes` y los demás tamaños se describen en [Límites del agente](../operations/agent-limits.md).

## Recargar

`systemctl reload aztarn-agent` (o `SIGHUP`) vuelve a leer el archivo. Las claves marcadas `SIGHUP` en la referencia se aplican entre dos bloques de paquetes, así cada paquete ve los valores anteriores o los nuevos. Un cambio en los puertos, rangos, reglas o en el manejo de fragmentos reconstruye y vuelve a adjuntar el filtro del kernel. Las claves marcadas `restart` conservan su valor en ejecución; cada una que cambió se registra con AZ-1042 hasta el próximo reinicio. Un archivo inválido no cambia nada y se registra.
