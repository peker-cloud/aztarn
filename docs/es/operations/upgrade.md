---
title: Actualización y vuelta atrás
section: 8
status: complete
source_sha256: fe7685c90dc5fe3c43eebd6cab486253056dcdfa72984380a2cfeba07ab71853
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

## Después de la actualización que agrega los legs de las llamadas

Las llamadas que empiezan después de la actualización se [vinculan](../concepts/correlation.md) sin configurar nada. Las guardadas antes quedan sin vínculos. La migración agrega una tabla y no cambia ninguna llamada guardada.

- Ningún token recibe un permiso nuevo por sí solo. Dé `correlation.manage` a quienes revisan vínculos, como arriba.
- **Actualice también los agentes.** Los de la versión anterior siguen funcionando, y los medios vinculan las llamadas cuyos dos legs empiezan juntos. Solo un agente nuevo une además una llamada que esperó en una cola. Usa un poco más de procesador cuando empiezan llamadas todo el tiempo: vea [Capacidad](capacity.md#la-correlación-de-legs).
- Con roles o permisos de la base de datos que administra usted, ejecute otra vez las sentencias de [Restablecer los permisos](../installation/database.md#restablecer-los-permisos): hay una tabla nueva, `calls.leg_link`.

## Después de la actualización que agrega las cuentas

Nada se detiene: los tokens conservan sus permisos y nodos, y las personas siguen iniciando sesión con ellos hasta que el primer administrador termina su configuración. Desde entonces un token abre solo la pantalla de monitoreo de la interfaz web. La API no cambia.

1. [Cree el primer administrador](../administration/users-and-roles.md#el-primer-administrador) y un segundo.
2. [Pase el equipo de tokens a cuentas](../administration/sso-and-tokens.md#pasar-un-equipo-de-tokens-a-cuentas).

**Las claves de las llamadas cifradas** (SDES) están ocultas para todos los tokens desde la actualización, también para los que las veían antes. Dé `audio.listen` a los que las necesiten:

```bash
sudo aztarn collector api-token set-permissions TOKEN_ID --permission calls.view --permission calls.view_raw --permission audio.listen
```

El registro administrativo y el de accesos de antes continúan, y aparecen en **Auditoría**.

Un binario más viejo no conoce las cuentas: allí las personas vuelven a iniciar sesión con tokens, y un token con titular funciona con todos sus propios permisos, también cuando esa persona está deshabilitada. Antes de volver, revoque los tokens que no deberían funcionar.

## Después de la actualización que agrega las alertas

No se envía nada y no hay ninguna regla habilitada. No hay migración.

- **El rol administrador** puede administrar las reglas de alerta, y los roles operador y escucha pueden silenciar alertas. Los roles propios y los tokens no reciben ninguno de los dos permisos: agregue `alerts.silence` o `alerts.manage` a los que los necesiten.
- **`/metrics` tiene más series**: las de llamadas por troncal, nodo y tenant, y las que informan los agentes. Consulte [Cuántas series](../integrations/prometheus-grafana.md#cuántas-series). Ninguna métrica de antes cambió de nombre.
- **Un Prometheus en otro equipo** sigue como antes. Para obtener los valores por troncal y tenant, dele [el token](../integrations/prometheus-grafana.md#prometheus-en-otro-equipo).
- Para comenzar, abra **Alertas** y [elija las reglas sobre Aztarn](../administration/alerts.md#comience-por-las-alertas-sobre-aztarn).

**Volver** a un binario más viejo, una vez que alguien habilitó una regla o dio a un rol uno de los permisos nuevos, necesita el [respaldo](backup-and-restore.md) de antes de la actualización. El binario más viejo no puede leer definiciones que tienen reglas de alerta, ni cuentas con un permiso que no conoce. Con las definiciones, deja el archivo como está, pero trabaja con los valores predeterminados: sin sus troncales, tenants y reglas, hasta que vuelva el binario más nuevo.

## Volver a la versión anterior

Las migraciones solo van hacia adelante. Un binario más viejo no inicia sobre un esquema más nuevo (AZ-1202), y no cambia nada:

- **La actualización no tenía migraciones**: instale el binario anterior y reinicie.
- **Tenía alguna**: instale el binario anterior y [restaure](backup-and-restore.md#restaurar-sobre-datos-existentes) el respaldo de antes de la actualización. Las llamadas guardadas desde entonces se pierden, salvo que estén en el archivo.

`aztarn storage check` muestra la versión del esquema guardado y la que conoce el binario.
