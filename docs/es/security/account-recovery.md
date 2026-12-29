---
title: Recuperación de cuentas
section: 9
status: complete
source_sha256: c7bb3d46921e362930ca6c28d273c279237e5f6c75641a136539a65f1a338baf
---

# Recuperación de cuentas

Qué hacer cuando alguien no puede iniciar sesión. Cada una de estas acciones deja un registro en el [registro de auditoría](audit-log.md).

| Qué se perdió | Qué hacer |
|---|---|
| La contraseña | Un administrador abre la cuenta en **Acceso** y elige **Dar una nueva contraseña de un solo uso**. Muestra una contraseña que sirve una vez, durante 24 horas |
| El teléfono, con un código de recuperación | Escriba un código de recuperación en lugar del código del teléfono. Cada uno sirve una vez. Después reemplace el segundo factor en **Mi cuenta** |
| El teléfono y los códigos de recuperación | Un administrador abre la cuenta y elige **Quitar el segundo factor**. Si un rol lo exige, la persona agrega otro en su próximo inicio de sesión |
| Nada, pero la cuenta espera después de intentos incorrectos | Espere hasta 15 minutos, o un administrador termina la espera |
| El último administrador | El comando de abajo, en el servidor |

Antes de dar una contraseña a alguien, asegúrese de quién la pide: con una llamada a un número que usted conoce, o en persona.

## En el servidor

```bash
sudo aztarn collector user recover ana
```

Sirve para cualquier cuenta local, también la del último administrador. Da una contraseña de un solo uso, quita el segundo factor, habilita la cuenta y termina su espera. Las sesiones de la cuenta terminan. El próximo inicio de sesión pide una contraseña nueva, y un segundo factor si un rol lo exige.

Si no queda nadie que haya sido administrador, cree otro:

```bash
sudo aztarn collector user create-admin luis
```

Puede hacerlo quien es root en el servidor o pertenece al grupo del socket de administración. Mantenga ese grupo tan reducido como el de root.

## Si robaron una contraseña o un teléfono

1. Deshabilite la cuenta en **Acceso**, o con `sudo aztarn collector user disable ana`. Sus sesiones, paneles en vivo y búsquedas profundas terminan de inmediato.
2. Mire qué se hizo con ella: ambos registros tienen el nombre, la dirección y la hora.
3. Quite el segundo factor, dé una contraseña nueva y habilite la cuenta.

Una persona que solo lo sospecha puede cerrar sus otras sesiones y cambiar la contraseña en **Mi cuenta**.

## El reloj

Los códigos de un teléfono dependen de la hora. Cuando se rechazan los códigos de todos, mire el reloj del servidor: `timedatectl` indica si está sincronizado. Se acepta una diferencia de hasta 30 segundos.

## Después de restaurar un respaldo

Las cuentas vuelven como estaban en el respaldo. Sobre una instalación que conserva su directorio de estado, las cuentas que conoce como deshabilitadas o eliminadas siguen así. Nadie queda con la sesión iniciada. Vea [Respaldo y restauración](../operations/backup-and-restore.md).
