---
title: SSO y tokens
section: 7
status: complete
source_sha256: f5e3052fbf4f8e8ff39f727038de8f1e8e3c971b03f9308ffcf0d51ad10dfd70
---

# SSO y tokens

Los programas usan la [API](../integrations/api-guide.md) con un token, y las personas inician sesión en la interfaz web con uno. Los tokens se administran con comandos en el equipo del colector, como root o como miembro del grupo de su socket de administración. Los usuarios, los roles y el inicio de sesión único llegan con la especificación 008.

## Crear un token

```bash
sudo aztarn collector api-token create --name wallboard
sudo aztarn collector api-token create --name support-tool --permission calls.view --permission calls.view_raw --node edge-a --ttl 30d
```

El token se muestra una sola vez y no se puede recuperar: el colector guarda solo un hash. Dé a cada programa y a cada persona su propio token, con un nombre que diga de quién es. Así puede revocar uno sin tocar los demás, y el registro de acceso los distingue.

| Permiso | Permite |
|---|---|
| `calls.view` | Buscar llamadas y solicitudes fuera de llamadas, los conteos, la lista de nodos. Es el predeterminado |
| `calls.view_raw` | Ver el texto de los mensajes SIP. Necesita `calls.view` |
| `deep_search` | Buscar dentro de los mensajes. Necesita los dos anteriores |
| `nodes.manage` | Crear tokens de enrolamiento y revocar nodos |
| `settings.manage` | Leer el estado, los eventos y el almacenamiento del colector. Definir [troncales, números y destinos](trunks.md) |
| `rules.manage` | Cambiar las [reglas de análisis](analysis-rules.md), sus umbrales y perfiles. Necesita `calls.view` |
| `findings.acknowledge` | Marcar hallazgos como vistos. Necesita `calls.view` |
| `correlation.manage` | [Confirmar y rechazar vínculos](../user-guide/correlation.md#revisar-vínculos) entre legs, y cambiar la [configuración de la correlación](correlation-settings.md). Necesita `calls.view` |
| `correlation.send` | [Enviar pares de Call-ID](../integrations/correlation-sources.md#enviar-pares) que son de una misma llamada. Para programas: no necesita otro permiso y no muestra ninguna llamada. No se puede limitar a nodos |

Sin `--ttl`, un token es válido por 90 días. Puede ser desde 1 hora hasta 365 días. Hay como máximo 200 válidos a la vez (`api.max_tokens`).

### Limitar un token a nodos

`--node`, una vez por cada nodo, limita lo que un token encuentra. Ve todas las llamadas que observó al menos uno de esos nodos, completas, con lo que otros nodos observaron de ellas. Cualquier otra llamada se responde como si no existiera.

**Esto no separa clientes.** Una llamada que pasa por un nodo permitido se ve entera, sea de quien sea.

## Un token para una persona

Una persona inicia sesión en la interfaz web con su propio token. Sus permisos deciden qué pantallas tiene:

| La persona | Permisos |
|---|---|
| Busca y sigue llamadas | `calls.view` |
| Además lee los mensajes SIP | `calls.view`, `calls.view_raw` |
| Busca dentro de los mensajes | Los dos anteriores y `deep_search` |
| Enrola y revoca nodos | `nodes.manage`, y los de las llamadas si los necesita |
| Mira el estado del colector | `settings.manage` |
| Cambia los umbrales de las reglas | `calls.view`, `rules.manage` |
| Revisa vínculos entre legs | `calls.view`, `correlation.manage` |

```bash
sudo aztarn collector api-token create --name maria --permission calls.view --permission calls.view_raw --ttl 180d
```

Después abre la dirección del colector, que es la de la API sin `/api/v1` (`http://127.0.0.1:9063` en el equipo mismo), e ingresa el token. Envíelo por un canal que otros no lean.

- **La sesión dura** 12 horas sin uso y 7 días en total (`ui.session_idle`, `ui.session_max`). Un panel en vivo que se actualiza solo no cuenta como uso.
- **Pantalla de monitoreo**: esta opción del formulario es para una pantalla de pared. No tiene límite de tiempo y abre solo el panel en vivo. Termina con su token, así que dele uno propio con `calls.view`.
- Una persona puede tener 20 sesiones. Una más termina la que se usó hace más tiempo.
- `ui.enabled: false` apaga la interfaz web y deja la API.

## Cambiar los permisos de un token

```bash
sudo aztarn collector api-token set-permissions TOKEN_ID --permission calls.view --permission calls.view_raw --permission rules.manage
```

La lista reemplaza a la que tenía el token, así que escriba todos. El token, su nombre, sus nodos y su vencimiento quedan, y la persona no tiene que volver a entrar.

Lo que permitía un permiso quitado termina en el momento: se cierran las transmisiones en vivo que lo necesitaban, y se cancelan las búsquedas profundas en curso. Los permisos de un token vencido o revocado no se pueden cambiar (AZ-1404).

El cambio queda en la auditoría con los permisos de antes y de después.

## Renovar un token

```bash
sudo aztarn collector api-token renew TOKEN_ID --ttl 180d
```

El comando muestra un token nuevo una sola vez. El anterior deja de funcionar en el momento, y terminan sus sesiones y transmisiones en vivo. El ID, el nombre, los permisos, los nodos, las búsquedas guardadas y las preferencias se conservan.

Desde 14 días antes del fin, la interfaz web le dice a la persona la fecha y el ID que tiene que pedir, y `api-token list` marca el token. Un token vencido se puede renovar durante 90 días, mientras `list --all` lo muestra. Uno revocado no (AZ-1404): cree otro.

## Ver los tokens

```bash
sudo aztarn collector api-token list
sudo aztarn collector api-token list --all --json
```

La lista tiene los permisos, el vencimiento y el último uso de cada token, pero no el token mismo. `--all` agrega los vencidos y los revocados. La hora del último uso se escribe cada cinco minutos. Un token que nadie usó en semanas probablemente se puede revocar.

## Revocar un token

```bash
sudo aztarn collector api-token revoke TOKEN_ID
```

Tiene efecto inmediato: la próxima solicitud se rechaza, y terminan las sesiones y transmisiones en vivo. Crear, renovar, cambiar y revocar dejan un registro en la [auditoría](../security/audit-log.md); si el registro no se puede escribir, no se hace nada.

Sus [búsquedas guardadas](../user-guide/search.md#guardar-una-búsqueda) privadas se borran con él, y también sus preferencias: comparta las búsquedas que quiere conservar. Si un programa no puede detenerse mientras cambia su token, no lo renueve: cree un segundo token, cambie el programa, y revoque el primero cuando la lista muestre que ya no se usa. Después de restaurar un respaldo en un equipo nuevo, renueve los tokens que se siguen usando, que vuelven vencidos: vea [Respaldo y restauración](../operations/backup-and-restore.md).

## Si un token quedó expuesto

1. Revóquelo.
2. Mire para qué se usó. El registro de acceso tiene una línea por cada búsqueda y cada llamada que se abrió, con el ID del token:

   ```bash
   sudo grep -rh TOKEN_ID /var/lib/aztarn/collector/access/
   ```

3. Cree otro, con los permisos mínimos que el programa necesita.
