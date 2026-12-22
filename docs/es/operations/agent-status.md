---
title: Estado del agente
section: 8
status: complete
source_sha256: 9057505cedbd19bd9d23b5cbd6ad55066853e56dcbc5d545d3e0424050e1635b
---

# Estado del agente

`aztarn agent status` le pide su estado al agente en ejecución por un socket local. Funciona sin el colector y sin acceso a la red, por eso es lo primero que conviene ejecutar en un nodo.

```bash
aztarn agent status
aztarn agent status --json
aztarn agent status --diag > agent-diag.json
```

## Quién puede leerlo

El socket es `status.socket` (por defecto `/run/aztarn/agent.sock`), con modo 0660 y el grupo `status.group` (por defecto `aztarn`). Solo root y los miembros de ese grupo pueden conectarse. El agente además verifica el proceso que se conecta con `SO_PEERCRED`, así un socket con un modo equivocado igual rechaza a otros usuarios. Para que un operador lea el estado sin ser root:

```bash
sudo usermod -aG aztarn alice
```

## Qué muestra

- **Identidad**: versión, ID del nodo, ID de arranque, tiempo en ejecución y estado del enrolamiento (enrolado, no enrolado o certificado rechazado por el colector).
- **Conexión**: estado (conectado, conectando, esperando para reintentar o en espera), la dirección del colector en uso y su posición en la lista de conmutación por error, la versión del protocolo, desde cuándo está activa la conexión y el código del último error.
- **Captura**: por interfaz, su estado, si está en modo promiscuo, las tasas de paquetes SIP, RTP y RTCP, y los descartes del anillo del kernel.
- **Tablas**: diálogos, flujos, candidatos, entradas de longitud completa y flujos TCP, cada uno como usado y límite.
- **Cola**: bytes y lotes en espera o sin confirmar, el límite y la antigüedad del lote más antiguo.
- **Descartes**: por motivo.
- **Reloj**: estado de sincronización, error estimado, desfase con el colector y el último salto.
- **Instrucciones**: si la captura y la escucha en vivo están habilitadas, y cuántas están activas.
- **Salidas HEP**: por destino, su estado con los conteos de enviados, descartados y errores.
- **Recursos**: la CPU del agente como porcentaje de un núcleo, su memoria residente y el límite blando del heap.

Un valor que el agente todavía no conoce, como el desfase del reloj antes de la primera sonda, se muestra como desconocido, nunca como cero.

## JSON

`--json` imprime el mismo estado como un objeto JSON, para scripts y monitoreo. Los nombres de los campos son estables y nunca se traducen. Ejemplo, abreviado:

```json
{"v": 1, "enrollment": "enrolled", "connection": {"state": "connected", "collector": "collector.example.com:4433"}, "queue": {"bytes": 0, "max_bytes": 8388608, "batches": 0}}
```

## Códigos de salida

| Código | Significado |
|---|---|
| 0 | Se imprimió el estado |
| 5 | El agente no está en ejecución o falta el socket (AZ-1050) |
| 6 | Permiso denegado en el socket (AZ-1051) |
