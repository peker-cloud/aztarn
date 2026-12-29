---
title: Diagnóstico por síntoma
section: 8
status: stub
source_sha256: 72b1a15ca65c643bb0ae0d0ba9dba4bb5ea61c514ecc42f3e7361abc3d9db998
---

# Diagnóstico por síntoma

Busque el síntoma y vaya a su página. Cada error lleva un código AZ, explicado en la [referencia de códigos de error](../reference/error-codes.md).

| Síntoma | Dónde |
|---|---|
| Un nodo no envía nada, o su agente no se conecta | [Diagnóstico del agente](agent-troubleshooting.md) |
| Faltan mensajes, se repiten o están en un orden inesperado; HEP no llega; el colector no está listo | [Diagnóstico del colector](collector-troubleshooting.md) |
| Las llamadas no se guardan, el disco está lleno, una llamada se abre sin sus mensajes | [Diagnóstico del almacenamiento](storage-troubleshooting.md) |
| La API rechaza una solicitud, o una búsqueda es lenta o incompleta | Abajo |
| La interfaz web no abre, pide iniciar sesión, o no cambia | [Abajo](#la-interfaz-web) |

Los síntomas de los medios se agregan con su especificación.

## La API rechaza una solicitud

| Estado | Qué verificar |
|---|---|
| La conexión se cierra o se rechaza | Por defecto la API escucha solo en el equipo. Sin certificado propio acepta solo a los proxies de `api.trusted_proxies`. `aztarn collector status` muestra la dirección |
| 400 con AZ-1310 | El proxy no envía `X-Forwarded-Proto: https`, o el cliente llegó a él sin cifrar |
| 401 | El token venció, se revocó o no se envió: `aztarn collector api-token list --all` |
| 403 | Falta un permiso (AZ-1321), o el token o la persona tiene límites y pregunta por toda la instalación (AZ-1322) |
| 404 para una llamada que existe | Está fuera de los límites del token o de la persona |
| 429 | Demasiadas solicitudes (AZ-1324) o transmisiones en vivo (AZ-1327). Espere los segundos de `Retry-After`, o cierre una transmisión |
| 503 con AZ-1307 | Demasiadas búsquedas a la vez, en total o del mismo token o persona. Espere los segundos de `Retry-After` |
| 503 con AZ-1325 | La base de datos no responde. Las llamadas en vivo siguen funcionando |
| 503 con AZ-1341 | No se puede escribir el registro de accesos: mire el espacio libre y los permisos de `state.dir` |

Un token revocado vuelve a funcionar: se restauró en otro equipo un respaldo hecho antes de la revocación. Revóquelo de nuevo; vea [Respaldo y restauración](backup-and-restore.md#restaurar-en-un-equipo-nuevo).

## La interfaz web

| Usted ve | Qué verificar |
|---|---|
| La página no abre desde otra computadora | Por defecto la API escucha solo en su equipo. Use SSH, o [ábrala a la red](../installation/collector-configuration.md#abrir-la-api-a-la-red) |
| Una línea de JSON con AZ-1320 en lugar de la página de inicio de sesión | `ui.enabled` es `false` |
| No se aceptan el nombre y la contraseña (AZ-1701) | La respuesta es la misma para un nombre que no existe, una contraseña incorrecta, una cuenta deshabilitada y una que espera después de 5 intentos fallidos. **Acceso** dice cuál es. Si ningún administrador puede ingresar, vea [Recuperación de cuentas](../security/account-recovery.md) |
| Se rechaza el inicio de sesión único | Vea [Si alguien no puede ingresar](../administration/sso-and-tokens.md#si-alguien-no-puede-ingresar) |
| No se acepta el token (AZ-1400) | No se copió completo, o venció o se revocó. La respuesta es la misma en todos los casos: `aztarn collector api-token list --all` dice cuál es |
| Detrás de un proxy, la página de inicio de sesión vuelve una y otra vez | El proxy quita la cookie, o no envía `X-Forwarded-Proto: https` |
| Un formulario se rechaza con AZ-1401 | El proxy cambia el encabezado `Host`. Páselo como lo envió el navegador |
| Una pantalla no está en el menú | A su rol le falta su permiso. Una pantalla de monitoreo tiene solo el panel en vivo (AZ-1402) |
| Todos tienen que iniciar sesión de nuevo | Se reinició el colector: las sesiones se guardan en memoria |
| El panel en vivo dice que sus valores no están actualizados | Se perdió la conexión, o es el quinto panel de la misma persona o token (AZ-1327): el límite es `api.max_streams_per_identity`. Detrás de un proxy, desactive su almacenamiento intermedio |
| El panel en vivo cambia solo cada 5 segundos | El colector está ocupado con las llamadas que llegan, y lo dice. Vea [Diagnóstico del colector](collector-troubleshooting.md) |
| Las horas difieren en algunas horas | Mire la zona horaria, junto a cada hora. Es la del navegador, salvo que las [preferencias](../user-guide/screens.md#preferencias) digan otra |
| La página pide que se cargue de nuevo | Se actualizó el colector mientras la página estaba abierta |

## Una búsqueda es lenta o incompleta

- **La respuesta está marcada como parcial.** La búsqueda llegó a `search.timeout`. Todo desde `complete_from` en adelante está, y la página siguiente continúa desde ese punto.
- **Lo que la hace rápida** es un número, un Call-ID, una dirección o un código de respuesta. Una búsqueda solo por User-Agent, códec o duración que pocas llamadas tienen lee todas las llamadas del rango. Agregue una condición o acorte el rango.
- **Todas las búsquedas son lentas.** Compare `collector_search_seconds` con la carga del disco; vea [Ajuste de la base de datos](database-tuning.md).
- **Una búsqueda profunda está en pausa.** El colector da prioridad a las llamadas que entran. Continúa sola cuando la cola de escritura se vacía.
- **Un nodo tiene menos llamadas en los conteos que en una búsqueda.** Los conteos usan el nodo que observó primero la llamada; vea [Monitoreo](monitoring.md#conteos-por-nodo).
