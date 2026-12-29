<p align="center">
  <img src="assets/brand/aztarn-icon.svg" alt="Aztarn" width="112">
</p>

<h1 align="center">Aztarn</h1>

<p align="center">Monitoreo de llamadas SIP, en vivo e histórico.</p>

<p align="center"><a href="README.md">Read in English</a></p>

---

Aztarn es una herramienta de código libre para monitorear llamadas SIP. Muestra las llamadas en curso y las guardadas con su callflow en el orden exacto en que pasaron las cosas, cuenta los paquetes RTP en cada dirección mientras la llamada sigue activa, guarda los reportes de calidad RTCP, encuentra cualquier llamada en milisegundos, genera alertas y exporta evidencia que cualquier carrier puede abrir en Wireshark.

> **Estado:** en desarrollo, todavía sin una versión publicada.
>
> | | |
> | --- | --- |
> | **Funciona hoy** | Agente de captura (001), colector con entrada HEP (002), almacenamiento con retención, archivo en S3, respaldo y modo autónomo (003), búsqueda y API (004), interfaz web en inglés y español: panel en vivo, búsqueda, callflow, SIP crudo, búsqueda profunda, nodos y comparación de llamadas (005), métricas de calidad, análisis del camino de la media, hallazgos con reglas configurables, troncales, y calidad y llamadas simultáneas a lo largo del tiempo (006), correlación de legs: los legs de una llamada que pasa por una PBX o un SBC como una sola, por encabezados, transferencias, Asterisk, otros programas, medios y similitud (007), cuentas con segundo factor, roles, límites por tenant, troncal y nodo, inicio de sesión con OIDC y LDAP, y la auditoría de quién hizo y vio qué (008), alertas sobre las llamadas y sobre el propio Aztarn, con vista previa, silencios e historial, que se envían a Alertmanager, Zabbix y webhooks firmados, y métricas por troncal, nodo y tenant para Prometheus con cuatro tableros de Grafana (009) |
> | **Especificado, sin construir** | Exportación, captura a demanda y escucha (010), paquetes e instaladores (011), espacio de investigación (013), registros y seguridad de la señalización (014) |
>
> Hasta la 011, Aztarn se compila desde el código fuente. Algunos objetivos de rendimiento todavía se tienen que confirmar en el hardware de referencia, y la interfaz web no se probó en Safari. Lo principal, más abajo, describe el producto completo. El código, los planes y las tareas siguen el flujo de Spec Kit descrito en [docs/speckit/README.md](docs/speckit/README.md) (en inglés).

## Lo principal

- **Callflows exactos**: orden causal con corrección del reloj de cada nodo, así un 200 OK nunca aparece arriba de su INVITE, y cada corrección queda a la vista.
- **RTP en vivo por dirección**: la media unidireccional se ve de un vistazo, también con SRTP.
- **Análisis de la ruta de media**: mediciones de red en cada punto de observación comparadas con los reportes RTCP y RTCP-XR de los extremos, por leg y dirección.
- **Diagnóstico bajo tu control**: métricas estándar (RFC 6076, ITU-T E.411, G.107), reglas de análisis versionadas con umbrales y severidades configurables, un perfil conservador por defecto, sugerencias opcionales y ninguna acción automática.
- **Legs unidos de punta a punta**: identificadores, AMI de Asterisk, fuentes externas, huellas del RTP y un método opcional por parecido, siempre marcado como probable, para B2BUA que descartan headers.
- **Búsqueda rápida y acotada**: una fila por llamada, consultas con rango de tiempo y búsqueda profunda en segundo plano dentro del SIP crudo.
- **Consumo mínimo**: los agentes filtran en el kernel, nunca copian el audio, mandan contadores en vez de paquetes y no abren ningún puerto.
- **Se integra con lo que ya tenés**: entrada HEP (heplify, Asterisk, Kamailio, rtpengine), métricas para Prometheus, dashboards de Grafana, Alertmanager, Zabbix y webhooks.
- **Evidencia para carriers**: exportación pcapng y paquetes de evidencia con callflow en ASCII y reporte de métricas; captura RTP a demanda y escucha en vivo, acotadas, con permisos y auditoría.
- **Seguro desde el diseño**: agentes solo salientes con TLS mutuo, roles con permisos finos y alcance por datos, auditoría que no se puede editar, contenedores y servicios endurecidos, versiones reproducibles y firmadas.
- **Inglés y español** desde el primer día.

## Mapa del repositorio

| Ruta | Contenido |
| --- | --- |
| `docs/speckit/constitution.md` | Principios, restricciones, presupuestos de recursos y controles de calidad |
| `docs/speckit/decisions.md` | Decisiones técnicas principales y por qué |
| `docs/speckit/terminology.md` | Terminología normativa (inglés y español) |
| `docs/speckit/README.md` | Cómo iniciar y usar el flujo de Spec Kit |
| `specs/` | Especificaciones y orden de implementación |
| `docs/design/ui-reference.md` | Lenguaje visual de la interfaz web |
| `assets/brand/` | Ícono, marca y favicon |
| `.githooks/` | Hooks de git que bloquean mails personales y exigen Conventional Commits (se activan con `git config core.hooksPath .githooks`) |

La documentación del proyecto se escribe en inglés con traducción completa al español en `docs/es/`, que se genera junto con cada funcionalidad.

## Seguridad

Ver [SECURITY.md](SECURITY.md) para reportar vulnerabilidades en privado.

## Licencia

Copyright (C) 2026 Benjamín Peker y colaboradores de Aztarn.

Aztarn es software libre, bajo la [Licencia Pública General Affero de GNU, versión 3 o posterior](LICENSE) (`AGPL-3.0-or-later`).

Podés usarlo para cualquier fin, estudiarlo, modificarlo y compartirlo, también dentro de una empresa. Si lo distribuís, o lo modificás y dejás que otras personas usen tu versión por red, tenés que ofrecerles el código fuente de esa versión bajo la misma licencia. El link "Código fuente" de la interfaz cumple con eso cuando `server.source_url` apunta a tu código.

## Acerca de

Aztarn está hecho por Benjamín Peker — [peker.cloud](https://peker.cloud).
