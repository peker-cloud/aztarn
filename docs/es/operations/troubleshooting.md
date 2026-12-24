---
title: Diagnóstico por síntoma
section: 8
status: stub
source_sha256: c563a0411a52ccb7d418f366d182b0f48a2e5a65dbff8d366d6a634d35d1174f
---

# Diagnóstico por síntoma

Busque el síntoma y vaya a su página. Cada error lleva un código AZ, explicado en la [referencia de códigos de error](../reference/error-codes.md).

| Síntoma | Dónde |
|---|---|
| Un nodo no envía nada, o su agente no se conecta | [Diagnóstico del agente](agent-troubleshooting.md) |
| Faltan mensajes, se repiten o están en un orden inesperado; HEP no llega; el colector no está listo | [Diagnóstico del colector](collector-troubleshooting.md) |
| Las llamadas no se guardan, el disco está lleno, una llamada se abre sin sus mensajes | [Diagnóstico del almacenamiento](storage-troubleshooting.md) |
| La API rechaza una solicitud, o una búsqueda es lenta o incompleta | Abajo |

Los síntomas de los medios y de la interfaz web se agregan con sus especificaciones.

## La API rechaza una solicitud

| Estado | Qué verificar |
|---|---|
| La conexión se cierra o se rechaza | Por defecto la API escucha solo en el equipo. Sin certificado propio acepta solo a los proxies de `api.trusted_proxies`. `aztarn collector status` muestra la dirección |
| 400 con AZ-1310 | El proxy no envía `X-Forwarded-Proto: https`, o el cliente llegó a él sin cifrar |
| 401 | El token venció, se revocó o no se envió: `aztarn collector api-token list --all` |
| 403 | Falta un permiso (AZ-1321), o el token está limitado a nodos y pregunta por toda la instalación (AZ-1322) |
| 404 para una llamada que existe | Ningún nodo del token la observó |
| 429 | Demasiadas solicitudes (AZ-1324) o transmisiones en vivo (AZ-1327). Espere los segundos de `Retry-After`, o cierre una transmisión |
| 503 con AZ-1307 | Demasiadas búsquedas a la vez, en total o del token. Espere los segundos de `Retry-After` |
| 503 con AZ-1325 | La base de datos no responde. Las llamadas en vivo siguen funcionando |
| 503 con AZ-1341 | No se puede escribir el registro de acceso: mire el espacio libre y los permisos de `state.dir` |

Un token revocado vuelve a funcionar: se restauró en otro equipo un respaldo hecho antes de la revocación. Revóquelo de nuevo; vea [Respaldo y restauración](backup-and-restore.md#restaurar-en-un-equipo-nuevo).

## Una búsqueda es lenta o incompleta

- **La respuesta está marcada como parcial.** La búsqueda llegó a `search.timeout`. Todo desde `complete_from` en adelante está, y la página siguiente continúa desde ese punto.
- **Lo que la hace rápida** es un número, un Call-ID, una dirección o un código de respuesta. Una búsqueda solo por User-Agent, códec o duración que pocas llamadas tienen lee todas las llamadas del rango. Agregue una condición o acorte el rango.
- **Todas las búsquedas son lentas.** Compare `collector_search_seconds` con la carga del disco; vea [Ajuste de la base de datos](database-tuning.md).
- **Una búsqueda profunda está en pausa.** El colector da prioridad a las llamadas que entran. Continúa sola cuando la cola de escritura se vacía.
- **Un nodo tiene menos llamadas en los conteos que en una búsqueda.** Los conteos usan el nodo que observó primero la llamada; vea [Monitoreo](monitoring.md#conteos-por-nodo).
