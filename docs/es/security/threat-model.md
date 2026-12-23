---
title: Modelo de amenazas
section: 9
status: complete
source_sha256: fab475fc814108c5ab213bddb5d81659ddfa4a1f2092066d4d64161d37a3ab65
---

# Modelo de amenazas

Esta página dice qué protege Aztarn, de quién y con qué medios. Cubre el agente, el colector y el almacenamiento; los usuarios, las sesiones y la interfaz web se agregan con la especificación 008.

## Qué se protege

| Activo | Dónde está |
|---|---|
| Datos de llamadas: números, direcciones, SIP sin procesar | La base de datos o el directorio de datos, el archivo opcional, los respaldos con `--with-calls` |
| La autoridad de certificación interna y los nodos enrolados | `state.dir` del colector, y todos los respaldos |
| Credenciales: base de datos, archivo, claves HEP | Archivos con modo 0600 o variables de entorno |
| El propio historial | La base de datos: no debe desaparecer porque un componente fue tomado |
| Los archivos de auditoría | `state.dir`; vea [Registro de auditoría](audit-log.md) |

## A quién se considera

| Atacante | Qué lo limita |
|---|---|
| Alguien en el camino de red | TLS 1.3 con autenticación mutua entre agente y colector; `sslmode=verify-full` para una base remota; HTTPS para el archivo |
| Alguien que llega a los puertos del colector | Los agentes necesitan un certificado de la autoridad interna. HEP necesita una dirección conocida y, si se configuró, una clave. Ningún puerto HEP se abre por sí solo |
| Alguien que envía SIP, RTP o HEP manipulado | Cada analizador se prueba con fuzzing y tiene cotas; las tablas y colas tienen límites y cuentan lo que rechazan |
| Alguien que controla un nodo monitoreado | El agente no abre ningún puerto y acepta solo las instrucciones de su protocolo. Su certificado puede revocarse. Puede enviar datos falsos sobre su propio nodo, no leer los de otros |
| Alguien que controla el proceso del colector | Los roles de base de datos de abajo |
| Alguien que puede cambiar archivos en el archivo S3 o en un respaldo | Cada archivo se verifica contra su manifiesto antes de cargar nada; los respaldos cifrados no pueden cambiarse sin la clave |

## Roles de base de datos

El colector no es dueño de lo que escribe. Esto lo impone PostgreSQL, no Aztarn:

| Rol | Permisos | Si le roban la credencial |
|---|---|---|
| `aztarn_writer` | INSERT en datos de llamadas; lee las tablas operativas y actualiza solo el rango de horas de inicio de un día | Pueden agregarse llamadas falsas. Las guardadas no pueden leerse, cambiarse ni borrarse, y un día no puede marcarse como archivado para que se elimine |
| `aztarn_reader` | SELECT | Pueden leerse las llamadas guardadas, y no se cambia nada |
| `aztarn_maintenance` | Es dueño de las tablas | Todo puede leerse y borrarse |

Por defecto el colector tiene las tres, y abre la conexión de mantenimiento solo mientras trabaja. Para más separación, [mantenga la credencial de mantenimiento fuera del servicio](../installation/database.md#mantener-la-credencial-de-mantenimiento-fuera-del-servicio): un colector tomado puede entonces agregar y leer llamadas, pero no borrarlas.

`aztarn storage check` compara los permisos de cada rol con los esperados, y el colector se niega a iniciar si hay una diferencia (AZ-1205).

Con SQLite no hay roles: quien controla el usuario del servicio controla los datos. Un archivo con credenciales de solo escritura mantiene una copia fuera de su alcance.

## El archivo

Las credenciales que suben datos solo pueden escribir. No pueden listar, leer ni borrar, así que una robada no expone llamadas. Podría sobrescribir objetos: active el versionado o el bloqueo de objetos del bucket si eso le importa. Las credenciales que leen son otras, y hacen falta solo el día en que alguien trae datos de vuelta.

## Respaldos

Un respaldo siempre contiene la clave privada de la autoridad interna. Quien lo lee puede crear certificados que los agentes y el colector aceptan. Cífrelo con `--recipient`, para que ni el equipo que lo hace pueda leerlo. Vea [Respaldo y restauración](../operations/backup-and-restore.md#cifrado).

## Lo que no se cubre

- Root en el equipo del colector o de la base de datos: root puede leer memoria, archivos y credenciales.
- El cifrado de los archivos de la base de datos: use un volumen cifrado.
- El contenido de las llamadas en la red: Aztarn no cambia cómo se transportan su SIP y su RTP.
