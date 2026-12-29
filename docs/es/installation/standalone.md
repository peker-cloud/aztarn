---
title: Modo autónomo
section: 4
status: complete
source_sha256: 30a8d7f536c9b3e098e7f14f5c6170e4e634c62fb8399e9729d142733bcda9fd
---

# Modo autónomo

`aztarn standalone` es el colector con su almacenamiento en archivos SQLite locales. Un proceso en un equipo recibe agentes y HEP, muestra las llamadas en vivo y conserva el historial. No necesita un servidor de base de datos.

## Cuándo elegirlo

| | Autónomo | Colector con PostgreSQL |
|---|---|---|
| Servicios en marcha | Uno | Dos |
| Conviene para | Una PBX chica o un solo sitio, un laboratorio, una primera prueba | Muchas llamadas por segundo, retención larga, varios lectores |
| Retención por defecto de llamadas y detalles | 7 días | 30 y 15 días |
| Roles de base de datos separados | No: quien controla el usuario del servicio controla los datos | Sí |
| Cada lote está a salvo en el disco antes de confirmarse | Sí | Opcional |

Los agentes, las fuentes HEP, la retención, el archivo, el respaldo y los límites funcionan igual. Los datos no pasan de un almacenamiento al otro: un respaldo se restaura solo en uno del mismo tipo.

## Instalar

```bash
sudo install -m 0755 aztarn /usr/local/bin/aztarn
sudo useradd --system --no-create-home --shell /usr/sbin/nologin aztarn
sudo install -d -m 0750 -o root -g aztarn /etc/aztarn
sudo install -d -m 0755 -o aztarn -g aztarn /var/lib/aztarn
sudo install -d -m 0700 -o aztarn -g aztarn /var/lib/aztarn/collector /var/lib/aztarn/data
```

Escriba `/etc/aztarn/standalone.yaml`. Las claves son las de la [configuración del colector](collector-configuration.md); solo cambian algunos valores por defecto:

```yaml
agents:
  listen: ":9060"
  server_names: [collector.example.com]
state:
  dir: /var/lib/aztarn/collector
storage:
  retention:
    calls: 14d
    details: 7d
```

```bash
aztarn standalone --check-config
```

## Ejecutar como servicio

```ini
[Unit]
Description=Aztarn standalone
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
User=aztarn
Group=aztarn
ExecStart=/usr/local/bin/aztarn standalone run
ExecReload=/bin/kill -HUP $MAINPID
RuntimeDirectory=aztarn
StateDirectory=aztarn/collector aztarn/data
StateDirectoryMode=0700
NoNewPrivileges=true
MemoryMax=2G
TimeoutStopSec=45
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

Los comandos del colector funcionan tal cual: `aztarn collector status`, `aztarn collector token create` y los demás. `aztarn storage`, `aztarn backup`, `aztarn restore` y los comandos `verify` de la [auditoría](../security/audit-log.md#verificarlos) usan solos `/etc/aztarn/standalone.yaml` cuando el equipo no tiene `collector.yaml`; si lo tiene, agregue `--standalone`.

## El primer administrador

```bash
sudo aztarn collector user create-admin ana
```

Abra la dirección del collector (`http://127.0.0.1:9063` en el propio host) e inicie sesión con la contraseña que muestra el comando: pide una propia y un segundo factor. Después agregue a los demás en [Usuarios y roles](../administration/users-and-roles.md).

## El directorio de datos

`storage.sqlite.dir` (`/var/lib/aztarn/data`) tiene un archivo por día y tipo, y `ops.db` con la lista de días:

```text
ops.db
calls-2026-12-20.db
details-2026-12-20.db
aggregates-2026-12-20.db
```

- Debe tener modo 0700 y estar en un disco local: SQLite no funciona de forma confiable en sistemas de archivos de red.
- No copie ni borre los archivos a mano mientras el servicio funciona. Use `aztarn backup`, y una retención más corta para liberar espacio.
- La escritura se pausa cuando el volumen tiene menos del 10 % libre (`storage.disk.min_free_pct`); vea [Retención y archivo](../administration/retention.md#el-límite-de-disco).
- El servicio hace su propio mantenimiento. `aztarn storage maintain` funciona solo mientras está detenido.
