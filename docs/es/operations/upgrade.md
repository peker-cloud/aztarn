---
title: Actualización y vuelta atrás
section: 8
status: complete
source_sha256: c1d1db44d2c34282b0984930a431d6a3e8518494fb474663a568439dda68e430
---

# Actualización y vuelta atrás

Esta página describe qué hace una actualización con los datos guardados. Los paquetes y los archivos de contenedores, con sus propios pasos, se agregan con la especificación 011.

## Actualizar el colector

1. Haga un [respaldo](backup-and-restore.md), y compruébelo con `--verify-only`.
2. Reemplace el binario y reinicie el servicio:

   ```bash
   sudo install -m 0755 aztarn /usr/local/bin/aztarn
   sudo systemctl restart aztarn-collector
   ```

3. Mire el resultado:

   ```bash
   sudo aztarn collector status
   sudo aztarn storage check
   ```

Al detenerse, el colector cierra las llamadas en curso y guarda lo que está en cola. Los agentes guardan en su cola lo que capturan mientras tanto, y lo envían cuando el colector vuelve.

## Migraciones

Una versión nueva puede traer cambios en la base de datos, llamados migraciones:

- Son parte del binario y están numeradas. El colector aplica las que faltan al iniciar, antes de abrir ningún puerto.
- Cada una es una sola transacción. Si falla, no queda nada de ella, el colector se detiene con AZ-1206, y el próximo inicio lo intenta de nuevo.
- No reescriben los días guardados, así que no tardan más con más historial.

### Con un comando de mantenimiento aparte

Si el servicio no tiene la credencial de mantenimiento, no puede migrar y se detiene con AZ-1203. Ejecute el comando entre las dos versiones:

```bash
sudo systemctl stop aztarn-collector
sudo install -m 0755 aztarn /usr/local/bin/aztarn
sudo systemctl start aztarn-maintain.service
sudo systemctl start aztarn-collector
```

## Después de la actualización que agrega el análisis de llamadas

Las llamadas que terminan después de la actualización se analizan, con umbrales predeterminados y sin configurar nada. Las guardadas antes no tienen hallazgos; abra una y use **Evaluar de nuevo** para mirarla.

Ningún token recibe un permiso nuevo por sí solo. Dé `rules.manage` y `findings.acknowledge` a quienes los necesiten:

```bash
sudo aztarn collector api-token list
sudo aztarn collector api-token set-permissions TOKEN_ID --permission calls.view --permission rules.manage
```

La lista reemplaza a la que tenía el token: escriba también los permisos que conserva. Vea [SSO y tokens](../administration/sso-and-tokens.md#cambiar-los-permisos-de-un-token).

No hace falta actualizar los agentes para esto.

## Volver a la versión anterior

Las migraciones solo van hacia adelante. Un binario más viejo no inicia sobre un esquema más nuevo (AZ-1202), y no cambia nada:

- **La actualización no tenía migraciones**: instale el binario anterior y reinicie.
- **Tenía alguna**: instale el binario anterior y [restaure](backup-and-restore.md#restaurar-sobre-datos-existentes) el respaldo de antes de la actualización. Las llamadas guardadas desde entonces se pierden, salvo que estén en el archivo.

`aztarn storage check` muestra la versión del esquema guardado y la que conoce el binario.
