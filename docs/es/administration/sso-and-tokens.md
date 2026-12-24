---
title: SSO y tokens
section: 7
status: complete
source_sha256: 2918cef1f8707102424a51c825b352ad470081f46abb4b2f2d6ecebf0dd9e1d7
---

# SSO y tokens

Los programas usan la [API](../integrations/api-guide.md) con un token. Los tokens se administran con comandos en el equipo del colector, como root o como miembro del grupo de su socket de administración. Los usuarios, los roles y el inicio de sesión único llegan con la especificación 008.

## Crear un token

```bash
sudo aztarn collector api-token create --name wallboard
sudo aztarn collector api-token create --name support-tool --permission calls.view --permission calls.view_raw --node edge-a --ttl 30d
```

El token se muestra una sola vez y no se puede recuperar: el colector guarda solo un hash. Dé a cada programa su propio token, con un nombre que diga qué programa es. Así puede revocar uno sin tocar los demás, y el registro de acceso los distingue.

| Permiso | Permite |
|---|---|
| `calls.view` | Buscar llamadas y solicitudes fuera de llamadas, los conteos, la lista de nodos. Es el predeterminado |
| `calls.view_raw` | Ver el texto de los mensajes SIP. Necesita `calls.view` |
| `deep_search` | Buscar dentro de los mensajes. Necesita los dos anteriores |
| `nodes.manage` | Crear tokens de enrolamiento y revocar nodos |
| `settings.manage` | Leer el estado, los eventos y el almacenamiento del colector |

Sin `--ttl`, un token es válido por 90 días. Puede ser desde 1 hora hasta 365 días. Hay como máximo 200 válidos a la vez (`api.max_tokens`).

### Limitar un token a nodos

`--node`, una vez por cada nodo, limita lo que un token encuentra. Ve todas las llamadas que observó al menos uno de esos nodos, completas, con lo que otros nodos observaron de ellas. Cualquier otra llamada se responde como si no existiera.

**Esto no separa clientes.** Una llamada que pasa por un nodo permitido se ve entera, sea de quien sea.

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

Tiene efecto inmediato: la próxima solicitud se rechaza. Crear y revocar dejan un registro en la [auditoría](../security/audit-log.md); si el registro no se puede escribir, no se hace nada.

Para reemplazar un token antes de que venza, cree el nuevo, cambie el programa, y revoque el viejo cuando la lista muestre que ya no se usa. Sus [búsquedas guardadas](../user-guide/search.md#guardar-una-búsqueda) privadas se borran con él: comparta las que quiere conservar. Después de restaurar un respaldo en un equipo nuevo, mire los tokens que volvieron: vea [Respaldo y restauración](../operations/backup-and-restore.md).

## Si un token quedó expuesto

1. Revóquelo.
2. Mire para qué se usó. El registro de acceso tiene una línea por cada búsqueda y cada llamada que se abrió, con el ID del token:

   ```bash
   sudo grep -rh TOKEN_ID /var/lib/aztarn/collector/access/
   ```

3. Cree otro, con los permisos mínimos que el programa necesita.
