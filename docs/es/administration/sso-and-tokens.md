---
title: SSO y tokens
section: 7
status: complete
source_sha256: 176671795dad28b7b0625300cbf48eb9d07d0b138b5a3fe3da786f4a3bf3f0d2
---

# SSO y tokens

Los programas usan la [API](../integrations/api-guide.md) con un token. Las personas tienen [cuentas](users-and-roles.md), de Aztarn o de [la organización](#inicio-de-sesión-único), y pueden crear tokens para sus propios scripts.

## Inicio de sesión único

Las personas pueden ingresar con la cuenta que ya tienen en la organización, por OpenID Connect (OIDC) o con un directorio (LDAP, incluido Active Directory). Aztarn no guarda su contraseña. Lo que cada una puede hacer viene de sus **grupos**: usted indica qué da cada grupo, y una persona necesita al menos un grupo con una asignación.

Son tres pasos: agregar el proveedor a la configuración, ver los grupos de alguien con una prueba y asignar esos grupos. Conserve un administrador local: las cuentas locales funcionan también mientras el proveedor no responde. Nada de esto requiere una edición paga.

### Con OpenID Connect

1. En el proveedor, registre una aplicación de tipo web, o confidencial, con esta dirección de retorno. `corp` es el nombre que usted elige para el proveedor:

   ```text
   https://aztarn.example.com/sso/corp/callback
   ```

2. Permita que la aplicación reciba los grupos de la persona en el claim `groups`. En muchos proveedores es una opción de la aplicación, o un scope.
3. Agregue el proveedor a la configuración del colector. `public_url` es la dirección con la que las personas abren Aztarn, y necesita [cifrado](../installation/collector-configuration.md#abrir-la-api-a-la-red):

```yaml
sso:
  public_url: https://aztarn.example.com
  oidc:
    - name: corp
      label: Example ID
      issuer: https://id.example.com/realms/staff
      client_id: aztarn
      client_secret_file: /etc/aztarn/sso-client-secret
```

4. Escriba el secreto de la aplicación en un archivo que solo lea el colector, y reinícielo:

```bash
sudo install -m 600 -o aztarn -g aztarn /dev/null /etc/aztarn/sso-client-secret
sudo nano /etc/aztarn/sso-client-secret
sudo systemctl restart aztarn-collector
```

Si el proveedor nombra las cosas de otra manera, `groups_claim`, `name_claim` y `scopes` cambian lo que se lee y se pide: vea la [configuración](../reference/configuration.md). Algunos proveedores solo permiten volver a leer los grupos con el scope `offline_access`. Sin él, una sesión dura como máximo `sso.session_max`, 12 horas.

### Con un directorio LDAP

Aztarn necesita una cuenta del directorio que solo pueda leer, para buscar a las personas. La contraseña de cada persona va solamente al directorio, siempre cifrada: `ldaps://`, o `ldap://` con `starttls: true`. Si el certificado es de una autoridad propia, indíquela en `ca_file`.

```yaml
sso:
  ldap:
    - name: directory
      label: Example directory
      url: ldaps://ldap.example.com
      bind_dn: cn=aztarn,ou=services,dc=example,dc=com
      bind_password_file: /etc/aztarn/ldap-password
      user_base: ou=people,dc=example,dc=com
      groups: search
      group_base: ou=groups,dc=example,dc=com
```

Si la entrada de una persona tiene sus grupos en `memberOf`, omita `groups` y `group_base`. Escriba la contraseña en el archivo y reinicie el colector:

```bash
sudo install -m 600 -o aztarn -g aztarn /dev/null /etc/aztarn/ldap-password
sudo nano /etc/aztarn/ldap-password
sudo systemctl restart aztarn-collector
```

### Con Active Directory

Es un directorio LDAP con otros nombres. Las personas escriben su nombre de usuario habitual, sin el dominio:

```yaml
sso:
  ldap:
    - name: directory
      label: Example directory
      url: ldaps://dc1.example.com
      ca_file: /etc/aztarn/directory-ca.pem
      bind_dn: CN=aztarn,OU=Services,DC=example,DC=com
      bind_password_file: /etc/aztarn/ldap-password
      user_base: OU=Staff,DC=example,DC=com
      user_filter: (sAMAccountName={name})
      id_attribute: objectGUID
      name_attribute: sAMAccountName
      groups: member_of
```

Con `nested: true` cuentan también los grupos que están dentro de otros; el directorio trabaja más en cada ingreso. Las cuentas deshabilitadas en el directorio no pueden ingresar.

### Asignar los grupos

![Un proveedor, un directorio y lo que dan sus grupos](../images/sso.png)

1. Abra **Acceso**, **Inicio de sesión único**. Cada proveedor indica si responde.
2. Con un directorio, escriba el nombre de alguien y elija **Probar**. Con OIDC, elija **Ingreso de prueba** e ingrese como esa persona. Las dos muestran los grupos exactamente como llegan, y lo que obtendría la persona. Ninguna crea una cuenta ni una sesión, y las dos dejan un registro de accesos.
3. Junto a un grupo, elija **Agregar una asignación**, y sus roles y límites.

Con varios grupos asignados, los roles se suman, y los límites también. Un grupo sin límites los quita todos, porque da todo. Nadie puede asignar a un grupo más de lo que tiene (AZ-1710).

La cuenta aparece en **Acceso** con el primer ingreso. Allí se ven sus roles y límites, que solo se cambian en las asignaciones o en el proveedor (AZ-1708). También allí se puede [deshabilitar](users-and-roles.md).

### Cuando alguien cambia de grupo o se va

Los grupos se vuelven a leer cada hora (`sso.check_every`) durante una sesión.

| Qué ocurre | Con OIDC | Con LDAP |
|---|---|---|
| Otro grupo | Los roles y límites nuevos, sin volver a ingresar | Lo mismo |
| Ya ningún grupo asignado | La sesión y los tokens dejan de funcionar | Lo mismo |
| Deshabilitada o eliminada en el proveedor | La sesión termina; los tokens dejan de funcionar 30 días después de la última confirmación (`sso.token_max_unchecked`) | La sesión y los tokens dejan de funcionar |
| El proveedor no responde | La sesión sigue, hasta 12 horas (`sso.session_max`) | Lo mismo |

Un proveedor de OIDC informa algo de una persona solamente mientras tiene una sesión. Para detener de inmediato los tokens de quien se fue, deshabilite también la cuenta en **Acceso**.

### Si alguien no puede ingresar

| Qué se ve | Qué revisar |
|---|---|
| AZ-1713 | Ninguno de sus grupos tiene una asignación. El registro de auditoría tiene los grupos que llegaron |
| AZ-1714 | El proveedor no respondió como se esperaba. **Inicio de sesión único** indica por qué |
| AZ-1718 | El ingreso tardó más de 10 minutos, o empezó en otro navegador: empiece de nuevo |
| AZ-1701 con un directorio | El nombre o la contraseña, o una cuenta deshabilitada allí |

## Dos clases de tokens

| | Sin titular | Con titular |
|---|---|---|
| Para | Un programa, o una pantalla en una pared | Los scripts de una persona |
| Quién lo crea | Un administrador, o root con un comando | La persona, en **Mi cuenta**, o un administrador |
| Qué puede hacer | Lo que dicen sus permisos, dentro de sus límites | Lo mismo, y nunca más que la persona en ese momento |
| Se detiene | Cuando vence o se revoca | También mientras la cuenta está deshabilitada, y para siempre cuando se elimina |
| Los registros nombran | El token | A la persona, y el token |

Cada persona ve sus tokens en **Mi cuenta**. Un administrador los ve todos en **Acceso**, **Tokens de la API**, con los que no tienen titular primero.

![Los tokens, con su titular, límites y último uso](../images/tokens.png)

## Crear un token

En **Mi cuenta** o en **Acceso**, **Tokens de la API**, elija **Nuevo token**. O con un comando:

```bash
sudo aztarn collector api-token create --name wallboard
sudo aztarn collector api-token create --name support-tool --permission calls.view --permission calls.view_raw --trunk carrier-1 --ttl 30d
sudo aztarn collector api-token create --name nightly-report --owner ana
```

El token se muestra una sola vez y no se puede recuperar: el colector guarda solo un hash. Dé a cada programa y a cada persona su propio token, con un nombre que diga de quién es. Así puede revocar uno sin tocar los demás, y el registro de accesos los distingue.

Lo que permite cada permiso está en [Usuarios y roles](users-and-roles.md#permisos). Sin `--permission` un token tiene `calls.view`. En la interfaz web y en la API, nadie puede dar a un token más de lo que tiene (AZ-1710).

Sin `--ttl`, un token es válido por 90 días. Puede ser desde 1 hora hasta 365 días. Hay como máximo 200 válidos a la vez (`api.max_tokens`).

### Limitar un token

`--tenant`, `--trunk` y `--node`, una vez por cada uno, limitan lo que un token encuentra a las llamadas de cualquiera de ellos. Cualquier otra llamada se responde como si no existiera. Un token con titular tiene además los límites de esa persona, sean cuales sean los suyos.

Un límite por nodos **no separa clientes**: una llamada que pasa por uno de ellos se ve entera, sea de quien sea. Para eso use [tenants](tenants.md).

### Claves de medios

Las claves de las llamadas cifradas (SDES) aparecen como `[hidden]` en los mensajes, salvo que el token tenga `audio.listen`. Es así también para los tokens creados antes de que hubiera cuentas.

## Pasar un equipo de tokens a cuentas

Antes de que hubiera cuentas, las personas iniciaban sesión con un token. Esos tokens siguen funcionando en la API con los mismos permisos y nodos. En la interfaz web abren todo hasta que el primer administrador termina su configuración, y desde entonces solo la pantalla de monitoreo.

1. [Cree el primer administrador](users-and-roles.md#el-primer-administrador), y un segundo.
2. Agregue una cuenta para cada persona que usaba un token, en **Acceso**.
3. Abra su token en **Acceso**, **Tokens de la API**, y elija a la persona como **Titular**. La página dice primero lo que el token ya no podría hacer. Sus búsquedas guardadas pasan a la persona, y sus preferencias si no tiene.
4. Deje sin titular los tokens de los programas y de las pantallas de pared.
5. Revoque los tokens que ya nadie necesita.

![Lo que un token perdería con el titular elegido](../images/token-owner.png)

Con un comando, el paso 3 es:

```bash
sudo aztarn collector api-token set-owner TOKEN_ID ana
```

Si todos tienen que seguir iniciando sesión con tokens por un tiempo, elija **Todo, con los permisos del token** en **Acceso**, **Qué abre aquí un token de API**. Los registros nombran entonces un token, no a una persona.

## Una pantalla de pared

Dele un token propio, sin titular y con `calls.view`, y elija **Pantalla de monitoreo** en el formulario de inicio de sesión. No tiene límite de tiempo, abre solo el panel en vivo, y termina con su token. Un token con límites muestra solo sus llamadas: sirve para una pantalla en la oficina de un cliente.

## Cambiar los permisos de un token

```bash
sudo aztarn collector api-token set-permissions TOKEN_ID --permission calls.view --permission calls.view_raw --permission rules.manage
```

La lista reemplaza a la que tenía el token, así que escriba todos. El token, su nombre, sus límites y su vencimiento quedan.

Lo que permitía un permiso quitado termina en el momento: se cierran las transmisiones en vivo que lo necesitaban, y se cancelan las búsquedas profundas en curso. Los permisos de un token vencido o revocado no se pueden cambiar (AZ-1404).

El cambio queda en la auditoría con los permisos de antes y de después.

## Renovar un token

```bash
sudo aztarn collector api-token renew TOKEN_ID --ttl 180d
```

El comando muestra un token nuevo una sola vez. El anterior deja de funcionar en el momento, y terminan sus sesiones y transmisiones en vivo. El ID, el nombre, los permisos, los límites, el titular, las búsquedas guardadas y las preferencias se conservan. En la interfaz web, abra el token y elija **Renovar**.

Desde 14 días antes del fin, la interfaz web y `api-token list` marcan el token. Un token vencido se puede renovar durante 90 días, mientras `list --all` lo muestra. Uno revocado no (AZ-1404): cree otro.

## Ver los tokens

```bash
sudo aztarn collector api-token list
sudo aztarn collector api-token list --all --json
```

La lista tiene el titular, los permisos, los límites, el vencimiento y el último uso de cada token, pero no el token mismo. Dice cuándo un token no hace nada porque su titular está deshabilitado, o tiene algo por configurar. `--all` agrega los vencidos y los revocados. La hora del último uso se escribe cada cinco minutos. Un token que nadie usó en semanas probablemente se puede revocar.

## Revocar un token

```bash
sudo aztarn collector api-token revoke TOKEN_ID
```

Tiene efecto inmediato: la próxima solicitud se rechaza, y terminan las sesiones y transmisiones en vivo. Crear, renovar, cambiar y revocar dejan un registro en la [auditoría](../security/audit-log.md); si el registro no se puede escribir, no se hace nada.

Sin titular, sus [búsquedas guardadas](../user-guide/search.md#guardar-una-búsqueda) privadas se borran con él, y también sus preferencias: comparta las búsquedas que quiere conservar. Las de una persona quedan con la persona. Si un programa no puede detenerse mientras cambia su token, no lo renueve: cree un segundo token, cambie el programa, y revoque el primero cuando la lista muestre que ya no se usa. Después de restaurar un respaldo en un equipo nuevo, renueve los tokens que se siguen usando, que vuelven vencidos: vea [Respaldo y restauración](../operations/backup-and-restore.md).

## Si un token quedó expuesto

1. Revóquelo.
2. Mire para qué se usó. El registro de accesos tiene una línea por cada búsqueda y cada llamada que se abrió, con el ID del token:

   ```bash
   sudo grep -rh TOKEN_ID /var/lib/aztarn/collector/access/
   ```

3. Cree otro, con los permisos mínimos que el programa necesita.
