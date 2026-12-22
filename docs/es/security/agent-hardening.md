---
title: Endurecimiento del agente
section: 9
status: complete
source_sha256: 46bd937fe3e65c25657a194b8b012b89d126ec56ec4957190a3731ff6e77a123
---

# Endurecimiento del agente

El agente se ejecuta en nodos que transportan tráfico de voz en producción, por eso está construido para necesitar poco y no aceptar nada desde la red.

## Sin superficie de entrada

- El agente no abre ningún puerto de escucha en la red. Su única conexión es saliente, hacia el colector, con TLS 1.3 y certificados mutuos.
- El socket de estado es un socket Unix en el nodo, legible solo por root y los miembros de `status.group`.
- El colector solo puede enviar un conjunto cerrado de instrucciones: iniciar o detener una captura a pedido o una escucha en vivo de una llamada, dentro de los límites que el operador configuró en el nodo. Ambas están desactivadas por defecto. No existe ningún mensaje para ejecutar un programa, leer un archivo, cambiar la configuración ni reemplazar el binario.

## Mínimo privilegio

Al iniciar, el agente:

1. verifica la versión del kernel;
2. abre los sockets de paquetes y el socket de estado;
3. cambia al usuario `run.user` cuando se inició como root;
4. conserva solo `CAP_NET_RAW`, vacía los conjuntos de capacidades heredables y ambientales, quita toda otra capacidad del conjunto límite y activa `no_new_privs`.

`CAP_NET_RAW` se conserva para poder abrir de nuevo un socket cuando una interfaz se quita y se vuelve a crear. La línea de log `privileges` al iniciar registra el usuario y el estado de las capacidades, y `aztarn agent status --diag` muestra los conjuntos de capacidades del proceso en ejecución.

## Opciones de systemd

La unidad de [Instalación](../installation/agent.md#ejecutar-como-servicio) ejecuta el agente como `aztarn` con solo `CAP_NET_RAW`. Estas opciones pueden agregarse para restringirlo más:

```ini
[Service]
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/aztarn/agent
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_PACKET AF_NETLINK
SystemCallArchitectures=native
LockPersonality=true
MemoryDenyWriteExecute=true
```

`/var/lib/aztarn/agent` solo se escribe en el enrolamiento y en la renovación del certificado.

## Archivos y secretos

- `identity.dir` guarda la clave privada, que se genera en el nodo y nunca sale de él. El directorio tiene modo 0700 y los archivos 0600; el agente rechaza archivos con permisos más amplios (AZ-1015).
- El token de enrolamiento es de un solo uso. Páselo por `AZTARN_AGENT_ENROLLMENT_TOKEN`, y las contraseñas HEP por sus variables de entorno, así quedan fuera del archivo de configuración.
- El paquete de diagnóstico y el estado nunca contienen el token, las contraseñas HEP ni material de claves.

## Límites de recursos

El agente acota su propia memoria (`limits.memory_soft`; cada tabla y cada cola tiene un límite) y usa una CPU por defecto (`limits.max_procs`). `MemoryMax` y `CPUQuota` de la unidad agregan un límite estricto del sistema, así el agente nunca puede quitarles recursos a los servicios de voz del nodo.
