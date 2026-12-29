---
title: Modelo de amenazas
section: 9
status: complete
source_sha256: 4d6e43575d26295a02d35c527d5c1f10ae6a8dbe95182af15058761916ee6be2
---

# Modelo de amenazas

Esta página dice qué protege Aztarn, de quién y con qué medios. Cubre el agente, el colector, el almacenamiento, la API y la interfaz web. Las personas tienen cuentas con roles y límites, y los programas tienen tokens.

## Qué se protege

| Activo | Dónde está |
|---|---|
| Datos de llamadas: números, direcciones, SIP sin procesar | La base de datos o el directorio de datos, el archivo opcional, los respaldos con `--with-calls` |
| La autoridad de certificación interna y los nodos enrolados | `state.dir` del colector, y todos los respaldos |
| Credenciales: base de datos, archivo, claves HEP | Archivos con modo 0600 o variables de entorno |
| El propio historial | La base de datos: no debe desaparecer porque un componente fue tomado |
| Los archivos de auditoría | `state.dir`; vea [Registro de auditoría](audit-log.md) |
| Quién buscó qué | El registro de accesos en `state.dir`, las búsquedas guardadas y las coincidencias de las búsquedas profundas. Contienen números y, en las coincidencias, partes de SIP |
| Contraseñas, segundos factores y códigos de recuperación de las cuentas locales | En `state.dir`. Las contraseñas y los códigos de recuperación, solo como hashes. El secreto de un segundo factor tiene que poder leerlo el colector, que verifica los códigos |
| Tokens de la API | Solo sus hashes, en `state.dir`. El token se muestra una vez |
| Sesiones de la interfaz web | En la memoria del colector, y solo sus hashes. El navegador tiene la sesión en una cookie |

## A quién se considera

| Atacante | Qué lo limita |
|---|---|
| Alguien en el camino de red | TLS 1.3 con autenticación mutua entre agente y colector; `sslmode=verify-full` para una base remota; HTTPS para el archivo |
| Alguien que llega a los puertos del colector | Los agentes necesitan un certificado de la autoridad interna. HEP necesita una dirección conocida y, si se configuró, una clave. Ningún puerto HEP se abre por sí solo |
| Alguien que llega a la API | Por defecto escucha solo en el equipo, y se niega a iniciar en otra dirección sin cifrado. Todo menos la versión y el documento de la API necesita un token o una sesión. Los intentos fallidos se limitan a 10 por minuto y dirección, y se registran |
| Alguien que prueba contraseñas | Una incorrecta tarda lo mismo que una correcta, y la respuesta nunca dice si el nombre existe. Después de 5 la cuenta espera, cada vez más, y hay como máximo 10 intentos por minuto desde una dirección. No se aceptan contraseñas comunes |
| Alguien que tiene la contraseña de una persona | El segundo factor, donde el rol lo exige. Un código se acepta una vez |
| Un cliente con una cuenta propia | [Límites](../administration/tenants.md) por tenant o troncal: una llamada de otro cliente se responde como si no existiera, también en totales, sugerencias y transmisiones en vivo. Las pruebas piden a cada página y a cada endpoint las llamadas de otro cliente |
| Alguien que tiene un token | Sus permisos, sus nodos y su vencimiento. Una llamada que no puede ver responde como una que no existe. Las solicitudes, transmisiones y búsquedas se limitan por token, cada búsqueda tiene un límite de tiempo, y todo lo que busca o lee se registra |
| Alguien que envía una consulta manipulada | El analizador se prueba con fuzzing y tiene cotas, y el texto de una consulta llega a la base solo como parámetro, nunca como SQL. Las expresiones se ejecutan en tiempo lineal |
| Alguien que envía SIP, RTP o HEP manipulado | Cada analizador se prueba con fuzzing y tiene cotas; las tablas y colas tienen límites y cuentan lo que rechazan |
| Alguien que pone HTML o un script en un mensaje SIP, para que se ejecute en el navegador de quien mira la llamada | Todo lo que viene de afuera se escribe como texto: las páginas se arman con un tipo que no tiene cómo escribirlo como HTML. La política de la página rechaza todo script y estilo que no sea un archivo de Aztarn. Las pruebas abren llamadas con una colección de esos textos y exigen que nada se ejecute |
| Alguien que tiene una página en otro sitio | La cookie no se envía desde otros sitios, los cambios desde otro sitio se rechazan (AZ-1401), y ningún sitio puede mostrar Aztarn dentro de su propia página |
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

## La API

- **Un token robado funciona hasta que se revoca o vence.** La base de datos no lo limita: el colector lee con `aztarn_reader`, y decide qué ve cada token. Después de una revocación la próxima solicitud se rechaza, y las transmisiones en vivo terminan en 5 segundos como máximo.
- **Un token limitado a nodos** ve cada llamada que observó uno de sus nodos, completa, incluido lo que observaron otros nodos. No separa clientes entre sí.
- **Leer queda registrado** en el [registro de accesos](audit-log.md#registro-de-accesos), y nada se lee sin su registro.
- **Las búsquedas y las búsquedas profundas** tienen sus propios límites de procesador, conexiones y tiempo, para que nadie pueda detener con ellas la captura de llamadas.
- **Un token de una persona** nunca hace más que la persona, y nada mientras la cuenta está deshabilitada.
- **Nadie da más de lo que tiene**: solo con `users.manage` nadie se convierte en administrador (AZ-1710).
- **Un token con `nodes.manage`** puede enrolar y revocar agentes. Créelo solo para un programa que lo haga.
- **Un proxy inverso** ve todo en claro. Quien controla una dirección de `api.trusted_proxies` puede escribir cualquier dirección de cliente en el registro de accesos.

[Endurecimiento](hardening.md#la-api) dice qué hacer con cada punto.

## La interfaz web

- **No tiene un camino que evite la API.** Cada página usa el mismo control de permisos y nodos, los mismos límites y el mismo registro de accesos que la API.
- **Una sesión robada** funciona como la persona que la abrió, hasta que cierra la sesión, vence, o la cuenta o el token dejan de funcionar. Una persona ve sus sesiones abiertas y puede terminarlas. No sirve para averiguar una contraseña ni un token, y cambiar la contraseña pide la actual. Los scripts no pueden leer la cookie, y con HTTPS nunca se envía sin cifrar.
- **Una pantalla de monitoreo** abre el panel en vivo y nada más, pero quien está delante lee lo que muestra.
- **Las direcciones contienen lo que se buscó**, así que quedan números en el historial del navegador y en el registro de un proxy. Vea [Qué contiene una dirección](../user-guide/screens.md#qué-contiene-una-dirección).
- **El inicio de sesión único** confía en el proveedor: quien lo controla, o puede agregar personas a un grupo con una asignación, ingresa con lo que da la asignación. Aztarn verifica la firma, el emisor y el destinatario de lo que dice el proveedor, y un ingreso termina solo en el navegador que lo empezó.
- **Nada se carga de otros servidores**: ni fuentes, ni scripts, ni imágenes. Nadie de afuera se entera de que alguien la usa.

[Endurecimiento](hardening.md#la-interfaz-web) tiene los ajustes.

## Alertas y métricas

- **Una notificación sale de la instalación.** Tiene los nombres de la regla y de la troncal, el nodo o el tenant, lo que se midió y la nota de la regla. Nunca tiene números, Call-ID ni mensajes. El vínculo no abre nada sin iniciar sesión.
- **Solo el archivo de configuración tiene las direcciones y los secretos de los destinos.** Nadie puede hacer que el colector se conecte a otra dirección desde la interfaz web o la API, ni siquiera un administrador. La página muestra la dirección de un webhook sin su ruta, que muchas veces es en sí misma un secreto.
- **Un webhook va firmado**, con la hora, para que su receptor sepa quién lo envió y que no es uno viejo. Zabbix no: sin certificados acepta valores de quien tenga una de las direcciones que permite.
- **Un destino reservado para un tenant** no recibe nada sobre otros, tampoco cuando una troncal cambia de dueño después de crear la regla.
- **Las métricas tienen nombres de troncales y tenants**, solo para el mismo equipo o con el token. Un proxy en el mismo equipo parece el propio equipo: use allí `observe.names: token`. Quien tiene acceso a su Prometheus o a su Zabbix ve los nombres de todos los clientes.

## El archivo

Las credenciales que suben datos solo pueden escribir. No pueden listar, leer ni borrar, así que una robada no expone llamadas. Podría sobrescribir objetos: active el versionado o el bloqueo de objetos del bucket si eso le importa. Las credenciales que leen son otras, y hacen falta solo el día en que alguien trae datos de vuelta.

## Respaldos

Un respaldo siempre contiene la clave privada de la autoridad interna, y también los hashes de las contraseñas y de los tokens de la API, los secretos de los segundos factores, el registro de accesos y las búsquedas guardadas. Quien lo lee puede crear certificados que los agentes y el colector aceptan. Cífrelo con `--recipient`, para que ni el equipo que lo hace pueda leerlo. Vea [Respaldo y restauración](../operations/backup-and-restore.md#cifrado).

## Lo que no se cubre

- Root en el equipo del colector o de la base de datos: root puede leer memoria, archivos y credenciales.
- El cifrado de los archivos de la base de datos: use un volumen cifrado.
- Lo que hace con las respuestas una persona con acceso.
- Prueba contra alguien que controla el usuario del servicio: puede volver a escribir las cadenas de los archivos de auditoría y del registro de accesos.
- El contenido de las llamadas en la red: Aztarn no cambia cómo se transportan su SIP y su RTP.
