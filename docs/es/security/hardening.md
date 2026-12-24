---
title: Guía de endurecimiento
section: 9
status: stub
source_sha256: 822faef7176321316ddeed1cac9867ba6d12f0cf195d8e2ab3276cb1f7599f38
---

# Guía de endurecimiento

Los contenedores y unidades endurecidos y los privilegios del colector se escriben con la especificación 011. El agente tiene su propia página, [Endurecimiento del agente](agent-hardening.md).

## La API

La API responde con números, direcciones y mensajes SIP completos. En orden de efecto:

1. **Déjela en el equipo si puede.** `api.listen` es `127.0.0.1:9063` por defecto, y se llega con un túnel SSH. Si nada la usa, `api.enabled: false` la cierra.
2. **Cífrela** cuando la abra: [con un certificado o detrás de un proxy](../installation/collector-configuration.md#abrir-la-api-a-la-red).
3. **Limite quién llega** con el [firewall](firewall.md#la-api).
4. **Un token por programa**, solo con los permisos que necesita. `calls.view` no muestra SIP sin procesar. `--node` limita las llamadas, y `--ttl` el tiempo.
5. **No deje tokens en archivos que otros leen** ni en líneas de comandos, donde los ven todos los usuarios del equipo. La [guía de la API](../integrations/api-guide.md#crear-un-token) muestra cómo.
6. **Revoque** lo que ya no se usa. `ÚLTIMO USO` en la lista se lo dice.
7. **Mire el [registro de acceso](audit-log.md#registro-de-acceso)** y `collector_api_refused_total`.

```bash
sudo aztarn collector status
sudo aztarn collector api-token list
```

El primero muestra la dirección, si el colector cifra, hasta cuándo vale el certificado y cuántos tokens son válidos.

Los límites de solicitudes, conexiones, transmisiones y búsquedas de `api` y `search` acotan lo que un token puede tomar del servidor. Súbalos solo para un programa que lo necesite.
