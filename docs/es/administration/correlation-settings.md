---
title: Configuración de la correlación
section: 7
status: complete
source_sha256: aa80fc79d6f0b5d2f7be94470cdad6d5cf6038d11a2aed13d04874165989846f
---

# Configuración de la correlación

La [correlación](../concepts/correlation.md) encuentra los legs de una llamada que pasó por una PBX. Funciona sin configurar nada. Esta página trata de lo que la hace más segura, y de los valores que puede cambiar.

Abra **Legs vinculados** y después **Configuración de la correlación**. Necesita un token con `correlation.manage`. Un cambio vale para las próximas llamadas, sin reiniciar, y queda en el [registro de auditoría](../security/audit-log.md).

![Los métodos con lo que necesita cada uno, y los encabezados que identifican una llamada](../images/correlation-settings.png)

## Que la PBX lleve un identificador

Esto vale más que cualquier otro ajuste. Cuando la llamada que hace la PBX tiene un identificador de la llamada que recibió, el vínculo es seguro, también con audio cifrado o convertido.

Aztarn mira dos encabezados sin que nadie se lo pida:

- `X-CID`, con el Call-ID de la llamada entrante, o cualquier texto que tengan ambos legs.
- `Session-ID` de la RFC 7989, que algunos equipos tienen como opción.

En Asterisk con `chan_pjsip`, un handler agrega el encabezado al leg saliente:

```ini
[add-cid]
exten => s,1,Set(PJSIP_HEADER(add,X-CID)=${ARG1})
 same => n,Return()

[from-carrier]
exten => _X.,1,Set(CID=${CHANNEL(pjsip,call-id)})
 same => n,Dial(PJSIP/${EXTEN},30,b(add-cid^s^1(${CID})))
```

El leg entrante no necesita ningún encabezado: su Call-ID es lo que nombra el otro. Si un proxy delante de la PBX ya agrega `X-CID`, copie ese valor, para que todos los legs tengan el mismo.

Si no puede cambiar el dialplan, use una [plataforma](../integrations/correlation-sources.md#asterisk): entonces el propio Asterisk dice qué llamadas unió.

## Encabezados que identifican una llamada

Si su equipo ya usa otro encabezado, agréguelo, uno por línea:

```text
X-CID
Session-ID compare=session_id
X-Call-Track ignore=carrier-a,carrier-b
```

- `compare=session_id` compara como dice la RFC 7989. Sin eso, el texto tiene que ser igual.
- `ignore=` deja fuera las llamadas que llegan de esas [troncales](trunks.md), para un operador que pone otra cosa en el encabezado.

### Valores de encabezados que no se usan

Un valor que tienen llamadas sin relación no identifica a ninguna. Se aparta, los vínculos que creó se retiran, y la página lo muestra con el motivo. El colector registra AZ-1613 con el nombre del encabezado, nunca su valor. Un valor se olvida 24 horas después de la última vez que se vio.

Si un encabezado está siempre en esta lista, quítelo o deje fuera su troncal.

## Métodos

Cada método se puede desactivar. La tabla dice qué necesita cada uno y qué no puede unir. **Similitud** está desactivada al principio: es una estimación, y conviene [revisar](../user-guide/correlation.md#revisar-vínculos) sus vínculos.

| Valor | Al principio | Qué hace |
|---|---|---|
| Cargas iguales | 8 | Con menos cargas iguales la media no vincula nada |
| Medios iguales | 60 % | De las cargas que ambos legs podrían compartir |
| Margen de los medios | 10 | Puntos sobre el siguiente candidato |
| Puntaje de la similitud | 75 % | Un puntaje menor no vincula nada |
| Margen de la similitud | 10 | Puntos sobre el siguiente candidato |

Vacíe un campo para volver a su primer valor. Los pesos de la similitud tienen su propia página, donde se pueden [recalibrar](../user-guide/correlation.md#recalibrar).

## Hosts con varias direcciones

La media y la similitud necesitan saber que una llamada entra y sale del mismo host. Las direcciones de un nodo con agente se conocen. Para una PBX sin agente, con una dirección para cada lado, escríbalas:

```text
pbx-a: 192.0.2.10, 198.51.100.10
```

## Qué dice la página

- **Vínculos encontrados** desde el inicio, por método, y los probables de las últimas 24 horas sin revisar.
- **Plataformas**, con su estado, los últimos datos, y cuántas llamadas nombraron que no se encontraron.
- **Memoria** y los legs que hay en ella. El límite es `correlation.max_bytes`; cuando se alcanza, primero se olvidan los más antiguos, y el colector registra AZ-1614. Vea [Capacidad](../operations/capacity.md#la-correlación-de-legs).

## En el archivo de configuración

Estos están en `collector.yaml`, no en la página:

| Clave | Por defecto | Significado |
|---|---|---|
| `correlation.enabled` | `true` | Con `false` no se compara nada. Los vínculos guardados se siguen viendo |
| `correlation.window` | `5m` | Hasta cuánto después de cerrarse se compara un leg |
| `correlation.max_bytes` | `64MiB` | Límite de memoria |
| `correlation.pairs_max_age` | `24h` | Qué antigüedad pueden tener las llamadas de un par |
| `correlation.platforms` | ninguna | Las [plataformas](../integrations/correlation-sources.md#asterisk) a las que preguntar |

El agente tiene los suyos: `rtp.fingerprint_packets` y `rtp.in_progress`, en la [configuración del agente](../installation/agent-configuration.md).

## Vea también

- [SSO y tokens](sso-and-tokens.md): los permisos
- [Plataformas y pares](../integrations/correlation-sources.md)
