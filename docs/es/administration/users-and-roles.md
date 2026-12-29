---
title: Usuarios y roles
section: 7
status: complete
source_sha256: cae9b2cfb631442d3af3cd7d65ca89960b48a9ad6123d756c445e0f4240ad4da
---

# Usuarios y roles

Cada persona tiene una cuenta con un nombre y una contraseña. Los roles indican qué puede hacer; los límites, qué llamadas ve. Los programas usan [tokens de la API](sso-and-tokens.md).

Las cuentas están en el directorio de estado del collector, por lo que iniciar sesión y administrarlas funciona también cuando la base de datos no responde.

## El primer administrador

En el host del collector, como root o miembro del grupo de su socket de administración:

```bash
sudo aztarn collector user create-admin ana
```

El comando muestra una contraseña que sirve una vez, durante 24 horas (`sign_in.one_time_password`). Con ella, Ana elige su propia contraseña, agrega un segundo factor y guarda sus códigos de recuperación. Desde entonces agrega a los demás en **Acceso**.

Mientras no hay ningún administrador, un [token de la API](sso-and-tokens.md) abre toda la interfaz web, como antes de que hubiera cuentas. Cuando el primero termina, los tokens abren solo la pantalla de monitoreo; la API no cambia. En **Acceso**, **Qué abre aquí un token de API** se puede elegir otra cosa.

**Cree dos administradores**, para que uno pueda ayudar al otro.

## Agregar a alguien

![Las cuentas, con sus roles, sus límites y su último inicio de sesión](../images/users.png)

**Acceso**, **Cuenta nueva**: escriba un nombre, elija los roles y entregue a la persona la contraseña que aparece. Se muestra una sola vez.

- **Nombre**: de 1 a 64 letras, dígitos, `.`, `_`, `-` o `@`. No puede ser el de otra cuenta, sin importar las mayúsculas.
- **Contraseña**: al menos 12 caracteres, y no una de las comunes. No hay otra regla, y no vence.
- **Límites**: qué llamadas encuentra: las de algunos tenants, troncales o nodos. Sin ninguno, todas. Para separar a los clientes use [tenants](tenants.md): una llamada que pasa por uno de los nodos elegidos se ve completa, sea de quien sea.

Nadie puede dar lo que no tiene: para restablecer la contraseña de alguien hacen falta todos sus permisos (AZ-1710).

## Segundo factor

Un código de una aplicación del teléfono (TOTP), que se pide después de la contraseña. Cualquiera puede agregarlo en **Mi cuenta**; un rol puede exigirlo, y el de administrador lo exige. Quien tiene un rol así lo agrega en su próximo inicio de sesión.

![Agregar el segundo factor: un código para escanear, y su clave como texto](../images/account-factor.png)

La imagen la dibuja el collector: no se pide nada a otro servicio. Con el segundo factor vienen 10 códigos de recuperación, cada uno para un inicio de sesión sin el teléfono. Los relojes del servidor y del teléfono deben coincidir con una diferencia de medio minuto como máximo.

## Después de intentos incorrectos

Después de cinco contraseñas o códigos incorrectos, una cuenta espera 1 minuto, luego 2, luego 4, hasta 15 (`sign_in.lock_max`). La persona lee la misma respuesta por cualquier motivo, así nadie averigua qué cuentas existen. Las sesiones abiertas siguen. Use **Terminar la espera** en la página de la cuenta, o:

```bash
sudo aztarn collector user unlock ana
```

## Permisos

| Permiso | Permite | Necesita | Con límites |
|---|---|---|---|
| `calls.view` | Ver llamadas, hallazgos y calidad, en vivo y almacenados | – | sí |
| `calls.view_raw` | Leer el texto de los mensajes SIP, con las claves de medios ocultas | `calls.view` | sí |
| `deep_search` | Buscar dentro del texto de los mensajes | Los dos anteriores | sí |
| `audio.listen` | Ver las claves de medios de las llamadas cifradas | `calls.view_raw` | sí |
| `findings.acknowledge` | Marcar hallazgos como vistos | `calls.view` | sí |
| `correlation.manage` | Revisar vínculos entre legs. Sin límites, también su configuración | `calls.view` | solo revisar |
| `correlation.send` | Enviar pares de Call-ID. Para programas | – | no |
| `nodes.manage` | Inscribir y revocar nodos | – | no |
| `settings.manage` | Ver el estado del collector, y definir troncales y números | – | no |
| `rules.manage` | Cambiar las reglas de análisis | `calls.view` | no |
| `alerts.silence` | Silenciar alertas y terminar silencios | `calls.view` | lo suyo |
| `alerts.manage` | Cambiar las reglas de alerta y probar los destinos | `calls.view` | no |
| `users.manage` | Administrar cuentas, roles, tokens y quién inicia sesión | – | no |
| `audit.view` | Leer y exportar la auditoría | – | no |

La última columna indica si alguien con límites puede tenerlo. Los que no se pueden actúan sobre toda la instalación (AZ-1707).

## Roles

![Los roles, con lo que permite cada uno](../images/roles.png)

| Rol | Permite |
|---|---|
| Consulta | `calls.view` |
| Operador | Lo de consulta, y `calls.view_raw`, `deep_search`, `findings.acknowledge`, `alerts.silence` |
| Escucha | Lo del operador, y `audio.listen` |
| Administrador | Todo. Exige el segundo factor |

Estos cuatro no cambian. Para hacer uno propio, abra uno y elija **Crear uno a partir de este**, o empiece con **Nuevo rol**. Alguien puede tener varios: se suman.

Un cambio tiene efecto en la siguiente página o solicitud de cada persona, sin volver a iniciar sesión. Lo que pierden termina en 5 segundos: los paneles en vivo y las búsquedas profundas en curso.

Un rol que alguien tiene no se puede eliminar. Siempre hay un administrador local activo y sin límites (AZ-1706).

## Cuando alguien se va

1. **Deshabilite la cuenta.** La persona queda fuera de inmediato: terminan sus sesiones, paneles en vivo y búsquedas profundas. Todo lo demás se conserva, y se puede volver a habilitar.
2. **Elimínela** más adelante, si hace falta. Una cuenta deshabilitada no puede iniciar sesión, por lo que eliminarla solo quita sus datos.

| Se pierde al eliminarla | Se conserva |
|---|---|
| La contraseña y el segundo factor | Lo que hizo la persona, en ambos [registros](../security/audit-log.md), con su nombre |
| Las preferencias | Las búsquedas guardadas compartidas, que pasan a quien elimina la cuenta |
| Las búsquedas guardadas privadas | |
| Sus tokens, que se revocan | |

Más adelante, otra cuenta puede tener el mismo nombre. Para los registros es otra persona, porque también guardan el ID.

## Con comandos

```bash
sudo aztarn collector user list
sudo aztarn collector user disable ana
sudo aztarn collector user enable ana
```

Qué hacer cuando se pierde una contraseña, un teléfono o el último administrador está en [Recuperación de cuentas](../security/account-recovery.md).
