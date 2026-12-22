---
title: Diagnóstico del agente
section: 8
status: complete
source_sha256: a59326f83a484600665bcebbeb2da8996c8001bdca0f0a3844b952ae4f68a94e
---

# Diagnóstico del agente

Empiece por la vista del propio agente: muestra la conexión, la captura por interfaz, las tablas y los descartes.

```bash
aztarn agent status
```

El log del agente está en el journal, un objeto JSON por línea, y cada error lleva un código AZ. La [referencia de códigos de error](../reference/error-codes.md) explica cada código y qué verificar.

```bash
journalctl -u aztarn-agent --since "1 hour ago"
```

## Sin datos en el colector

Verifique en este orden:

1. **El agente está en ejecución y enrolado.** `aztarn agent status` termina con 5 (AZ-1050) cuando el agente no está en ejecución. `Enrolamiento: certificado rechazado por el colector` significa que el colector rechazó el certificado (AZ-1013): el nodo fue quitado o su certificado revocado; enrólelo de nuevo con un token nuevo.
2. **La conexión.** `Conexión` muestra `conectado` con la dirección del colector. `esperando para reintentar` o `conectando` con un código del último error apuntan a la ruta de red o a TLS: verifique que el nodo alcanza `collector.addresses` y que `collector.server_name` coincide con el certificado del colector. `en espera, reintentando con espera creciente` con AZ-1021 significa que el agente y el colector no comparten ninguna versión del protocolo; se listan las versiones ofrecidas.
3. **La captura.** Cada interfaz muestra `activa` y sus tasas de paquetes. `caída` con AZ-1002 significa que la interfaz no existe o está caída; el agente reintenta. Tasas en cero con tráfico presente suelen indicar que los puertos no coinciden: compare `capture.sip.ports` y `capture.rtp.port_ranges` con el tráfico, por ejemplo con `tcpdump -ni eth0 port 5060` en el nodo.
4. **Los filtros.** Las reglas `capture.exclude` y `capture.include` se aplican en el kernel; una regla demasiado amplia quita el tráfico antes de que el agente lo vea.

## Descartes

`aztarn agent status` lista los descartes por motivo. Cada motivo tiene un límite y una clave en [Límites del agente](agent-limits.md).

- **Descartes del anillo del kernel** (`kernel_drops_total`): el agente no leyó el anillo lo bastante rápido. Mire la CPU del agente en la vista de estado; aumente `capture.ring.blocks` o `capture.ring.block_bytes`, o `limits.max_procs` en un nodo con tasas de paquetes muy altas.
- **Cola llena**: el colector estuvo inalcanzable o lento por más tiempo del que cabe en la cola. La vista de estado muestra la antigüedad del lote más antiguo en cola. Aumente `queue.max_bytes` para cubrir cortes más largos.
- **Tabla llena** y **desalojados**: más diálogos o flujos simultáneos que los límites. Aumente `limits.dialogs` o `limits.flows` (requiere reinicio).
- **Mensaje demasiado grande**: mensajes SIP por encima de `sip.max_message_bytes`.

## Advertencias del reloj

- **AZ-1060, reloj del host no sincronizado**: el kernel informa que el reloj no está disciplinado. Las marcas de tiempo de este nodo pueden derivar respecto de otros nodos. Verifique el servicio de hora del nodo (`timedatectl`, `chronyc tracking`). El colector igual mide el desfase con el nodo y lo usa para ordenar eventos.
- **AZ-1061, salto del reloj del host**: el reloj del host saltó, por ejemplo después de que el servicio de hora corrigiera un desfase grande. El salto y su tamaño se informan al colector. Saltos repetidos suelen indicar dos servicios de hora ajustando el mismo reloj.

La vista de estado muestra el estado de sincronización, el error estimado, el desfase con el colector y el último salto.

## Kernel demasiado antiguo

**AZ-1001** significa que el kernel es anterior a 3.2, que no tiene el anillo de paquetes que el agente necesita. El agente termina con el código 3. En ese nodo envíe HEP con heplify o con el soporte HEP propio de la PBX.

## Reunir un paquete de diagnóstico

```bash
aztarn agent status --diag > agent-diag.json
```

El paquete contiene el estado, la configuración efectiva sin secretos, la versión, el kernel, las capacidades del proceso y las últimas 100 líneas de log. Nunca contiene el token de enrolamiento, las contraseñas HEP ni material de claves.
