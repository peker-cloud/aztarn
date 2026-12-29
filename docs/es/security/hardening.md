---
title: Guía de endurecimiento
section: 9
status: stub
source_sha256: 315441e1baece8e17c7a611739648012ee6772e7514a954ad1af2f005b3c96d0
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
7. **Mire el [registro de accesos](audit-log.md#registro-de-accesos)** y `collector_api_refused_total`.

```bash
sudo aztarn collector status
sudo aztarn collector api-token list
```

El primero muestra la dirección, si el colector cifra, hasta cuándo vale el certificado y cuántos tokens son válidos.

Los límites de solicitudes, conexiones, transmisiones y búsquedas de `api` y `search` acotan lo que un token puede tomar del servidor. Súbalos solo para un programa que lo necesite.

## Métricas y alertas

- **Deje `observe.listen` en el equipo** si Prometheus funciona allí. Si no, use una dirección interna, un `token_file` y una regla de firewall solo para Prometheus.
- **`observe.names: token`** cuando un proxy funciona en el mismo equipo, y `off` si nadie necesita los valores por troncal.
- **HTTPS para los webhooks y Alertmanager, certificados para Zabbix.** `allow_unencrypted` es para un programa en el mismo equipo.
- **Un secreto para cada webhook**, que verifica su receptor. [Verificar la firma](../integrations/alerting.md#verificar-la-firma) tiene el código, y cómo cambiar el secreto sin perder alertas.
- **Ningún secreto en la nota de una regla**: va con cada alerta.

## La interfaz web

Usa la dirección, el certificado y los límites de la API. Si nadie la usa, `ui.enabled: false` la apaga.

- **Una cuenta para cada persona**, nunca una compartida: el [registro de accesos](audit-log.md#registro-de-accesos) nombra a quien buscó o leyó. Dele a cada una el [rol](../administration/users-and-roles.md) que necesita, y deshabilite la cuenta cuando se vaya.
- **Un segundo factor**: los administradores siempre tienen uno. Exíjalo a otras personas con un rol propio, o deje que lo pida el proveedor de su organización, con [inicio de sesión único](../administration/sso-and-tokens.md#inicio-de-sesión-único).
- **Dos administradores**, para que nadie quede afuera, y uno de ellos con una cuenta local para cuando el proveedor no responda.
- **Los registros fuera del equipo**: con `audit.syslog.address` cada uno se envía también a otro servidor. Vea [Registro de auditoría](audit-log.md).
- **Sesiones**: el navegador guarda una cookie que los scripts no pueden leer y que otros sitios no pueden usar. El colector guarda solo su hash. Acorte `ui.session_idle` donde se comparten computadoras.
- **Una pantalla de monitoreo** queda con la sesión abierta sin límite de tiempo. Quien esté delante ve números y direcciones. Abre solo el panel en vivo, pero dele su propio token con `calls.view` y nada más, limitado a nodos si alcanza.
- **Las direcciones tienen lo que se buscó**: `/search?q=from:5550100` queda en el historial del navegador y en el registro de accesos de un proxy inverso. Trate ese registro como el registro de accesos: limite quién lo lee y cuánto se conserva, o deje la consulta afuera. En nginx, lo hace un `log_format` con `$uri` en lugar de `$request`.
- **Otro sitio** no puede hacer que el navegador de una persona cambie algo aquí: esa solicitud se rechaza (AZ-1401) y se cuenta en `collector_api_refused_total{reason="site"}`. Detrás de un proxy, conserve el encabezado `Host` que envió el navegador; si no, se rechazan los navegadores más viejos.
