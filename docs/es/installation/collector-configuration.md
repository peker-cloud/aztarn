---
title: Configuración del colector
section: 4
status: complete
source_sha256: b4b79f2b317af433011f4eb5506ff7907badc90147163f1212cc0d9c47e3ce7e
---

# Configuración del colector

El colector lee un archivo YAML, por defecto `/etc/aztarn/collector.yaml`. Las claves desconocidas se rechazan, así un error de tipeo se reporta en lugar de ignorarse. La lista completa de claves, con tipos, valores por defecto y comportamiento de recarga, se genera desde el código en la [referencia de configuración](../reference/configuration.md).

## Una primera configuración

```yaml
agents:
  listen: ":9060"
  server_names: [collector.example.com]
state:
  dir: /var/lib/aztarn/collector
storage:
  postgres:
    writer: {dsn_file: /etc/aztarn/db-writer}
    reader: {dsn_file: /etc/aztarn/db-reader}
    maintenance: {dsn_file: /etc/aztarn/db-maintenance}
  disk:
    path: /var/lib/postgresql
hep:
  listen:
    udp: 192.0.2.5:9064
  sources:
    - name: edge-proxy
      addresses: [192.0.2.10/32]
      node_ids: [2001]
      key_file: /etc/aztarn/hep-edge-proxy.key
```

- **`agents.server_names`** son los nombres del certificado que el colector presenta a los agentes. El `collector.server_name` de cada agente debe ser uno de ellos. Por defecto es el nombre del host.
- **`state.dir`** guarda la CA interna, los nodos enrolados, los tokens y los archivos de auditoría. Debe existir, pertenecer al usuario del servicio y tener modo 0700; de lo contrario el colector no inicia (AZ-1101). Haga copias de respaldo: sin su CA, todos los agentes tienen que enrolarse de nuevo.
- **`storage`** indica adónde van las llamadas cerradas. Con PostgreSQL son obligatorias las tres cadenas de conexión y un límite de disco; los pasos están en [Base de datos](database.md). Un equipo sin servidor de base de datos usa el [modo autónomo](standalone.md).
- **`hep`** es opcional. Ningún puerto HEP se abre sin una dirección y al menos una fuente; vea [Fuentes HEP](hep-sources.md).

```bash
sudo install -d -m 0700 -o aztarn -g aztarn /var/lib/aztarn/collector
```

## Variables de entorno

Cada clave puede definirse con una variable de entorno: `AZTARN_COLLECTOR_` seguido de la ruta de la clave en mayúsculas, con los puntos reemplazados por guiones bajos. El entorno tiene prioridad sobre el archivo.

```bash
AZTARN_COLLECTOR_LIMITS_ACTIVE_CALLS=30000
```

Las claves HEP nunca van en el archivo: `key_env` nombra una variable y `key_file` nombra un archivo con modo 0600.

## Verificar un archivo

```bash
aztarn collector --check-config --config /etc/aztarn/collector.yaml
```

El comando termina con 0 cuando el archivo es válido y con 2 en caso contrario, listando cada error con la ruta de su clave (AZ-1140 inválido, AZ-1141 fuera de rango).

## Puertos

| Puerto | Clave | Uso |
|---|---|---|
| TCP 9060 | `agents.listen` | Agentes y enrolamiento, TLS 1.3 |
| 127.0.0.1:9062 | `observe.listen` | `/healthz`, `/readyz` y `/metrics`, sin autenticación: manténgalo en una dirección interna. Desde otro equipo, los nombres de las troncales y los tenants necesitan el token de `observe.token_file` |
| 127.0.0.1:9063 | `api.listen` | Interfaz web y API REST, con un token; `api.enabled: false` cierra las dos. Otra dirección necesita `api.tls` o `api.trusted_proxies` |
| Ninguno | `hep.listen.udp`, `.tcp`, `.tls` | HEP, cerrado por defecto |
| Socket Unix | `admin.socket` | `aztarn collector status`, `token` y `agent` |

## Abrir la API a la red

La [API](../integrations/api-guide.md) escucha solo en el equipo del colector. Para llegar a ella desde otros, sus conexiones tienen que estar cifradas, porque por ellas viajan los tokens y los datos de las llamadas. Hay dos formas. Sin ninguna de las dos, el colector se niega a iniciar en otra dirección (AZ-1310).

### Con un certificado propio

```yaml
api:
  listen: 192.0.2.5:9063
  tls:
    cert_file: /etc/aztarn/api.crt
    key_file: /etc/aztarn/api.key
```

```bash
sudo chown aztarn:aztarn /etc/aztarn/api.key
sudo chmod 0600 /etc/aztarn/api.key
aztarn collector --check-config --config /etc/aztarn/collector.yaml
sudo systemctl restart aztarn-collector
curl https://collector.example.com:9063/api/v1/version
```

- `cert_file` contiene el certificado y después los intermedios. Otras cuentas no deben poder leer la clave.
- Un certificado renovado se usa en menos de un minuto, sin reiniciar. Si los archivos nuevos no cargan, el anterior sigue en uso y se registra AZ-1311. AZ-1312 se registra 14 días antes del vencimiento de un certificado.
- TLS 1.2 es la versión más antigua que se acepta.
- Cambiar `api.listen`, o pasar de no tener certificado a tenerlo, necesita un reinicio.

### Detrás de un proxy inverso

El proxy cifra, y el colector acepta conexiones solo desde las direcciones de `api.trusted_proxies`. Con el proxy en el mismo equipo, `api.listen` queda como está:

```yaml
api:
  trusted_proxies: [127.0.0.1/32]
```

Para nginx:

```nginx
server {
    listen 443 ssl;
    server_name collector.example.com;
    ssl_certificate     /etc/nginx/collector.crt;
    ssl_certificate_key /etc/nginx/collector.key;

    location / {
        proxy_pass http://127.0.0.1:9063;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_read_timeout 60s;
    }
}
```

- **`X-Forwarded-Proto`** debe ser `https`. El colector rechaza una solicitud que llegó al proxy sin cifrar (AZ-1310).
- **`X-Forwarded-For`** da la dirección que usan los límites de solicitudes y el [registro de accesos](../security/audit-log.md#registro-de-accesos). El proxy debe agregar al final la dirección que vio. No se cree lo que un cliente escriba ahí.
- **`proxy_buffering off`** y un tiempo de lectura de más de 15 segundos dejan pasar los [eventos en vivo](../integrations/api-guide.md#seguir-llamadas-en-vivo) y el panel en vivo.
- Con un proxy en el mismo equipo, los programas de ese equipo también tienen que usar el proxy: una solicitud que va directamente a 127.0.0.1:9063 se rechaza, porque no dice que se cifró.
- Con el proxy en otro equipo, use en `api.listen` una dirección de una red interna: esa parte del camino no va cifrada. Para cifrarla también, defina además `api.tls`.

Después, permita el puerto solo a quienes lo necesitan: vea la [guía de firewall](../security/firewall.md#la-api). El resto de la lista está en [Endurecimiento](../security/hardening.md#la-api).

## La interfaz web

Es parte del colector: no hay nada más que instalar, y no carga nada de Internet. Abra la dirección de la API en un navegador, por ejemplo `https://collector.example.com:9063/`, y [cree el primer administrador](../administration/users-and-roles.md#el-primer-administrador) con el comando que muestra la página.

Mientras la API escucha solo en su equipo, llegue a ella desde su computadora por SSH y abra `http://127.0.0.1:9063/`:

```bash
ssh -L 9063:127.0.0.1:9063 collector.example.com
```

| Clave | Valor por defecto | Qué hace |
|---|---|---|
| `ui.enabled` | `true` | `false` deja solo la API |
| `ui.session_idle` | `12h` | Cierra la sesión de una persona que no hace nada durante este tiempo |
| `ui.session_max` | `7d` | El tiempo máximo que una persona permanece con la sesión iniciada |
| `server.source_url` | El código fuente de su versión | Adónde lleva el enlace **Código fuente**. Si modificó Aztarn, ponga la dirección de su código: vea [Licencia](../development/licensing.md) |

Los tiempos de la sesión cambian con una recarga; `ui.enabled` necesita un reinicio. Las sesiones se guardan en memoria, así que todos inician sesión de nuevo después de un reinicio.

## Ejecutar como servicio

```ini
[Unit]
Description=Aztarn collector
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
User=aztarn
Group=aztarn
EnvironmentFile=-/etc/aztarn/collector.env
ExecStart=/usr/local/bin/aztarn collector run --config /etc/aztarn/collector.yaml
ExecReload=/bin/kill -HUP $MAINPID
RuntimeDirectory=aztarn
StateDirectory=aztarn/collector
StateDirectoryMode=0700
NoNewPrivileges=true
MemoryMax=4G
TimeoutStopSec=45
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

El colector inicia solo cuando su almacenamiento puede usarse, antes de abrir ningún puerto. Si la base de datos todavía no está disponible, termina con estado 1 y AZ-1201. `RestartSec=5` y `StartLimitIntervalSec=0` hacen que systemd lo intente de nuevo cada 5 segundos sin límite de intentos; sin la segunda línea se rendiría después de unos pocos. Una base que se detiene más tarde no detiene al colector.

`TimeoutStopSec` debe ser mayor que `shutdown.timeout` (30 s): al detenerse, el colector cierra las llamadas en curso y escribe lo que está en cola.

## Qué configurar

- **Shards**: `assembly.shards` es 4, o la cantidad de CPU en hosts más chicos. Un valor mayor que la cantidad de CPU se rechaza.
- **Timeouts**: `timeouts.*` cierran llamadas; vea [Cómo funciona el colector](../overview/collector.md#ensamblado).
- **Límites**: `limits.*` y los tamaños de cola se describen en [Límites del colector](../operations/collector-limits.md).
- **Relojes**: `clock.offset_threshold` y `clock.step_threshold` definen cuándo se registra un evento. No cambian cómo se corrigen los tiempos.
- **Almacenamiento**: las retenciones, el límite de disco y la hora del mantenimiento se describen en [Retención y archivo](../administration/retention.md), y la subida de días viejos en [Archivo en S3](../administration/archive.md).
- **Análisis**: no hace falta configurar nada. `analysis.series_step` y `analysis.series_max_bytes` son el detalle y la memoria de la pérdida y el jitter a lo largo del tiempo, `limits.quality_keys` las combinaciones que se cuentan por minuto, y `storage.retention.quality_minute` cuánto se conservan los valores por minuto. Las troncales y las reglas no están en este archivo: los administradores las cambian en la interfaz web o en la API, sin reiniciar. Vea [Troncales](../administration/trunks.md) y [Reglas de análisis](../administration/analysis-rules.md).
- **SIP fuera de llamadas**: estos mensajes se cuentan por minuto. Con `non_invite.store_full`, las solicitudes de fuentes HEP también se guardan completas con sus respuestas, hasta `storage.non_invite_tx.max_per_day`. Los agentes envían estas solicitudes solo como cantidades.

## Los legs de las llamadas

No hay que configurar nada para vincular los [legs de una llamada](../concepts/correlation.md). En este archivo están solo sus límites (`correlation.window`, `correlation.max_bytes`) y las [plataformas](../integrations/correlation-sources.md#asterisk) a las que preguntar. Los métodos y los encabezados están en la [configuración de la correlación](../administration/correlation-settings.md), sin reiniciar.

## Recargar

`systemctl reload aztarn-collector` (o `SIGHUP`) vuelve a leer el archivo. Las llamadas en curso y las conexiones permanecen. Las claves marcadas `SIGHUP` en la referencia se aplican de inmediato, también a las llamadas abiertas:

- bajar `limits.active_calls` desaloja llamadas hasta el nuevo valor, las establecidas al final;
- los nuevos `timeouts.*` reemplazan los plazos de las llamadas abiertas;
- un `storage.retention.*` más corto elimina de inmediato los días vencidos;
- `hep.sources` se reemplaza por completo y cada `key_file` se lee de nuevo. Una clave de `key_env` necesita un reinicio, porque el entorno de un proceso en ejecución no cambia.

Las claves marcadas `restart` conservan su valor en ejecución; cada una que cambió se registra con AZ-1142 en cada recarga hasta el reinicio. Un archivo inválido no cambia nada y se registra. Cada recarga se escribe en los [archivos de auditoría](../security/audit-log.md). Una recarga que cambia una retención se rechaza cuando ese registro no puede escribirse.
