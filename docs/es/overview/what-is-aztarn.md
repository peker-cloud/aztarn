---
title: Qué es Aztarn
section: 1
status: complete
source_sha256: f4e99963d9f32f7e04a3725b8fa1f94ef4d34f729a16d8df947cbe72cb80f5e0
---

# Qué es Aztarn

Aztarn es una herramienta libre y de código abierto para monitorear llamadas SIP, en vivo e históricas. Muestra el flujo de cada llamada en el orden en que ocurrieron las cosas, cuenta los paquetes RTP en cada dirección mientras la llamada sigue en curso, conserva los reportes de calidad RTCP, encuentra cualquier llamada almacenada dentro de un rango de tiempo, genera alertas y exporta evidencia que se abre en cualquier visor de capturas.

## Cómo está construido

- **Los agentes** se ejecutan en los equipos de telefonía. Filtran en el kernel, nunca copian audio, envían contadores en lugar de paquetes y nunca abren un puerto: solo se conectan hacia el colector con TLS mutuo.
- **El colector** recibe agentes y fuentes HEP (heplify, Asterisk, Kamailio, rtpengine), ensambla las llamadas con corrección de reloj y orden causal, y almacena una fila por llamada más un bloque de detalle comprimido.
- **La interfaz web y la API** buscan, muestran y exportan llamadas, con roles, alcances de datos y un registro de auditoría de solo anexado.

Todo es un único binario estático de Go, en inglés y en español.

## Principios

- Mide, muestra evidencia y puede sugerir; el operador decide. Nada actúa automáticamente salvo que un operador lo configure.
- Todo está acotado: colas, búsquedas, exportaciones y uso de disco tienen límites y contadores.
- Los presupuestos de recursos son requisitos, verificados con benchmarks en cada versión.

Consulte [Arquitectura](architecture.md) y [Del cable a la pantalla](data-flow.md) para los detalles, y el [Glosario](../glossary/index.md) para los términos.

## Autoría y licencia

Benjamín Peker — https://peker.cloud

Aztarn es software libre bajo la Licencia Pública General Affero de GNU, versión 3 o posterior. Consulte [Licencia](../development/licensing.md).
