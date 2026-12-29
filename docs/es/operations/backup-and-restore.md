---
title: Respaldo y restauración
section: 8
status: complete
source_sha256: a49a014aef229ebb39923a6812c5a7f8c1298a51194227b08f779fa66991b16f
---

# Respaldo y restauración

`aztarn backup` escribe un solo archivo mientras el colector funciona. `aztarn restore` primero comprueba el archivo completo y después trae todo de vuelta, en el mismo equipo o en uno nuevo.

## Qué contiene un respaldo

| Contenido | Incluido |
|---|---|
| El archivo de configuración | Siempre |
| El directorio de estado: autoridad interna, nodos enrolados, cuentas con sus roles, tokens, archivos de auditoría, registro de accesos, búsquedas guardadas, preferencias, y las troncales, números, reglas y supresiones; también las reglas de alerta, los silencios, las alertas activas y su historial | Siempre. Sin él, todos los agentes tienen que enrolarse de nuevo |
| Datos operativos de la base | Siempre |
| Llamadas guardadas con sus hallazgos, reconocimientos y vínculos entre legs, y las estadísticas de calidad y de llamadas simultáneas | Con `--with-calls` |
| Archivos de credenciales que nombra la configuración | Con `--with-secrets`; sin esa opción, el comando los lista |

Todo lo guardado corresponde a un mismo momento, también mientras se escriben llamadas. Las búsquedas profundas y sus coincidencias no se incluyen, y tampoco las sesiones de la interfaz web.

## Hacer un respaldo

```bash
sudo aztarn backup --out /var/backups/aztarn-$(date +%Y%m%d).tar.zst.age --recipient age1pq1EXAMPLE
```

- El archivo tiene modo 0600, aparece solo cuando está completo, y nunca reemplaza a otro. `--out -` escribe en una tubería.
- PostgreSQL necesita la credencial de mantenimiento. Si no está en la configuración, agregue `--maintenance-dsn-file`.
- En modo autónomo, el comando encuentra solo `/etc/aztarn/standalone.yaml`.
- Con `--with-calls`, calcule más o menos el tamaño de los detalles guardados. En una instalación grande, el [archivo](../administration/archive.md) conviene más para el historial de llamadas, porque sube cada día una sola vez.

Para un respaldo diario, ejecútelo desde un timer, copie el archivo a otro equipo, y borre allí los viejos.

### Cifrado

Todo respaldo contiene la clave privada de la autoridad interna, hashes de las contraseñas y de los tokens de enrolamiento y de la API, y los secretos de los segundos factores. El registro de accesos tiene las consultas de las búsquedas, con sus números. Sin cifrado, el comando muestra una advertencia con lo que hay adentro. Hay dos formas de cifrar:

- **Una clave pública** (recomendado): este equipo puede hacer respaldos y no puede leerlos. Cree el par en otra máquina con `age-keygen -pq -o backup-key.txt`, conserve ahí ese archivo, y use el valor `age1pq1…` que se muestra con `--recipient`.
- **Una frase de contraseña** en un archivo con modo 0600: `--passphrase-file /etc/aztarn/backup-passphrase`. Guarde una copia en otro lugar: sin ella nadie puede abrir el respaldo.

Una clave o frase nunca se acepta como valor de un argumento, porque otros usuarios del equipo pueden verlos.

## Comprobar un respaldo

```bash
sudo aztarn restore --in aztarn-20261220.tar.zst.age --identity-file backup-key.txt --verify-only
```

Lee el archivo completo, compara cada parte con el manifiesto y no cambia nada. Pruebe cada tanto una restauración real en un equipo de reserva: un respaldo que nadie restauró es una suposición.

## Restaurar en un equipo nuevo

1. Instale la misma versión de Aztarn, o una más nueva, y cree el usuario del servicio y sus directorios:

   ```bash
   sudo install -m 0755 aztarn /usr/local/bin/aztarn
   sudo useradd --system --no-create-home --shell /usr/sbin/nologin aztarn
   sudo install -d -m 0750 -o root -g aztarn /etc/aztarn
   sudo install -d -m 0755 -o aztarn -g aztarn /var/lib/aztarn
   ```

2. Con PostgreSQL, cree los roles y la base vacía como en [Base de datos](../installation/database.md#roles), y ponga los archivos de credenciales en su lugar. Con `--with-secrets` vienen del respaldo.

3. Restaure. Si no hay un archivo de configuración en el equipo, se usa y se escribe el del respaldo:

   ```bash
   sudo aztarn restore --in aztarn-20261220.tar.zst.age --identity-file backup-key.txt
   ```

4. El comando lista los archivos que la configuración nombra y que no existen aquí. Créelos, y dé al usuario del servicio lo que tiene que leer:

   ```bash
   sudo chown aztarn:aztarn /etc/aztarn/*
   ```

5. Inicie el colector y mírelo:

   ```bash
   sudo systemctl start aztarn-collector
   sudo aztarn collector status
   sudo aztarn storage days
   ```

6. Los agentes se reconectan solos si el equipo nuevo tiene el nombre o la dirección que usan. Conservan sus certificados.

7. Mire los tokens de la API que listó el comando. Un equipo nuevo no puede saber qué se revocó o se renovó después del respaldo, así que todos los tokens vuelven vencidos. Renueve los que se siguen usando y entregue el token nuevo a su dueño. Sus búsquedas guardadas y preferencias se conservan:

   ```bash
   sudo aztarn collector api-token renew ID
   ```

   Las personas inician sesión de nuevo en la interfaz web, con la contraseña y el segundo factor del respaldo: un respaldo no tiene sesiones.

   Para verlos todos:

   ```bash
   sudo aztarn collector api-token list --all
   ```

### Las alertas después de restaurar

Las alertas que estaban activas en el respaldo terminan con el motivo "Se restauró una copia de seguridad", y no se notifica a nadie: son de otro momento. Las reglas comienzan entonces como después de cualquier inicio: las que son sobre llamadas, después de una ventana completa. Los silencios siguen vigentes hasta su fin.

Los destinos necesitan sus secretos, que son archivos fuera del directorio de estado: están entre los que nombra el paso 4. Para probar una restauración en un equipo de reserva sin enviar nada, quite `alerts.destinations` de su configuración.

## Restaurar sobre datos existentes

Sin `--replace`, una restauración en un sistema que tiene datos no cambia nada y termina con 12. Con esa opción, se reemplazan el estado y todo lo guardado:

```bash
sudo systemctl stop aztarn-collector
sudo aztarn restore --in aztarn-20261220.tar.zst --replace
sudo systemctl start aztarn-collector
```

- Pide el nombre del equipo; `--yes` es para scripts.
- Las llamadas guardadas ahora se eliminan, también cuando el respaldo no tiene ninguna.
- El archivo de configuración del equipo queda. Si el del respaldo es distinto, se escribe al lado como `collector.yaml.from-backup`.
- Los archivos de auditoría y el registro de accesos que había se conservan; vea [Registro de auditoría](../security/audit-log.md#después-de-una-restauración).
- Las cuentas que se deshabilitaron o eliminaron aquí siguen así, también cuando el respaldo las tiene como activas.
- Los tokens de la API que se revocaron aquí siguen revocados, también cuando el respaldo los tiene como válidos. Los que se renovaron aquí desde entonces conservan su secreto más nuevo. Los tokens creados después del respaldo desaparecen, y todos inician sesión de nuevo en la interfaz web.

## Versiones e interrupciones

- Un respaldo de PostgreSQL se restaura en PostgreSQL, y uno de SQLite en SQLite.
- Un respaldo de una versión anterior se migra después de cargarlo. Uno de una versión más nueva se rechaza (AZ-1243).
- Si una restauración se corta a la mitad, por ejemplo porque el disco se llenó, ejecútela de nuevo con `--replace`. Con PostgreSQL el colector no inicia sobre una restauración parcial.

| Código de salida de `restore` | Significado |
|---|---|
| 0 | Restaurado, o verificado con `--verify-only` |
| 1 | No se pudo hacer, por ejemplo porque el colector está en marcha |
| 9 | No se pudo escribir el registro de auditoría; no se cambió nada |
| 12 | El destino ya tiene datos (AZ-1241) |
| 13 | El respaldo está dañado o incompleto, o la clave no corresponde (AZ-1242) |
